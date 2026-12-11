package worker

import (
	"context"
	"sync"
	"testing"
	"time"
)

// testTick keeps the pools responsive in tests. Production runs at seconds; the
// interval is a knob precisely so it can be turned down here.
const testTick = 2 * time.Millisecond

func newTestPool(size, concurrency int, run func(ctx context.Context, job string) error) *Pool[string] {
	return New(Options[string]{
		Name:        "test",
		QueueSize:   size,
		Concurrency: concurrency,
		Tick:        testTick,
	}, run)
}

// TestConcurrencyRunsInParallel is the claim the setting makes: with
// concurrency 2, a second job starts while the first is still running.
// Asserted by having both jobs block until the other has arrived — if the
// runners were serial, the first would wait forever and the test would time out
// rather than pass slowly.
func TestConcurrencyRunsInParallel(t *testing.T) {
	both := make(chan struct{}, 2)
	release := make(chan struct{})

	w := newTestPool(4, 2, func(ctx context.Context, job string) error {
		both <- struct{}{}
		<-release
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx)

	if !w.Enqueue("doc-1") || !w.Enqueue("doc-2") {
		t.Fatal("enqueue failed on an empty queue")
	}

	deadline := time.After(2 * time.Second)
	for range 2 {
		select {
		case <-both:
		case <-deadline:
			t.Fatal("only one job was running; the runners are serial")
		}
	}
	close(release)
}

// TestConcurrencyOneIsSerial covers the OCR pool's default: one runner means
// the second batch waits, which is what a single OCR sidecar needs.
func TestConcurrencyOneIsSerial(t *testing.T) {
	var mu sync.Mutex
	var running, maxRunning int

	done := make(chan struct{}, 3)
	w := newTestPool(4, 1, func(ctx context.Context, job string) error {
		mu.Lock()
		running++
		if running > maxRunning {
			maxRunning = running
		}
		mu.Unlock()

		time.Sleep(10 * time.Millisecond)

		mu.Lock()
		running--
		mu.Unlock()

		done <- struct{}{}
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx)

	for _, id := range []string{"doc-1", "doc-2", "doc-3"} {
		if !w.Enqueue(id) {
			t.Fatalf("enqueue %s failed", id)
		}
	}
	for range 3 {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for the queue to drain")
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if maxRunning != 1 {
		t.Errorf("concurrency 1 ran %d jobs at once", maxRunning)
	}
}

// TestEnqueueReportsAFullQueue: the queue is bounded so a flood is refused at
// the door rather than growing without limit — the caller is told, and the
// usecase releases the claim.
func TestEnqueueReportsAFullQueue(t *testing.T) {
	// Not started, so nothing drains it.
	w := newTestPool(1, 1, func(ctx context.Context, job string) error { return nil })

	if !w.Enqueue("doc-1") {
		t.Fatal("first enqueue failed on an empty queue")
	}
	if w.Enqueue("doc-2") {
		t.Error("enqueue succeeded past the queue's capacity")
	}
	if w.Queued() != 1 {
		t.Errorf("Queued() = %d, want 1", w.Queued())
	}
}

// TestNewFloorsItsBounds: a zero or negative setting is a misconfiguration, and
// a pool with no runners would accept jobs and never run them. A zero tick
// would busy-loop, so it falls back to the package default.
func TestNewFloorsItsBounds(t *testing.T) {
	w := New(Options[string]{QueueSize: 0, Concurrency: 0}, func(ctx context.Context, job string) error { return nil })

	if cap(w.jobs) != 1 {
		t.Errorf("queue size floored to %d, want 1", cap(w.jobs))
	}
	if w.concurrency != 1 {
		t.Errorf("concurrency floored to %d, want 1", w.concurrency)
	}
	if w.tick != defaultTick {
		t.Errorf("tick defaulted to %s, want %s", w.tick, defaultTick)
	}
}

// TestRunnerSurvivesAFailingJob: one failed batch must not take its runner
// down with it, or a pool silently loses capacity every time liteparse errors.
func TestRunnerSurvivesAFailingJob(t *testing.T) {
	done := make(chan string, 2)
	w := newTestPool(4, 1, func(ctx context.Context, job string) error {
		done <- job
		if job == "bad" {
			return context.DeadlineExceeded
		}
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx)

	w.Enqueue("bad")
	w.Enqueue("good")

	for range 2 {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("the runner stopped after a failing job")
		}
	}
}

// TestStopsWithTheContext: shutdown is the context's, so a cancelled parent
// leaves no runner behind to touch the database after close.
func TestStopsWithTheContext(t *testing.T) {
	started := make(chan struct{}, 1)
	w := newTestPool(4, 1, func(ctx context.Context, job string) error {
		started <- struct{}{}
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	cancel()

	// Give the runner several ticks to notice; nothing should run after cancel.
	time.Sleep(20 * testTick)
	w.Enqueue("late")
	time.Sleep(20 * testTick)

	select {
	case <-started:
		t.Error("a job ran after the context was cancelled")
	default:
	}
}
