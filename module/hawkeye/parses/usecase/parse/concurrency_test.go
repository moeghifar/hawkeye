package parse

import (
	"context"
	"sync"
	"testing"
	"time"

	docentity "github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/worker"
)

// The claim these tests hold to account: triage hands a document's batches to
// both parse pools before it returns, and the two pools then work at the same
// time. They run the real worker.Pool rather than a collector, because the
// claim is about the pools, not about the plan.

const poolTick = 2 * time.Millisecond

// The two pools' batch sizes, as the deployment sets them.
const (
	plainBatch = 250
	ocrBatch   = 50
)

// keyByDoc is what the pools group a batch by: a parser call names one file.
func keyByDoc(job PageJob) string { return job.DocID }

// TestBothPoolsAreFedBeforeTriageReturns: the OCR batches must be queued by the
// time Run returns, not after the plain ones have been parsed. Were they
// dispatched lazily, the OCR pool would sit idle through the whole plain run.
func TestBothPoolsAreFedBeforeTriageReturns(t *testing.T) {
	p := newPipeline(t, 40, []int{1, 5, 6, 10, 13}, 250, 50)

	if err := p.uc.Run(context.Background(), "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if p.plain.queued() == 0 {
		t.Fatal("no plain pages were queued by the time triage returned")
	}
	if p.ocr.queued() == 0 {
		t.Fatal("no scanned pages were queued by the time triage returned")
	}
}

// TestPoolsRunAlongsideEachOther is the point of having two pools: a plain
// batch and an OCR batch are in flight at the same moment.
//
// Asserted by holding both kinds inside the parser until the other kind has
// arrived. If the pools were serial — one queue drained before the other, or
// one lock shared between them — neither would ever be released and the test
// would time out rather than pass slowly.
func TestPoolsRunAlongsideEachOther(t *testing.T) {
	p := newPipeline(t, 40, []int{1, 5, 6, 10, 13}, 250, 50)

	if err := p.uc.Run(context.Background(), "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}

	plainIn := make(chan struct{}, 8)
	ocrIn := make(chan struct{}, 8)
	release := make(chan struct{})

	// Gate the parser: announce arrival, then wait to be let go.
	p.parser.mu.Lock()
	p.parser.gate = func(ocr bool) {
		if ocr {
			ocrIn <- struct{}{}
		} else {
			plainIn <- struct{}{}
		}
		<-release
	}
	p.parser.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	plainPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-noocr", QueueSize: 64, Size: plainBatch, Concurrency: 2,
		Tick: poolTick, Key: keyByDoc,
	}, p.uc.RunBatch)
	ocrPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-ocr", QueueSize: 64, Size: ocrBatch, Concurrency: 1,
		Tick: poolTick, Key: keyByDoc,
	}, p.uc.RunBatch)

	plainPool.Start(ctx)
	ocrPool.Start(ctx)

	for _, job := range p.plain.pages {
		if !plainPool.Enqueue(job) {
			t.Fatal("plain pool refused a page")
		}
	}
	for _, job := range p.ocr.pages {
		if !ocrPool.Enqueue(job) {
			t.Fatal("OCR pool refused a page")
		}
	}

	deadline := time.After(5 * time.Second)
	select {
	case <-plainIn:
	case <-deadline:
		t.Fatal("no plain batch started")
	}
	select {
	case <-ocrIn:
	case <-deadline:
		t.Fatal("an OCR batch never started while a plain batch was running: the pools are serial")
	}

	close(release)
}

// TestOCRPoolIsNotBlockedByALongPlainQueue: the two pools have their own
// queues, so a document whose plain pages will take an hour must not delay its
// OCR pages behind them. This is what one shared pool used to get wrong.
func TestOCRPoolIsNotBlockedByALongPlainQueue(t *testing.T) {
	p := newPipeline(t, 400, []int{7}, 4, 5)

	if err := p.uc.Run(context.Background(), "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(p.plain.batches()) < 50 {
		t.Fatalf("expected a long plain queue to test against, got %d calls", len(p.plain.batches()))
	}

	started := make(chan struct{}, 1)
	var once sync.Once
	p.parser.mu.Lock()
	p.parser.gate = func(ocr bool) {
		if ocr {
			once.Do(func() { started <- struct{}{} })
		} else {
			// Plain batches are slow; the OCR pool must not wait for them.
			time.Sleep(50 * time.Millisecond)
		}
	}
	p.parser.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	plainPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-noocr", QueueSize: 256, Size: plainBatch, Concurrency: 1,
		Tick: poolTick, Key: keyByDoc,
	}, p.uc.RunBatch)
	ocrPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-ocr", QueueSize: 64, Size: ocrBatch, Concurrency: 1,
		Tick: poolTick, Key: keyByDoc,
	}, p.uc.RunBatch)

	plainPool.Start(ctx)
	ocrPool.Start(ctx)

	for _, job := range p.plain.pages {
		plainPool.Enqueue(job)
	}
	for _, job := range p.ocr.pages {
		ocrPool.Enqueue(job)
	}

	// One plain batch alone takes 50ms and there are ~100 of them queued; the
	// OCR batch has to start long before that queue drains.
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the OCR batch waited on the plain queue")
	}
}

