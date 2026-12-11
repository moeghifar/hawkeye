package parser

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/moeghifar/hawkeye/infra"
)

// TestLiveTriageWalk times the real /is-complex walk against a real file and a
// real parser, one window at a time. It is the calibration the modelled sweep
// asks for: every constant in perf_test.go is a number that came from a run
// like this one, and a deployment that behaves differently makes those wrong.
//
//	LIVE_PARSER_URL=https://…/liteparse LIVE_PDF=./doc.pdf \
//	  go test ./module/hawkeye/parses/repository/parser -run TestLiveTriageWalk -v
//
// Skipped without both, so it never runs in CI.
func TestLiveTriageWalk(t *testing.T) {
	url := os.Getenv("LIVE_PARSER_URL")
	path := os.Getenv("LIVE_PDF")
	if url == "" || path == "" {
		t.Skip("set LIVE_PARSER_URL and LIVE_PDF to run the live triage walk")
	}

	window := 250
	repo := Init(infra.NewLiteparse(infra.LiteparseOptions{
		URL:     url,
		Timeout: time.Hour,
		Retries: 1,
	}), Options{TriageMaxPages: window})

	open := func() (io.ReadCloser, error) { return os.Open(path) }

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	started := time.Now()
	total, ocr, windows := 0, 0, 0

	err := repo.TriageStream(ctx, "doc.pdf", open, func(pages []PageTriage) error {
		windows++
		for _, p := range pages {
			total++
			if p.NeedsOCR {
				ocr++
			}
		}
		t.Logf("window %d: %d pages, %d need OCR, %.1fs elapsed",
			windows, len(pages), ocr, time.Since(started).Seconds())
		return nil
	})
	if err != nil {
		t.Fatalf("TriageStream after %d windows / %.1fs: %v", windows, time.Since(started).Seconds(), err)
	}

	elapsed := time.Since(started)
	t.Logf("walked %d pages (%d OCR, %.0f%%) in %d windows of %d, %.1fs total, %.1fs per window",
		total, ocr, float64(ocr)*100/float64(max(total, 1)), windows, window,
		elapsed.Seconds(), elapsed.Seconds()/float64(max(windows, 1)))
}
