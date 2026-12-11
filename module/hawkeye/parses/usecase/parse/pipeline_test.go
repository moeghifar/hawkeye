package parse

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/moeghifar/hawkeye/lib/paginate"
	docentity "github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	docrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/doc"
	docsvc "github.com/moeghifar/hawkeye/module/hawkeye/docs/service/doc"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository/parser"
	parsesvc "github.com/moeghifar/hawkeye/module/hawkeye/parses/service/parse"
)

// The pipeline runs across three pools now, so its seams — triage plans, two
// queues carry, whoever stores the last page finishes — are only exercised
// together. These fakes stand in for the parser and the two stores so that
// whole path runs in a unit test.

type fakeParser struct {
	pages     []parser.PageTriage
	textCalls [][]int
	ocrCalls  []bool
	// imageCalls is one entry per /screenshots call, with the pages it asked
	// for. A parse batch must add nothing here: the render is another pool's.
	imageCalls [][]int
	// windowSize splits the triage into windows, the way the real parser walks
	// a long document. Zero means one window for the whole thing.
	windowSize int
	// onWindowDone runs after each window is handed over, so a test can watch
	// what the pools did with it before the next window is triaged.
	onWindowDone func(window int)
	short        map[int]bool // pages liteparse silently omits
	// gate runs inside Text, before it answers, so a test can hold a call open
	// and observe what else is running while it waits.
	gate func(ocr bool)
	mu   sync.Mutex
}

func (f *fakeParser) TriageStream(
	ctx context.Context,
	filename string,
	open func() (io.ReadCloser, error),
	onWindow func(pages []parser.PageTriage) error,
) error {
	size := f.windowSize
	if size < 1 {
		size = len(f.pages)
	}
	if size < 1 {
		return nil
	}

	for start, window := 0, 0; start < len(f.pages); start += size {
		window++
		if err := onWindow(f.pages[start:min(start+size, len(f.pages))]); err != nil {
			return err
		}
		if f.onWindowDone != nil {
			f.onWindowDone(window)
		}
	}
	return nil
}

func (f *fakeParser) Text(ctx context.Context, filename string, body io.Reader, pages []int, ocr bool) ([]parser.PageText, error) {
	f.mu.Lock()
	f.textCalls = append(f.textCalls, append([]int(nil), pages...))
	f.ocrCalls = append(f.ocrCalls, ocr)
	gate := f.gate
	f.mu.Unlock()

	if gate != nil {
		gate(ocr)
	}

	out := make([]parser.PageText, 0, len(pages))
	for _, p := range pages {
		if f.short[p] {
			continue
		}
		out = append(out, parser.PageText{Page: p, Text: fmt.Sprintf("page %d", p)})
	}
	return out, nil
}

func (f *fakeParser) Images(ctx context.Context, filename string, body io.Reader, pages []int) ([]parser.PageImage, error) {
	f.mu.Lock()
	f.imageCalls = append(f.imageCalls, append([]int(nil), pages...))
	f.mu.Unlock()

	out := make([]parser.PageImage, 0, len(pages))
	for _, p := range pages {
		out = append(out, parser.PageImage{Page: p, PNG: []byte{1}, MIMEType: "image/png"})
	}
	return out, nil
}

type fakeObjects struct{}

func (fakeObjects) Put(ctx context.Context, key string, r io.Reader) error { return nil }
func (fakeObjects) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("pdf")), nil
}

// fakeParses records stored pages. SavePage upserts, like the real one, and
// images land separately — the screenshot pool writes them after the fact.
type fakeParses struct {
	mu     sync.Mutex
	saved  map[int]bool
	images map[int]bool
	// ocr is the stored verdict per page, which is what the real Stats counts
	// — the document's own ocr_page_count is the plan, not the outcome.
	ocr map[int]bool
}

func (f *fakeParses) SavePage(ctx context.Context, in parsesvc.SavePageInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saved == nil {
		f.saved = map[int]bool{}
		f.ocr = map[int]bool{}
	}
	f.saved[in.Page] = true
	f.ocr[in.Page] = in.NeedsOCR
	return nil
}

func (f *fakeParses) SavePageImage(ctx context.Context, in parsesvc.SavePageImageInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.images == nil {
		f.images = map[int]bool{}
	}
	f.images[in.Page] = true
	return nil
}