// TestPipelineThroughRealPools runs the whole thing the way serve does: triage
// on its own pool, feeding two parse pools, ending in a FINISHED document.
func TestPipelineThroughRealPools(t *testing.T) {
	p := newPipeline(t, 40, []int{1, 5, 6, 10, 13}, 250, 50)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	plainPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-noocr", QueueSize: 64, Size: plainBatch, Concurrency: 2,
		Tick: poolTick, Key: keyByDoc,
	}, p.uc.RunBatch)
	ocrPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-ocr", QueueSize: 64, Size: ocrBatch, Concurrency: 1,
		Tick: poolTick, Key: keyByDoc,
	}, p.uc.RunBatch)

	// Rebuild the usecase against the real pools, then triage through its own.
	p.uc = Init(p.parses, p.parser, fakeObjects{}, p.docs,
		Queues{Triage: &docQueue{}, ParseNoOCR: plainPool, ParseOCR: ocrPool, Screenshot: &shotCollector{}},
		Options{})

	// Wired as the module wires it: the job says whether it arrived claimed and
	// the handler passes that through rather than deciding for itself.
	triagePool := worker.New(worker.Options[TriageJob]{
		Name: "parser", QueueSize: 8, Concurrency: 1, Tick: poolTick,
		Fallback: func(ctx context.Context) (TriageJob, bool) { return p.uc.NextQueued(ctx) },
	}, func(ctx context.Context, job TriageJob) error {
		return p.uc.Run(ctx, job.DocID, job.Claimed)
	})

	triagePool.Start(ctx)
	plainPool.Start(ctx)
	ocrPool.Start(ctx)

	// The document is asked for the way an HTTP request asks for it: the row
	// goes to QUEUED and the id goes down the channel. The runner claims it.
	if _, err := p.docs.QueueForParsing(ctx, "doc-1"); err != nil {
		t.Fatalf("QueueForParsing: %v", err)
	}
	if !triagePool.Enqueue(TriageJob{DocID: "doc-1"}) {
		t.Fatal("triage pool refused the document")
	}

	deadline := time.After(5 * time.Second)
	for {
		p.docs.mu.Lock()
		state := p.docs.state
		p.docs.mu.Unlock()

		if state == docentity.ParseStateFinished {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("document never finished; last state %q", state)
		case <-time.After(poolTick):
		}
	}

	p.parses.mu.Lock()
	defer p.parses.mu.Unlock()
	if len(p.parses.saved) != 40 {
		t.Errorf("stored %d pages, want 40", len(p.parses.saved))
	}
}

// TestBatchesParseWhileTriageIsStillWalking is the claim streaming dispatch
// makes: the pages of window 1 are already being parsed by liteparse while
// window 2 is still being triaged.
//
// Asserted from inside the walk. The parser blocks after handing over each
// window until it sees a batch from that window reach the parse pools; if
// dispatch waited for the walk to finish, that would never happen and the test
// would time out rather than pass slowly.
func TestBatchesParseWhileTriageIsStillWalking(t *testing.T) {
	p := newPipeline(t, 400, []int{1, 5, 6}, 250, 50)
	p.parser.windowSize = 100 // four windows

	parsed := make(chan int, 64)
	p.parser.gate = func(ocr bool) { parsed <- 1 }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	plainPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-noocr", QueueSize: 256, Size: plainBatch, Concurrency: 2,
		Tick: poolTick, Key: keyByDoc,
	}, p.uc.RunBatch)
	ocrPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-ocr", QueueSize: 256, Size: ocrBatch, Concurrency: 1,
		Tick: poolTick, Key: keyByDoc,
	}, p.uc.RunBatch)

	p.uc = Init(p.parses, p.parser, fakeObjects{}, p.docs,
		Queues{Triage: &docQueue{}, ParseNoOCR: plainPool, ParseOCR: ocrPool, Screenshot: &shotCollector{}},
		Options{})

	plainPool.Start(ctx)
	ocrPool.Start(ctx)

	// After each window but the last, wait for parsing to have begun. The walk
	// itself is blocked here, so anything that happens is happening early.
	var windowsSeenParsing int
	p.parser.onWindowDone = func(window int) {
		if window >= 4 {
			return
		}
		select {
		case <-parsed:
			windowsSeenParsing++
		case <-time.After(3 * time.Second):
			t.Errorf("window %d was triaged but nothing was parsing yet", window)
		}
	}

	if err := p.uc.Run(ctx, "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if windowsSeenParsing < 3 {
		t.Fatalf("parsing had started during %d of the first 3 windows, want 3", windowsSeenParsing)
	}
}

