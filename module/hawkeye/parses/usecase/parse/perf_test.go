package parse

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	docentity "github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository/parser"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/worker"
)

// The sweep answers "how should the three pools be sized?" without spending an
// hour of liteparse per answer.
//
// It runs the real pipeline — the real usecase, the real pools, the real
// batcher — against a parser that does no work and only sleeps for as long as
// the real one would. That is the whole trick: the thing under test is the
// scheduling, and the scheduling cannot tell a real 55-second call from a
// modelled one. What it cannot tell us is whether the model is right, which is
// why the constants below are measurements and not guesses, and why a real run
// is what recalibrates them.
//
//	go test ./module/hawkeye/parses/usecase/parse -run TestParseSweep -sweep -v
//
// Each case starts from an empty store and an unparsed document, so two runs of
// the same settings are comparable.

var sweep = flag.Bool("sweep", false, "run the parse throughput sweep")

// speedup compresses modelled time so a sweep finishes in seconds. Every
// duration below is divided by it, and every reported figure is multiplied back
// out, so the numbers are in real seconds throughout.
//
// It is a scale, not an approximation: the pipeline is waiting on the parser
// almost all of the time, so shrinking every wait by the same factor leaves the
// ordering of the settings intact.
const speedup = 500

// The measured document: an 11MB, 2121-page PDF.
//
// callOverhead is what one liteparse call costs before it looks at a page —
// the upload and re-open of the whole file, which is why batching pays at all.
// The per-page figures are what it then costs per page of that call.
const (
	callOverhead   = 55 * time.Second
	plainPerPage   = 290 * time.Millisecond
	ocrPerPage     = 20 * time.Second
	triageOverhead = 45 * time.Second
	triagePerPage  = 45 * time.Millisecond
)

// timedParser is the real parser's cost model and none of its behaviour.
type timedParser struct {
	pages      []parser.PageTriage
	windowSize int

	// sidecar is the OCR capacity upstream: how many pages liteparse can have
	// under OCR at one instant, across every caller. It is the constraint that
	// makes this model worth running — without it more OCR runners look free,
	// and they are not. One sidecar with NUM_WORKERS=4 is four.
	sidecar chan struct{}

	mu    sync.Mutex
	calls int
}

// ocrPage holds a sidecar slot for one page's OCR. Queueing behind it is
// exactly what a second OCR runner does when the sidecar is already full.
func (p *timedParser) ocrPage() {
	p.sidecar <- struct{}{}
	defer func() { <-p.sidecar }()
	p.sleep(ocrPerPage)
}

func (p *timedParser) sleep(d time.Duration) { time.Sleep(d / speedup) }

func (p *timedParser) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return p.calls
}

func (p *timedParser) TriageStream(
	ctx context.Context,
	filename string,
	open func() (io.ReadCloser, error),
	onWindow func(pages []parser.PageTriage) error,
) error {
	size := p.windowSize
	if size < 1 {
		size = len(p.pages)
	}

	for start := 0; start < len(p.pages); start += size {
		window := p.pages[start:min(start+size, len(p.pages))]
		p.count()
		p.sleep(triageOverhead + time.Duration(len(window))*triagePerPage)
		if err := onWindow(window); err != nil {
			return err
		}
	}
	return nil
}

func (p *timedParser) Text(ctx context.Context, filename string, body io.Reader, pages []int, ocr bool) ([]parser.PageText, error) {
	p.count()
	p.sleep(callOverhead)

	if ocr {
		// The pages of one call fan out across the sidecar's workers, and
		// contend there with every other OCR call in flight.
		var wg sync.WaitGroup
		for range pages {
			wg.Add(1)
			go func() {
				defer wg.Done()
				p.ocrPage()
			}()
		}
		wg.Wait()
	} else {
		p.sleep(time.Duration(len(pages)) * plainPerPage)
	}

	out := make([]parser.PageText, 0, len(pages))
	for _, n := range pages {
		out = append(out, parser.PageText{Page: n, Text: "x"})
	}
	return out, nil
}