// storedImages is the pages that have a render attached.
func (f *fakeParses) storedImages() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]int, 0, len(f.images))
	for p := range f.images {
		out = append(out, p)
	}
	sort.Ints(out)
	return out
}

func (f *fakeParses) PageStats(ctx context.Context, docID string) (entity.PageStats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	stats := entity.PageStats{Parsed: len(f.saved), Screenshot: len(f.images)}
	for page := range f.saved {
		if f.ocr[page] {
			stats.OCR++
		}
	}
	return stats, nil
}

func (f *fakeParses) ParsedPages(ctx context.Context, docID string) ([]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]int, 0, len(f.saved))
	for p := range f.saved {
		out = append(out, p)
	}
	return out, nil
}

func (f *fakeParses) GetByID(ctx context.Context, id string) (entity.Parse, error) {
	return entity.Parse{}, nil
}

func (f *fakeParses) GetByDocPage(ctx context.Context, docID string, page int) (entity.Parse, error) {
	return entity.Parse{}, nil
}
func (f *fakeParses) OpenImage(ctx context.Context, id string) (io.ReadCloser, error) {
	return nil, nil
}
func (f *fakeParses) ListOffset(ctx context.Context, docID string, page paginate.Offset) (parsesvc.ListResult, error) {
	return parsesvc.ListResult{}, nil
}
func (f *fakeParses) ListCursor(ctx context.Context, docID string, page paginate.Cursor) (parsesvc.CursorResult, error) {
	return parsesvc.CursorResult{}, nil
}

// fakeDocs records the parse lifecycle: what state the document ended in, and
// what error it carries.
type fakeDocs struct {
	mu         sync.Mutex
	doc        docentity.Doc
	state      docentity.ParseState
	parseErr   string
	advanced   int
	beginTotal int
	totalPage  int
	ocrPages   int
	finishes   int
	queued     map[string]bool
	claims     int
}

func (f *fakeDocs) GetByID(ctx context.Context, id string) (docentity.Doc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	doc := f.doc
	doc.TotalPage = f.totalPage
	return doc, nil
}

func (f *fakeDocs) SetParseTotals(ctx context.Context, id string, total, ocrPages int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.totalPage = total
	f.ocrPages = ocrPages
	return nil
}

func (f *fakeDocs) BeginParse(ctx context.Context, id string, total, ocrPages, alreadyDone int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.beginTotal = total
	return nil
}

func (f *fakeDocs) FinishParse(ctx context.Context, id string, state docentity.ParseState, parseErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = state
	f.parseErr = parseErr
	f.finishes++
	return nil
}

func (f *fakeDocs) AdvanceParsed(ctx context.Context, id string, delta int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.advanced += delta
	return nil
}

// The queue lifecycle. queued stands in for the QUEUED rows a real database
// would hold; claims counts how many times a document was actually won, which
// is what proves a document reached by both paths is only parsed once.
func (f *fakeDocs) QueueForParsing(ctx context.Context, id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.queued == nil {
		f.queued = map[string]bool{}
	}
	if f.queued[id] {
		return false, nil
	}
	f.queued[id] = true
	return true, nil
}

func (f *fakeDocs) ClaimQueued(ctx context.Context, id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.queued == nil || !f.queued[id] {
		return false, nil
	}
	delete(f.queued, id)
	f.claims++
	return true, nil
}

func (f *fakeDocs) ClaimNextQueued(ctx context.Context) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := range f.queued {
		delete(f.queued, id)
		f.claims++
		return id, true, nil
	}
	return "", false, nil
}
func (f *fakeDocs) SetParseState(ctx context.Context, id string, state docentity.ParseState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = state
	return nil
}
func (f *fakeDocs) ResetStuckParsing(ctx context.Context) (int64, error) { return 0, nil }
func (f *fakeDocs) Upload(ctx context.Context, in docsvc.UploadInput) (docentity.Doc, error) {
	return docentity.Doc{}, nil
}
func (f *fakeDocs) ListOffset(ctx context.Context, filter docrepo.ListFilter, page paginate.Offset) (docsvc.ListResult, error) {
	return docsvc.ListResult{}, nil
}
func (f *fakeDocs) ListCursor(ctx context.Context, page paginate.Cursor) (docsvc.CursorResult, error) {
	return docsvc.CursorResult{}, nil
}
func (f *fakeDocs) Delete(ctx context.Context, id string) error { return nil }
func (f *fakeDocs) SetTags(ctx context.Context, id string, paths []string) (docentity.Doc, error) {
	return docentity.Doc{}, nil
}
func (f *fakeDocs) SetCategory(ctx context.Context, id, path string) (docentity.Doc, error) {
	return docentity.Doc{}, nil
}