// TestDocumentFinishesWhenTheWalkOutrunsTheParsers: triage may still be walking
// when the last batch lands, and it may finish long before. Either order has to
// end FINISHED, which is why both the last batch and the end of the walk check.
func TestDocumentFinishesWhenTheWalkOutrunsTheParsers(t *testing.T) {
	for _, tc := range []struct {
		name       string
		windowSize int
	}{
		{name: "one window", windowSize: 0},
		{name: "many windows", windowSize: 25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipeline(t, 100, []int{1, 5, 6}, 250, 50)
			p.parser.windowSize = tc.windowSize

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			plainPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
				Name: "parse-noocr", QueueSize: 256, Size: plainBatch, Concurrency: 2,
				Tick: poolTick, Key: keyByDoc,
			}, p.uc.RunBatch)
			ocrPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
				Name: "parse-ocr", QueueSize: 256, Size: ocrBatch, Concurrency: 1,
				Tick: poolTick, Key: keyByDoc,
			}, p.uc.RunBatch)

			p.uc = Init(p.parses, p.parser, fakeObjects{}, p.docs,
				Queues{Triage: &docQueue{}, ParseNoOCR: plainPool, ParseOCR: ocrPool, Screenshot: &shotCollector{}},
				Options{})

			plainPool.Start(ctx)
			ocrPool.Start(ctx)

			if err := p.uc.Run(ctx, "doc-1", true); err != nil {
				t.Fatalf("Run: %v", err)
			}

			deadline := time.After(5 * time.Second)
			for {
				p.docs.mu.Lock()
				state := p.docs.state
				p.docs.mu.Unlock()
				if state == docentity.ParseStateFinished {
					break
				}
				select {
				case <-deadline:
					t.Fatalf("document never finished; last state %q", state)
				case <-time.After(poolTick):
				}
			}

			p.parses.mu.Lock()
			defer p.parses.mu.Unlock()
			if len(p.parses.saved) != 100 {
				t.Errorf("stored %d pages, want 100", len(p.parses.saved))
			}
		})
	}
}

// TestNoBatchFinishesTheDocumentMidWalk: while triage is still walking, the
// page count is not known, and a batch that finished the document on a partial
// count would mark it FINISHED with pages never planned.
func TestNoBatchFinishesTheDocumentMidWalk(t *testing.T) {
	p := newPipeline(t, 200, nil, 250, 50)
	p.parser.windowSize = 50

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	plainPool := worker.NewBatcher(worker.BatchOptions[PageJob]{
		Name: "parse-noocr", QueueSize: 256, Size: plainBatch, Concurrency: 2,
		Tick: poolTick, Key: keyByDoc,
	}, p.uc.RunBatch)

	p.uc = Init(p.parses, p.parser, fakeObjects{}, p.docs,
		Queues{Triage: &docQueue{}, ParseNoOCR: plainPool, ParseOCR: plainPool, Screenshot: &shotCollector{}},
		Options{})
	plainPool.Start(ctx)

	// Let each window's batches drain before the next window is triaged, so
	// every intermediate state is one where "everything so far" is stored.
	p.parser.onWindowDone = func(window int) {
		if window >= 4 {
			return
		}
		time.Sleep(40 * poolTick)

		p.docs.mu.Lock()
		state := p.docs.state
		p.docs.mu.Unlock()
		if state == docentity.ParseStateFinished {
			t.Errorf("document finished after window %d, with pages still untriaged", window)
		}
	}

	if err := p.uc.Run(ctx, "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}
}
