// Package worker runs document parses in the background. Parsing takes minutes
// per document, so the HTTP layer only ever queues work here.
package worker

import (
	"context"
	"log/slog"

	parseuc "github.com/moeghifar/hawkeye/module/parses/usecase/parse"
)

type Worker struct {
	jobs chan string
	run  func(ctx context.Context, docID string) error
}

// New creates a worker with a bounded queue. Enqueue never blocks, so a full
// queue is reported to the caller rather than stalling an HTTP handler.
func New(size int, run func(ctx context.Context, docID string) error) *Worker {
	if size < 1 {
		size = 1
	}
	return &Worker{jobs: make(chan string, size), run: run}
}

func (w *Worker) Enqueue(docID string) bool {
	select {
	case w.jobs <- docID:
		return true
	default:
		return false
	}
}

// Start processes jobs until ctx is cancelled. One document at a time: the OCR
// sidecar is the bottleneck and liteparse already fans out across pages within
// a single request.
func (w *Worker) Start(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				slog.InfoContext(ctx, "parse worker stopped")
				return

			case docID := <-w.jobs:
				if err := w.run(ctx, docID); err != nil {
					slog.ErrorContext(ctx, "parse failed", "doc_id", docID, "error", err)
				}
			}
		}
	}()
}

// Ensure the worker satisfies the usecase's queue contract.
var _ parseuc.Queue = (*Worker)(nil)
