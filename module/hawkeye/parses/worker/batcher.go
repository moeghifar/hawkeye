package worker

import (
	"context"
	"log/slog"
	"time"
)

// Batcher is a queue whose runners take work in groups rather than one at a
// time. It is what the two parse pools are: triage hands them one page at a
// time, the moment each verdict arrives, and a parser call wants many pages.
//
// Accumulating here rather than at the producer is what lets a page start
// moving before its document has finished being triaged. The producer never
// waits to fill a batch; the batcher fills one from whatever is arriving, and
// the ticker is what stops the last few pages of a document — or a small
// document's only pages — from sitting in the buffer forever.
type Batcher[T any] struct {
	name        string
	items       chan T
	key         func(T) string
	size        int
	tick        time.Duration
	concurrency int
	run         func(ctx context.Context, batch []T) error
	describe    func(batch []T) []any
}

// BatchOptions configure one batcher.
type BatchOptions[T any] struct {
	Name      string
	QueueSize int
	// Size is how many items make a full batch. A batch is flushed as soon as
	// it reaches this, without waiting for the tick.
	Size int
	// Tick flushes whatever has accumulated. It is the worst-case latency
	// before a page that arrived alone is parsed.
	Tick time.Duration
	// Concurrency is how many batches run at once.
	Concurrency int

	// Key groups items into batches. Items with different keys never share a
	// batch: a parser call names one document, so pages of two documents
	// cannot travel in one call however well they would fill it.
	Key func(T) string

	// Describe adds batch-specific fields to the log lines.
	Describe func(batch []T) []any
}

// NewBatcher creates a batcher. Enqueue never blocks, so a full queue is
// reported to the caller rather than stalling the triage runner that filled it.
func NewBatcher[T any](opts BatchOptions[T], run func(ctx context.Context, batch []T) error) *Batcher[T] {
	if opts.QueueSize < 1 {
		opts.QueueSize = 1
	}
	if opts.Size < 1 {
		opts.Size = 1
	}
	if opts.Tick <= 0 {
		opts.Tick = defaultTick
	}
	if opts.Concurrency < 1 {
		opts.Concurrency = 1
	}
	if opts.Key == nil {
		opts.Key = func(T) string { return "" }
	}
	if opts.Describe == nil {
		opts.Describe = func([]T) []any { return nil }
	}

	return &Batcher[T]{
		name:        opts.Name,
		items:       make(chan T, opts.QueueSize),
		key:         opts.Key,
		size:        opts.Size,
		tick:        opts.Tick,
		concurrency: opts.Concurrency,
		run:         run,
		describe:    opts.Describe,
	}
}

// Enqueue offers one item and reports whether the queue had room.
func (b *Batcher[T]) Enqueue(item T) bool {
	select {
	case b.items <- item:
		return true
	default:
		return false
	}
}

// Queued is how many items are waiting to be batched.
func (b *Batcher[T]) Queued() int { return len(b.items) }

// Start launches the collector and returns.
//
// There is one collector rather than one per runner: a batch is only full
// because every arriving item went into the same buffer, and N collectors
// competing for the same channel would each fill a partial one. The collector
// only groups; the runners are the goroutines it hands finished batches to.
func (b *Batcher[T]) Start(ctx context.Context) {
	slog.InfoContext(ctx, "worker batcher starting", "pool", b.name,
		"size", b.size, "concurrency", b.concurrency,
		"queue_size", cap(b.items), "tick_ms", b.tick.Milliseconds())

	go b.collect(ctx)
}

// collect fills one buffer per key and flushes it when it is full or when the
// ticker says the wait is long enough.
func (b *Batcher[T]) collect(ctx context.Context) {
	ticker := time.NewTicker(b.tick)
	defer ticker.Stop()

	// Runners are a semaphore rather than a fixed set of goroutines: a flush
	// that has to wait for one is backpressure, and it is the right kind —
	// the buffer keeps filling in the channel behind it.
	slots := make(chan struct{}, b.concurrency)

	buffers := map[string][]T{}

	flush := func(key string) {
		batch := buffers[key]
		if len(batch) == 0 {
			return
		}
		delete(buffers, key)

		slots <- struct{}{}
		go func() {
			defer func() { <-slots }()
			b.execute(ctx, key, batch)
		}()
	}

	for {
		select {
		case <-ctx.Done():
			slog.InfoContext(ctx, "worker batcher stopped", "pool", b.name,
				"buffered_keys", len(buffers))
			return

		case item := <-b.items:
			key := b.key(item)
			buffers[key] = append(buffers[key], item)
			if len(buffers[key]) >= b.size {
				flush(key)
			}

		case <-ticker.C:
			for key := range buffers {
				flush(key)
			}
		}
	}
}

// execute runs one batch. The key is on both lines, so a batch that starts and
// never finishes says which document it was holding.
func (b *Batcher[T]) execute(ctx context.Context, key string, batch []T) {
	started := time.Now()
	fields := append([]any{"pool", b.name, "key", key, "batch_size", len(batch), "queued", b.Queued()},
		b.describe(batch)...)

	slog.InfoContext(ctx, "worker batch started", fields...)

	if err := b.run(ctx, batch); err != nil {
		slog.ErrorContext(ctx, "worker batch failed",
			append(fields, "duration_ms", time.Since(started).Milliseconds(), "error", err)...)
		return
	}

	slog.InfoContext(ctx, "worker batch finished",
		append(fields, "duration_ms", time.Since(started).Milliseconds())...)
}