func (p *timedParser) Images(ctx context.Context, filename string, body io.Reader, pages []int) ([]parser.PageImage, error) {
	// Rendering never OCRs, so it costs the plain rate whatever the batch is.
	p.count()
	p.sleep(callOverhead + time.Duration(len(pages))*plainPerPage)

	out := make([]parser.PageImage, 0, len(pages))
	for _, n := range pages {
		out = append(out, parser.PageImage{Page: n, PNG: []byte{1}, MIMEType: "image/png"})
	}
	return out, nil
}

// settings is one point in the sweep.
type settings struct {
	triageWindow int
	plainBatch   int
	plainRunners int
	ocrBatch     int
	ocrRunners   int
	// sidecar is upstream capacity, not ours to set from here. It is in the
	// sweep because every conclusion about the OCR pool depends on it.
	sidecar int
}

func (s settings) String() string {
	return fmt.Sprintf("triage=%d plain=%dx%d ocr=%dx%d sidecar=%d",
		s.triageWindow, s.plainBatch, s.plainRunners, s.ocrBatch, s.ocrRunners, s.sidecar)
}

// corpus builds the document the spec describes: 2000 pages, a few hundred of
// them scans and the rest text.
func corpus(total, scanned int) []parser.PageTriage {
	pages := make([]parser.PageTriage, 0, total)
	for n := 1; n <= total; n++ {
		// Spread the scans through the document rather than clustering them:
		// that is what a real scanned-insert PDF looks like, and it is what
		// makes both pools busy at once instead of in sequence.
		pages = append(pages, parser.PageTriage{Page: n, NeedsOCR: scanned > 0 && n%(total/scanned) == 0})
	}
	return pages
}

// runOnce parses one document end to end under the given settings and returns
// how long the whole thing took in modelled real time.
//
// Everything it touches is built fresh, so nothing carries over between cases:
// a new page store, a new document, a new parser, new pools.
func runOnce(t *testing.T, pages []parser.PageTriage, s settings) (time.Duration, int) {
	t.Helper()

	sidecar := s.sidecar
	if sidecar < 1 {
		sidecar = 4
	}
	p := &timedParser{
		pages: pages, windowSize: s.triageWindow,
		sidecar: make(chan struct{}, sidecar),
	}
	parses := &fakeParses{}
	docs := &fakeDocs{doc: docentity.Doc{
		ID: "doc-1", Filename: "doc.pdf", ObjectKey: "dev/docs-doc-1/original.pdf",
	}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var uc *useCase
	runBatch := func(ctx context.Context, batch []PageJob) error { return uc.RunBatch(ctx, batch) }

	plainPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-noocr", QueueSize: 8000, Size: s.plainBatch,
		Concurrency: s.plainRunners, Tick: 5 * time.Second / speedup, Key: keyByDoc,
	}, runBatch)
	ocrPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-ocr", QueueSize: 8000, Size: s.ocrBatch,
		Concurrency: s.ocrRunners, Tick: 5 * time.Second / speedup, Key: keyByDoc,
	}, runBatch)

	uc = Init(parses, p, fakeObjects{}, docs,
		Queues{Triage: &docQueue{}, ParseNoOCR: plainPool, ParseOCR: ocrPool, Screenshot: &shotCollector{}}, Options{})

	plainPool.Start(ctx)
	ocrPool.Start(ctx)

	started := time.Now()
	if err := uc.Run(ctx, "doc-1", true); err != nil {
		t.Fatalf("%s: Run: %v", s, err)
	}

	// Run returns when the walk ends; the pools are still working.
	deadline := time.After(120 * time.Second)
	for {
		docs.mu.Lock()
		state := docs.state
		docs.mu.Unlock()
		if state == docentity.ParseStateFinished {
			break
		}
		select {
		case <-deadline:
			parses.mu.Lock()
			stored := len(parses.saved)
			parses.mu.Unlock()
			t.Fatalf("%s: never finished; %d of %d pages stored", s, stored, len(pages))
		case <-time.After(time.Millisecond):
		}
	}
	elapsed := time.Since(started) * speedup

	parses.mu.Lock()
	stored := len(parses.saved)
	parses.mu.Unlock()
	if stored != len(pages) {
		t.Fatalf("%s: stored %d of %d pages", s, stored, len(pages))
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	return elapsed, p.calls
}

