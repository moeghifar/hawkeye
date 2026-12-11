package infra

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// retryClient is a client that retries fast, so a test asserts the policy
// rather than the wall clock.
func retryClient(t *testing.T, retries int, h http.HandlerFunc) *LiteparseClient {
	t.Helper()

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	return NewLiteparse(LiteparseOptions{
		URL:     srv.URL,
		Timeout: 5 * time.Second,
		Retries: retries,
		Backoff: time.Millisecond,
	})
}

// TestRetriesGatewayFailure is the case that cost 18 documents: an overloaded
// gateway answers 502, and the document is lost even though the parser is fine
// a second later.
func TestRetriesGatewayFailure(t *testing.T) {
	var calls atomic.Int32

	client := retryClient(t, 3, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			http.Error(w, "<html>502 Bad Gateway</html>", http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{"pages":[{"pageNumber":1,"needsOcr":false}]}`))
	})

	pages, err := client.IsComplex(context.Background(), "a.pdf", strings.NewReader("pdf"), PageRange{From: 1, To: 1000})
	if err != nil {
		t.Fatalf("IsComplex after retries: %v", err)
	}
	if len(pages) != 1 {
		t.Fatalf("got %d pages, want 1", len(pages))
	}
	if got := calls.Load(); got != 3 {
		t.Errorf("made %d attempts, want 3", got)
	}
}

// TestDoesNotRetryInternalError is the other half, and the reason the policy is
// a list rather than "any failure": a 500 is liteparse failing on this specific
// document — the PNG case — and retrying it only multiplies the cost.
func TestDoesNotRetryInternalError(t *testing.T) {
	var calls atomic.Int32

	client := retryClient(t, 3, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	})

	_, err := client.IsComplex(context.Background(), "a.png", strings.NewReader("png"), PageRange{From: 1, To: 1000})
	if err == nil {
		t.Fatal("a 500 was reported as success")
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("made %d attempts on a 500, want 1", got)
	}
}

// TestGivesUpAfterRetries: the failure the caller sees is the last one, not a
// generic "retries exhausted" that hides which status it was.
func TestGivesUpAfterRetries(t *testing.T) {
	var calls atomic.Int32

	client := retryClient(t, 2, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "<html>503</html>", http.StatusServiceUnavailable)
	})

	_, err := client.IsComplex(context.Background(), "a.pdf", strings.NewReader("pdf"), PageRange{From: 1, To: 1000})
	if err == nil {
		t.Fatal("exhausted retries reported as success")
	}
	if !strings.Contains(err.Error(), "status 503") {
		t.Errorf("error lost the status: %v", err)
	}
	if got := calls.Load(); got != 3 { // the first attempt plus two retries
		t.Errorf("made %d attempts, want 3", got)
	}
}

// TestRetryStopsOnCancelledContext: a shutdown must not be held open by a
// runner sleeping between attempts.
func TestRetryStopsOnCancelledContext(t *testing.T) {
	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "<html>502</html>", http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)

	client := NewLiteparse(LiteparseOptions{URL: srv.URL, Timeout: 5 * time.Second, Retries: 5, Backoff: time.Minute})

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	done := make(chan struct{})
	go func() {
		_, _ = client.IsComplex(ctx, "a.pdf", strings.NewReader("pdf"), PageRange{From: 1, To: 1000})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a cancelled context did not interrupt the backoff")
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("made %d attempts after cancellation, want 1", got)
	}
}

// TestBackoffGrowsAndIsCapped: the wait doubles so a parser that needs time
// gets it, and stops growing so a runner is never parked indefinitely.
func TestBackoffGrowsAndIsCapped(t *testing.T) {
	base := time.Second

	for attempt, want := range map[int]time.Duration{0: time.Second, 1: 2 * time.Second, 3: 8 * time.Second} {
		got := backoffFor(base, attempt)
		if got < want*3/4 || got > want*5/4 {
			t.Errorf("attempt %d waited %v, want %v ±25%%", attempt, got, want)
		}
	}

	if got := backoffFor(base, 20); got > maxBackoff {
		t.Errorf("waited %v, past the %v cap", got, maxBackoff)
	}
}
