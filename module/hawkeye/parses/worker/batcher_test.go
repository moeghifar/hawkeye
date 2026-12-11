package worker

import (
	"context"
	"sync"
	"testing"
	"time"
)

// The batcher is what turns "one page at a time, as triage judges it" into
// "one parser call for many pages". These hold it to the two rules that makes:
// a batch goes when it is full, and a batch that will never fill goes anyway.

const batchTick = 20 * time.Millisecond

// runs records what each batch contained, so a test can assert on sizes and
// keys without racing the collector.
type runs struct {
	mu    sync.Mutex
	sizes []int
	keys  []string
	gate  func()
}

func (r *runs) record(ctx context.Context, batch []string) error {
	r.mu.Lock()
	r.sizes = append(r.sizes, len(batch))
	if len(batch) > 0 {
		r.keys = append(r.keys, batch[0])
	}
	gate := r.gate
	r.mu.Unlock()

	if gate != nil {
		gate()
	}
	return nil
}

func (r *runs) snapshot() ([]int, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.sizes...), append([]string(nil), r.keys...)
}

// waitFor polls until cond holds or the deadline passes. The batcher is
// asynchronous by design, so every assertion about it is eventual.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		if cond() {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		case <-time.After(time.Millisecond):
		}
	}
}

// TestBatcherFlushesWhenFull: a full batch must not wait for the tick. On a
// long document the pages arrive far faster than the ticker, and waiting would
// make the tick — not the batch size — the thing that decides call sizes.
func TestBatcherFlushesWhenFull(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rec := &runs{}
	// A tick far longer than the test: anything that flushes did so on size.
	b := NewBatcher(BatchOptions[string]{
		Name: "test", QueueSize: 64, Size: 4, Tick: time.Hour,
		Key: func(s string) string { return s },
	}, rec.record)
	b.Start(ctx)

	for range 8 {
		if !b.Enqueue("doc-1") {
			t.Fatal("batcher refused an item")
		}
	}

	waitFor(t, "two full batches", func() bool {
		sizes, _ := rec.snapshot()
		return len(sizes) == 2
	})

	sizes, _ := rec.snapshot()
	for i, n := range sizes {
		if n != 4 {
			t.Errorf("batch %d had %d items, want 4", i+1, n)
		}
	}
}

// TestBatcherFlushesOnTheTick: the last few pages of a document — or a small
// document's only pages — never fill a batch, and without the tick they would
// sit in the buffer until another document happened to arrive.
func TestBatcherFlushesOnTheTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rec := &runs{}
	b := NewBatcher(BatchOptions[string]{
		Name: "test", QueueSize: 64, Size: 250, Tick: batchTick,
		Key: func(s string) string { return s },
	}, rec.record)
	b.Start(ctx)

	for range 3 {
		b.Enqueue("doc-1")
	}

	waitFor(t, "the part-filled batch to flush", func() bool {
		sizes, _ := rec.snapshot()
		return len(sizes) == 1
	})

	sizes, _ := rec.snapshot()
	if sizes[0] != 3 {
		t.Errorf("flushed %d items, want the 3 that were waiting", sizes[0])
	}
}

// TestBatcherNeverMixesDocuments: a parser call names one file, so pages of two
// documents cannot share a batch however well they would fill it. Both pools
// are fed by two triage runners at once, so this is the normal case, not an
// edge one.
func TestBatcherNeverMixesDocuments(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rec := &runs{}
	b := NewBatcher(BatchOptions[string]{
		Name: "test", QueueSize: 64, Size: 2, Tick: time.Hour,
		Key: func(s string) string { return s },
	}, rec.record)
	b.Start(ctx)

	// Interleaved, the way two triage runners produce them.
	for range 2 {
		b.Enqueue("doc-1")
		b.Enqueue("doc-2")
	}

	waitFor(t, "one full batch per document", func() bool {
		sizes, _ := rec.snapshot()
		return len(sizes) == 2
	})

	sizes, keys := rec.snapshot()
	for i, n := range sizes {
		if n != 2 {
			t.Errorf("batch %d had %d items, want 2 — documents were mixed", i+1, n)
		}
	}
	if len(keys) != 2 || keys[0] == keys[1] {
		t.Errorf("batches came from %v, want one per document", keys)
	}
}

// TestBatcherRunsBatchesConcurrently is why the OCR pool's concurrency is a
// knob: with it at 1 a slow batch holds the pool, and the deployment decides
// how many the parser can absorb.
func TestBatcherRunsBatchesConcurrently(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	inFlight := make(chan struct{}, 8)
	release := make(chan struct{})

	rec := &runs{gate: func() {
		inFlight <- struct{}{}
		<-release
	}}
	b := NewBatcher(BatchOptions[string]{
		Name: "test", QueueSize: 64, Size: 1, Concurrency: 2, Tick: time.Hour,
		Key: func(s string) string { return s },
	}, rec.record)
	b.Start(ctx)

	b.Enqueue("doc-1")
	b.Enqueue("doc-2")

	deadline := time.After(2 * time.Second)
	for range 2 {
		select {
		case <-inFlight:
		case <-deadline:
			t.Fatal("a second batch never started while the first was running: the batcher is serial")
		}
	}
	close(release)
}

// TestBatcherReportsAFullQueue: Enqueue never blocks, because the caller is the
// triage runner walking a document and stalling it would stall the walk.
func TestBatcherReportsAFullQueue(t *testing.T) {
	rec := &runs{}
	b := NewBatcher(BatchOptions[string]{
		Name: "test", QueueSize: 2, Size: 100, Tick: time.Hour,
		Key: func(s string) string { return s },
	}, rec.record)
	// Deliberately not started: nothing drains the queue.

	if !b.Enqueue("a") || !b.Enqueue("b") {
		t.Fatal("batcher refused an item with room to spare")
	}
	if b.Enqueue("c") {
		t.Error("batcher accepted an item past its queue size")
	}
	if b.Queued() != 2 {
		t.Errorf("Queued() = %d, want 2", b.Queued())
	}
}
