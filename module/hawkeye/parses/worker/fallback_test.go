package worker

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The triage pool's queue has two halves: a channel, which is fast and is lost
// on a restart, and the database behind it, which is neither. These hold the
// pool to reading the second only when the first has nothing.

// TestPoolPrefersItsChannel: the fallback is a database query, and running it
// while there is work in hand would put a round trip in front of every job.
func TestPoolPrefersItsChannel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan string, 8)

	p := New(Options[string]{
		Name: "parser", QueueSize: 8, Concurrency: 1, Tick: time.Millisecond,
		// The fallback always has something, so a runner that consults it too
		// eagerly runs this instead of what it was handed.
		Fallback: func(context.Context) (string, bool) { return "from-db", true },
	}, func(_ context.Context, job string) error {
		done <- job
		return nil
	})

	for _, id := range []string{"doc-1", "doc-2", "doc-3"} {
		if !p.Enqueue(id) {
			t.Fatal("pool refused a document")
		}
	}
	p.Start(ctx)

	// The first three jobs must be the three that were queued, in order.
	want := []string{"doc-1", "doc-2", "doc-3"}
	for i, expect := range want {
		select {
		case got := <-done:
			if got != expect {
				t.Fatalf("job %d was %q, want %q — the runner polled the database with work in hand",
					i+1, got, expect)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("only %d of the queued documents ran", i)
		}
	}
}

// TestPoolFallsBackToTheDatabase: a document asked for while the channel was
// full, or before a restart, exists only as a row. Without this it waits for
// someone to notice and ask again.
func TestPoolFallsBackToTheDatabase(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	waiting := []string{"doc-1", "doc-2"}

	done := make(chan string, 4)

	p := New(Options[string]{
		Name: "parser", QueueSize: 8, Concurrency: 1, Tick: time.Millisecond,
		Fallback: func(context.Context) (string, bool) {
			mu.Lock()
			defer mu.Unlock()
			if len(waiting) == 0 {
				return "", false
			}
			next := waiting[0]
			waiting = waiting[1:]
			return next, true
		},
	}, func(_ context.Context, job string) error {
		done <- job
		return nil
	})

	// Nothing is ever enqueued: everything this pool runs came out of the
	// fallback.
	p.Start(ctx)

	seen := map[string]bool{}
	deadline := time.After(2 * time.Second)
	for range 2 {
		select {
		case got := <-done:
			seen[got] = true
		case <-deadline:
			t.Fatalf("only %v were picked up from the database", seen)
		}
	}

	if !seen["doc-1"] || !seen["doc-2"] {
		t.Fatalf("picked up %v, want both waiting documents", seen)
	}
}

// TestPoolRunsAtMostConcurrencyDocuments: two at once is the configured limit,
// and it is the parser's capacity that sets it — a third concurrent walk only
// queues behind the same sidecar while holding a document's worth of state.
func TestPoolRunsAtMostConcurrencyDocuments(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var inFlight, peak atomic.Int64
	release := make(chan struct{})
	started := make(chan struct{}, 8)

	p := New(Options[string]{
		Name: "parser", QueueSize: 16, Concurrency: 2, Tick: time.Millisecond,
	}, func(_ context.Context, job string) error {
		n := inFlight.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		started <- struct{}{}
		<-release
		inFlight.Add(-1)
		return nil
	})

	for i := range 6 {
		if !p.Enqueue(string(rune('a' + i))) {
			t.Fatal("pool refused a document")
		}
	}
	p.Start(ctx)

	// Wait for both runners to be busy, then hold them there long enough that
	// a third would have started if one existed.
	deadline := time.After(2 * time.Second)
	for range 2 {
		select {
		case <-started:
		case <-deadline:
			t.Fatal("fewer than two documents ran at once")
		}
	}
	time.Sleep(50 * time.Millisecond)

	if got := peak.Load(); got != 2 {
		t.Errorf("%d documents were triaged at once, want 2", got)
	}
	close(release)
}