// collector stands in for a parse pool: it keeps the pages that were queued
// and groups them the way the pool would, so a test can run the resulting
// calls itself, in whatever order it wants to prove something about.
type collector struct {
	mu    sync.Mutex
	pages []PageJob
	size  int
	full  bool
}

func (c *collector) Enqueue(job PageJob) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.full {
		return false
	}
	c.pages = append(c.pages, job)
	return true
}

func (c *collector) queued() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pages)
}

// batches is what the pool's ticker and size would have produced from what
// arrived: full batches as they filled, and a short last one on the tick.
func (c *collector) batches() [][]PageJob {
	c.mu.Lock()
	defer c.mu.Unlock()

	size := c.size
	if size < 1 {
		size = 1
	}

	var out [][]PageJob
	for start := 0; start < len(c.pages); start += size {
		out = append(out, c.pages[start:min(start+size, len(c.pages))])
	}
	return out
}

// shotCollector is the screenshot pool's channel, without its runners: it
// keeps what the usecase queued so a test can drive the batches itself.
type shotCollector struct {
	mu   sync.Mutex
	jobs []ScreenshotJob
	full bool
}

func (c *shotCollector) Enqueue(job ScreenshotJob) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.full {
		return false
	}
	c.jobs = append(c.jobs, job)
	return true
}

func (c *shotCollector) queued() []ScreenshotJob {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ScreenshotJob(nil), c.jobs...)
}

type docQueue struct {
	ids  []string
	jobs []TriageJob
}

func (q *docQueue) Enqueue(job TriageJob) bool {
	q.ids = append(q.ids, job.DocID)
	q.jobs = append(q.jobs, job)
	return true
}

type pipeline struct {
	uc     *useCase
	parser *fakeParser
	parses *fakeParses
	docs   *fakeDocs
	plain  *collector
	ocr    *collector
	shots  *shotCollector
}

// newPipeline builds a document of total pages with the listed ones scanned,
// feeding two collectors that batch at the two pools' sizes.
func newPipeline(t *testing.T, total int, ocrPages []int, plainSize, ocrSize int) pipeline {
	t.Helper()

	p := pipeline{
		parser: &fakeParser{pages: triage(total, ocrPages...)},
		parses: &fakeParses{},
		docs: &fakeDocs{doc: docentity.Doc{
			ID: "doc-1", Filename: "doc.pdf", ObjectKey: "dev/docs-doc-1/original.pdf",
		}},
		plain: &collector{size: plainSize},
		ocr:   &collector{size: ocrSize},
		shots: &shotCollector{},
	}
	p.uc = Init(p.parses, p.parser, fakeObjects{}, p.docs,
		Queues{Triage: &docQueue{}, ParseNoOCR: p.plain, ParseOCR: p.ocr, Screenshot: p.shots},
		Options{})
	return p
}

// allBatches is every call both pools would make, plain first then OCR.
func (p pipeline) allBatches() [][]PageJob {
	return append(p.plain.batches(), p.ocr.batches()...)
}

// runAll drains both collectors through RunBatch, plain first then OCR.
func (p pipeline) runAll(t *testing.T) {
	t.Helper()
	for i, batch := range p.allBatches() {
		if err := p.uc.RunBatch(context.Background(), batch); err != nil {
			t.Fatalf("RunBatch(batch %d): %v", i+1, err)
		}
	}
}