// TestParseSweep walks the settings and reports what each costs, cheapest last.
func TestParseSweep(t *testing.T) {
	if !*sweep {
		t.Skip("pass -sweep to run the throughput sweep")
	}

	// The sweep is about wall clock, and the pipeline logs a line per batch.
	quiet := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(quiet)

	// 2000 pages, 200 of them scans, the rest text — the spec's document.
	pages := corpus(2000, 200)

	// The sweep is in two halves. The first moves one knob at a time from the
	// spec's settings, with the sidecar fixed at what one liteparse replica
	// with NUM_WORKERS=4 actually offers. The second varies the sidecar, which
	// is the only thing that moves the OCR number and is not ours to set.
	cases := []settings{
		// Where this started: small windows, small batches, one runner each.
		{triageWindow: 120, plainBatch: 120, plainRunners: 1, ocrBatch: 5, ocrRunners: 1, sidecar: 4},
		// What the spec asks for.
		{triageWindow: 250, plainBatch: 250, plainRunners: 2, ocrBatch: 50, ocrRunners: 1, sidecar: 4},
		// Each knob moved on its own, from the spec's settings.
		{triageWindow: 1000, plainBatch: 250, plainRunners: 2, ocrBatch: 50, ocrRunners: 1, sidecar: 4},
		{triageWindow: 250, plainBatch: 500, plainRunners: 2, ocrBatch: 50, ocrRunners: 1, sidecar: 4},
		{triageWindow: 250, plainBatch: 1000, plainRunners: 2, ocrBatch: 50, ocrRunners: 1, sidecar: 4},
		{triageWindow: 250, plainBatch: 250, plainRunners: 4, ocrBatch: 50, ocrRunners: 1, sidecar: 4},
		{triageWindow: 250, plainBatch: 250, plainRunners: 2, ocrBatch: 100, ocrRunners: 1, sidecar: 4},
		{triageWindow: 250, plainBatch: 250, plainRunners: 2, ocrBatch: 50, ocrRunners: 2, sidecar: 4},
		{triageWindow: 250, plainBatch: 250, plainRunners: 2, ocrBatch: 50, ocrRunners: 4, sidecar: 4},
		// Everything this process controls, at once.
		{triageWindow: 500, plainBatch: 500, plainRunners: 4, ocrBatch: 50, ocrRunners: 4, sidecar: 4},
		// The same settings against more OCR capacity upstream.
		{triageWindow: 500, plainBatch: 500, plainRunners: 4, ocrBatch: 50, ocrRunners: 4, sidecar: 8},
		{triageWindow: 500, plainBatch: 500, plainRunners: 4, ocrBatch: 50, ocrRunners: 8, sidecar: 16},
	}

	type result struct {
		settings settings
		elapsed  time.Duration
		calls    int
	}
	results := make([]result, 0, len(cases))

	for _, c := range cases {
		elapsed, calls := runOnce(t, pages, c)
		results = append(results, result{settings: c, elapsed: elapsed, calls: calls})
		fmt.Fprintf(os.Stderr, "  %-46s %8.1fs  %4d calls\n", c, elapsed.Seconds(), calls)
	}

	sort.Slice(results, func(i, j int) bool { return results[i].elapsed < results[j].elapsed })

	fmt.Fprintf(os.Stderr, "\n  fastest: %s at %.1fs (%.1f min)\n",
		results[0].settings, results[0].elapsed.Seconds(), results[0].elapsed.Minutes())
	fmt.Fprintf(os.Stderr, "  slowest: %s at %.1fs (%.1f min)\n",
		results[len(results)-1].settings, results[len(results)-1].elapsed.Seconds(),
		results[len(results)-1].elapsed.Minutes())
}
