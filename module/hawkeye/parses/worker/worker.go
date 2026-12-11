// Package worker runs parse work in the background. Parsing takes minutes per
// document, so the HTTP layer only ever queues work here.
//
// A pool is generic over its job because the three stages of a parse carry
// different payloads — triage takes a document id, a parse batch takes the
// pages to ask for — while the queueing, the runners and the logging are the
// same for all of them.
package worker

import (
	"context"
	"log/slog"
	"time"
)

// defaultTick is how often a runner looks for work when nothing is configured.
const defaultTick = 3 * time.Second

// Pool is a bounded queue with a fixed number of runners drawing from it.
type Pool[T any] struct {
	name        string
	jobs        chan T
	run         func(ctx context.Context, job T) error
	describe    func(job T) []any
	concurrency int
	tick        time.Duration
	fallback    func(ctx context.Context) (T, bool)
}

// Options configure one pool. Name appears on every line the pool logs, so the
// three pools are told apart in a single stream.
type Options[T any] struct {
	Name        string
	QueueSize   int
	Concurrency int
	Tick        time.Duration

	// Describe adds job-specific fields to the pool's log lines — the document
	// id, the pages a batch asked for. Without it a job is anonymous in the
	// log and a stuck runner says nothing about what it is stuck on.
	Describe func(job T) []any

	// Fallback is where a runner looks when the queue is empty. The channel is
	// the fast path and it is not durable: it loses its contents on a restart,
	// and a producer that found it full had nowhere to put the job. Reading
	// the record of what was asked for is what makes those recoverable rather
	// than silent.
	//
	// It is only consulted when the queue has nothing, so a busy pool never
	// pays for it.
	Fallback func(ctx context.Context) (T, bool)
}

// New creates a pool. Enqueue never blocks, so a full queue is reported to the
// caller rather than stalling an HTTP handler.
func New[T any](opts Options[T], run func(ctx context.Context, job T) error) *Pool[T] {
	if opts.QueueSize < 1 {
		opts.QueueSize = 1
	}
	if opts.Concurrency < 1 {
		opts.Concurrency = 1
	}
	if opts.Tick <= 0 {
		opts.Tick = defaultTick
	}
	if opts.Describe == nil {
		opts.Describe = func(T) []any { return nil }
	}

	return &Pool[T]{
		name:        opts.Name,
		jobs:        make(chan T, opts.QueueSize),
		run:         run,
		describe:    opts.Describe,
		concurrency: opts.Concurrency,
		tick:        opts.Tick,
		fallback:    opts.Fallback,
	}
}

// Enqueue offers a job and reports whether the queue had room.
func (p *Pool[T]) Enqueue(job T) bool {
	select {
	case p.jobs <- job:
		return true
	default:
		return false
	}
}

// Queued is how many jobs are waiting. It is what tells a pool that is merely
// busy from one that is not draining.
func (p *Pool[T]) Queued() int { return len(p.jobs) }

// Start launches the runners and returns.
func (p *Pool[T]) Start(ctx context.Context) {
	slog.InfoContext(ctx, "worker pool starting", "pool", p.name,
		"concurrency", p.concurrency, "queue_size", cap(p.jobs), "tick_ms", p.tick.Milliseconds())

	for i := range p.concurrency {
		go p.loop(ctx, i)
	}
}

// loop is one runner. It wakes on a ticker rather than blocking on the queue:
// the pools share one interval, so a tick is the unit in which the whole
// pipeline moves, and an idle pool costs one wakeup per interval instead of
// parking a goroutine forever.
//
// A runner takes one job per tick and runs it to completion, so a job longer
// than the interval simply delays that runner's next look — ticks do not queue
// up behind it.
func (p *Pool[T]) loop(ctx context.Context, id int) {
	ticker := time.NewTicker(p.tick)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			slog.InfoContext(ctx, "worker pool stopped", "pool", p.name, "runner", id)
			return

		case <-ticker.C:
			job, ok := p.take(ctx)
			if !ok {
				continue
			}
			p.execute(ctx, id, job)
		}
	}
}

// take removes one job if the queue has one, without waiting for it, and
// otherwise asks the fallback for one.
func (p *Pool[T]) take(ctx context.Context) (T, bool) {
	select {
	case job := <-p.jobs:
		return job, true
	default:
	}

	if p.fallback != nil {
		return p.fallback(ctx)
	}

	var zero T
	return zero, false
}

// execute runs one job. The runner is named on both lines: a runner that logs
// a start and never its finish is the one holding a stuck job, and with a fixed
// pool that is also how many are left to work.
func (p *Pool[T]) execute(ctx context.Context, id int, job T) {
	started := time.Now()
	fields := append([]any{"pool", p.name, "runner", id, "queued", p.Queued()}, p.describe(job)...)

	slog.InfoContext(ctx, "worker job started", fields...)

	if err := p.run(ctx, job); err != nil {
		slog.ErrorContext(ctx, "worker job failed",
			append(fields, "duration_ms", time.Since(started).Milliseconds(), "error", err)...)
		return
	}

	slog.InfoContext(ctx, "worker job finished",
		append(fields, "duration_ms", time.Since(started).Milliseconds())...)
}