// TestPipelineParsesEveryPage is the whole path: triage plans, the two queues
// carry, and the document ends FINISHED with every page stored exactly once.
func TestPipelineParsesEveryPage(t *testing.T) {
	p := newPipeline(t, 20, []int{1, 5, 6, 10, 13}, 250, 50)

	if err := p.uc.Run(context.Background(), "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Every page reaches a pool, routed by its verdict: 15 plain, 5 scanned.
	if p.plain.queued() != 15 || p.ocr.queued() != 5 {
		t.Fatalf("queued plain=%d ocr=%d pages, want 15 and 5", p.plain.queued(), p.ocr.queued())
	}
	// Nothing is parsed by triage itself — that was the point of the split.
	if len(p.parser.textCalls) != 0 {
		t.Fatalf("triage made %d parse calls, want 0", len(p.parser.textCalls))
	}

	p.runAll(t)

	if len(p.parses.saved) != 20 {
		t.Fatalf("stored %d pages, want 20", len(p.parses.saved))
	}
	if p.docs.state != docentity.ParseStateFinished {
		t.Fatalf("document ended %q with error %q, want FINISHED", p.docs.state, p.docs.parseErr)
	}
	if p.docs.advanced != 20 {
		t.Errorf("progress advanced by %d, want 20", p.docs.advanced)
	}
}

// TestPipelineSendsOCRPagesToTheOCRQueue: the routing is the reason there are
// two queues, and a page in the wrong one is parsed with the wrong ocrEnabled.
func TestPipelineSendsOCRPagesToTheOCRQueue(t *testing.T) {
	p := newPipeline(t, 20, []int{1, 5, 6, 10, 13}, 250, 50)

	if err := p.uc.Run(context.Background(), "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, job := range p.plain.pages {
		if job.OCR {
			t.Errorf("a scanned page was queued on the plain pool: %d", job.Triage.Page)
		}
	}
	for _, job := range p.ocr.pages {
		if !job.OCR {
			t.Errorf("a plain page was queued on the OCR pool: %d", job.Triage.Page)
		}
	}

	// The five non-adjacent scanned pages become one call, not five: the batch
	// size is 50 and they all fit.
	ocrBatches := p.ocr.batches()
	if len(ocrBatches) != 1 || len(ocrBatches[0]) != 5 {
		t.Fatalf("OCR pool made %d calls, want the five scanned pages in one", len(ocrBatches))
	}

	p.runAll(t)

	// The OCR flag has to reach the parser, or the pages come back empty.
	var ocrCalls int
	for _, ocr := range p.parser.ocrCalls {
		if ocr {
			ocrCalls++
		}
	}
	if ocrCalls != 1 {
		t.Errorf("parser saw %d OCR-enabled calls, want 1", ocrCalls)
	}
}

// TestPipelineFinishesOnlyWhenTheLastBatchLands: with batches spread across two
// pools, an early batch must not finish the document.
func TestPipelineFinishesOnlyWhenTheLastBatchLands(t *testing.T) {
	// Batched small, so the document takes several calls to fill.
	p := newPipeline(t, 20, []int{1, 5, 6, 10, 13}, 4, 2)

	if err := p.uc.Run(context.Background(), "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}

	jobs := p.allBatches()
	for i, job := range jobs[:len(jobs)-1] {
		if err := p.uc.RunBatch(context.Background(), job); err != nil {
			t.Fatalf("RunBatch(%d): %v", i, err)
		}
		if p.docs.state == docentity.ParseStateFinished {
			t.Fatalf("document finished after batch %d of %d", i+1, len(jobs))
		}
	}

	if err := p.uc.RunBatch(context.Background(), jobs[len(jobs)-1]); err != nil {
		t.Fatalf("RunBatch(last): %v", err)
	}
	if p.docs.state != docentity.ParseStateFinished {
		t.Fatalf("document ended %q after its last batch, want FINISHED", p.docs.state)
	}
	if p.docs.finishes != 1 {
		t.Errorf("FinishParse called %d times, want 1", p.docs.finishes)
	}
}

// TestPipelineQueuesScreenshotsInsteadOfRenderingInline: the render is what
// made a plain batch slow, so a parse batch must not make a /screenshots call
// at all — it queues its stored pages and returns.
func TestPipelineQueuesScreenshotsInsteadOfRenderingInline(t *testing.T) {
	p := newPipeline(t, 20, []int{1, 5, 6, 10, 13}, 250, 50)

	if err := p.uc.Run(context.Background(), "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}
	p.runAll(t)

	if got := len(p.parser.imageCalls); got != 0 {
		t.Fatalf("parse batches made %d /screenshots calls, want 0", got)
	}
	if p.docs.state != docentity.ParseStateFinished {
		t.Fatalf("document ended %q with its renders still queued, want FINISHED", p.docs.state)
	}

	// Every page is queued for a render, each carrying what the call needs.
	queued := p.shots.queued()
	pages := make([]int, 0, len(queued))
	for _, job := range queued {
		if job.ObjectKey != "dev/docs-doc-1/original.pdf" || job.Filename != "doc.pdf" {
			t.Fatalf("screenshot job for page %d lost its document: %+v", job.Page, job)
		}
		pages = append(pages, job.Page)
	}
	sort.Ints(pages)

	want := make([]int, 20)
	for i := range want {
		want[i] = i + 1
	}
	if fmt.Sprint(pages) != fmt.Sprint(want) {
		t.Errorf("queued pages %v, want %v", pages, want)
	}
}

// TestRunScreenshotsAttachesRendersToStoredPages is the other half: the pool
// makes one call for its batch and each PNG lands on the row already there.
func TestRunScreenshotsAttachesRendersToStoredPages(t *testing.T) {
	p := newPipeline(t, 20, nil, 250, 50)

	if err := p.uc.Run(context.Background(), "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}
	p.runAll(t)

	// One batch of the pool's size, the way the batcher would hand it over.
	batch := p.shots.queued()[:10]
	if err := p.uc.RunScreenshots(context.Background(), batch); err != nil {
		t.Fatalf("RunScreenshots: %v", err)
	}

	if got := len(p.parser.imageCalls); got != 1 {
		t.Fatalf("made %d /screenshots calls for one batch, want 1", got)
	}
	if got := len(p.parser.imageCalls[0]); got != 10 {
		t.Errorf("call asked for %d pages, want the batch's 10", got)
	}

	want := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if got := p.parses.storedImages(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("pages with a render %v, want %v", got, want)
	}
}

// TestPipelineFailsOnAShortParserResponse: liteparse can return fewer pages
// than asked for without erroring, and treating that as success is how a
// document reaches FINISHED with pages missing.
func TestPipelineFailsOnAShortParserResponse(t *testing.T) {
	p := newPipeline(t, 20, nil, 250, 50)
	p.parser.short = map[int]bool{3: true}

	if err := p.uc.Run(context.Background(), "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var failed bool
	for _, job := range p.plain.batches() {
		if err := p.uc.RunBatch(context.Background(), job); err != nil {
			failed = true
		}
	}
	if !failed {
		t.Fatal("a batch missing a page succeeded")
	}
	if p.docs.state != docentity.ParseStateIdle {
		t.Errorf("document ended %q, want IDLE so it stays retryable", p.docs.state)
	}
	if p.docs.parseErr == "" {
		t.Error("the document carries no reason for the failure")
	}
}

// TestPipelineFailsWhenAQueueIsFull: a dropped batch would leave a document
// that can never reach its page count, stuck in PARSING until a restart.
func TestPipelineFailsWhenAQueueIsFull(t *testing.T) {
	p := newPipeline(t, 20, []int{1, 2}, 250, 50)
	p.ocr.full = true

	err := p.uc.Run(context.Background(), "doc-1", true)
	if err == nil {
		t.Fatal("dispatch succeeded with a full OCR queue")
	}
	if p.docs.state != docentity.ParseStateIdle {
		t.Errorf("document ended %q, want IDLE so it stays retryable", p.docs.state)
	}
	if !strings.Contains(p.docs.parseErr, "queue is full") {
		t.Errorf("parse error = %q, want it to name the full queue", p.docs.parseErr)
	}
}

// TestPipelineResumeFinishesAnAlreadyStoredDocument: a document whose pages are
// all stored has nothing to dispatch, and would otherwise sit in PARSING.
func TestPipelineResumeFinishesAnAlreadyStoredDocument(t *testing.T) {
	p := newPipeline(t, 20, nil, 250, 50)
	for i := 1; i <= 20; i++ {
		_ = p.parses.SavePage(context.Background(), parsesvc.SavePageInput{Page: i})
	}

	if err := p.uc.Run(context.Background(), "doc-1", true); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if p.plain.queued() != 0 || p.ocr.queued() != 0 {
		t.Errorf("queued %d plain and %d OCR pages for a stored document, want none",
			p.plain.queued(), p.ocr.queued())
	}
	if p.docs.state != docentity.ParseStateFinished {
		t.Fatalf("document ended %q, want FINISHED", p.docs.state)
	}
}
