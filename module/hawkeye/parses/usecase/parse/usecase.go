package parse

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"sort"
	"time"

	"github.com/moeghifar/hawkeye/lib/paginate"
	docentity "github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	document "github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository/object"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository/parser"
	parsesvc "github.com/moeghifar/hawkeye/module/hawkeye/parses/service/parse"
)

// TriageJob is one document on its way to the triage pool, together with how it
// got there.
//
// Claimed travels with the id because the two routes into the pool differ on
// exactly this and on nothing else: a document handed down the channel is owned
// by nobody yet and Run has to win the claim, while one read out of the database
// by the pool's fallback was claimed as it was read. A bare id cannot say which
// route it took, and a handler that assumes the wrong one leaves the document in
// PARSING with no runner behind it — which a restart does not fix, because the
// document it releases comes back down the same route.
type TriageJob struct {
	DocID string
	// Claimed is true when the sender already owns the document. It is what Run
	// is told, so it does not try to claim a second time and lose to itself.
	Claimed bool
}

// Queue hands a document to the triage pool.
type Queue interface {
	Enqueue(job TriageJob) bool
}

// PageQueue hands one triaged page to a parse pool, which batches it with
// whatever else has arrived. There are two of them — one per kind of page —
// because an OCR call and a plain call compete for different capacity upstream,
// must not wait behind each other, and batch at different sizes.
type PageQueue interface {
	Enqueue(job PageJob) bool
}

// ScreenshotQueue hands one stored page to the screenshot pool, which batches
// it into a /screenshots call. It is its own pool because the render is the
// expensive half of a plain batch and nothing waits on it.
type ScreenshotQueue interface {
	Enqueue(job ScreenshotJob) bool
}

// BatchJob is one parser call: the pages to ask for, and enough about the
// document to ask for them. A parse pool assembles one from the pages it has
// accumulated; it is never queued, so it carries no numbering of its own.
type BatchJob struct {
	DocID     string
	Filename  string
	DocDir    string
	ObjectKey string
	Batch     Batch
}

// Stages a run moves through, in order. They are logged on the way in and on
// the way out of each step, so the last stage in the log is where a stalled
// parse stopped — including the steps that never reach liteparse and so leave
// nothing in the parser's own log.
const (
	stageLoadDoc        = "load_doc"
	stageTriage         = "triage"
	stageStoredPages    = "stored_pages"
	stageBeginParse     = "begin_parse"
	stageDispatch       = "dispatch"
	stageBatch          = "batch"
	stageFetchObject    = "fetch_object"
	stageParserText     = "parser_text"
	stageParserImages   = "parser_images"
	stageSavePages      = "save_pages"
	stageAdvance        = "advance_progress"
	stageAssertComplete = "assert_complete"
	stageFinish         = "finish"
)

// sinceMS is the elapsed milliseconds, the unit every duration is logged in.
func sinceMS(start time.Time) int64 { return time.Since(start).Milliseconds() }

// Options are the orchestration knobs that come from config.
//
// Batch sizes are not here any more: the pools do the batching now, so a size
// is a property of the pool that accumulates it, not of the usecase that feeds
// it one page at a time.
type Options struct {
	// ParseDPI is recorded on every page rather than used here: empty text is
	// a DPI problem, and a row that does not say which DPI produced it cannot
	// be diagnosed after the fact.
	ParseDPI int
}

type useCase struct {
	parses  parsesvc.ParseService
	parser  parser.ParserRepository
	objects object.ObjectRepository
	docs    document.DocumentUsecase

	// One queue per stage: triage plans a document, then hands its batches to
	// whichever parse pool can run them.
	queue      Queue
	plainQueue PageQueue
	ocrQueue   PageQueue
	shotQueue  ScreenshotQueue

	opts Options
}

// Queues are the four pools this usecase feeds. They are a struct rather than
// four arguments so a caller cannot silently swap the OCR queue for the plain
// one.
type Queues struct {
	Triage     Queue
	ParseNoOCR PageQueue
	ParseOCR   PageQueue
	Screenshot ScreenshotQueue
}

func Init(
	parses parsesvc.ParseService,
	parserRepo parser.ParserRepository,
	objects object.ObjectRepository,
	docs document.DocumentUsecase,
	queues Queues,
	opts Options,
) *useCase {
	return &useCase{
		parses:     parses,
		parser:     parserRepo,
		objects:    objects,
		docs:       docs,
		queue:      queues.Triage,
		plainQueue: queues.ParseNoOCR,
		ocrQueue:   queues.ParseOCR,
		shotQueue:  queues.Screenshot,
		opts:       opts,
	}
}

// NextQueued claims the document that has been waiting longest, for a triage
// runner that found its channel empty. It is the durable half of the queue: a
// restart, or a channel that was full when Start ran, leaves the row in QUEUED
// and this is what finds it.
func (uc *useCase) NextQueued(ctx context.Context) (TriageJob, bool) {
	id, ok, err := uc.docs.ClaimNextQueued(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "claim next queued failed", "error", err)
		return TriageJob{}, false
	}
	if !ok {
		return TriageJob{}, false
	}
	slog.InfoContext(ctx, "parse claimed from database", "doc_id", id)
	// Claimed: the read and the claim were one statement, so this document is
	// already in PARSING and owned by this runner.
	return TriageJob{DocID: id, Claimed: true}, true
}

func (uc *useCase) Start(ctx context.Context, docIDs []string) []StartResult {
	results := make([]StartResult, 0, len(docIDs))

	for _, id := range docIDs {
		if _, err := uc.docs.GetByID(ctx, id); err != nil {
			results = append(results, StartResult{DocID: id, Reason: ReasonNotFound})
			continue
		}

		// Queueing is atomic, so a second request for a document already
		// queued or being parsed is accepted-but-not-restarted rather than a
		// duplicate job.
		queued, err := uc.docs.QueueForParsing(ctx, id)
		if err != nil {
			slog.ErrorContext(ctx, "queue for parsing failed", "doc_id", id, "error", err)
			results = append(results, StartResult{DocID: id, Reason: ReasonNotFound})
			continue
		}
		if !queued {
			slog.InfoContext(ctx, "parse not started", "doc_id", id, "reason", ReasonAlreadyParsing)
			results = append(results, StartResult{DocID: id, Reason: ReasonAlreadyParsing})
			continue
		}

		// The channel is the fast path, not the record. A full one costs
		// latency — the document waits for a runner to poll — and nothing
		// else, because the row already says it was asked for.
		// Unclaimed: the row says QUEUED and nothing owns it yet, so whichever
		// runner picks it up has to win the claim before it parses.
		if !uc.queue.Enqueue(TriageJob{DocID: id}) {
			slog.WarnContext(ctx, "parse queued to database only",
				"doc_id", id, "reason", "channel_full")
		}

		slog.InfoContext(ctx, "parse queued", "doc_id", id)
		results = append(results, StartResult{DocID: id, Accepted: true})
	}

	return results
}

// Run triages one document and hands its batches to the parse pools as it
// goes. It returns when the walk is done, with the pages still being parsed.
//
// Dispatch is per triage window, not at the end of the walk. A window's
// verdicts are planned and queued the moment they arrive, so the parse pools
// start within one window of the run rather than after the whole document has
// been triaged — on a 2121-page document that is the difference between the
// pools idling for ~15 minutes and starting after the first ~50 seconds.
//
// Triage runs on every attempt, including a resumed one. It is the only source
// of the page count and the per-page OCR verdict, so running it unconditionally
// is what keeps that metadata uniform across every document rather than present
// only on the pages of a first attempt.
//
// Every stage announces itself before it blocks and again when it returns, so a
// run that stops making progress is read off the log by its last stage rather
// than guessed at: a parse can stall inside any of them, and the ones that
// never reach liteparse leave no trace upstream.
func (uc *useCase) Run(ctx context.Context, docID string, claimed bool) error {
	runStarted := time.Now()
	slog.InfoContext(ctx, "parse run started", "doc_id", docID, "stage", stageLoadDoc)

	// A document can reach a runner twice — once down the channel, once from
	// the database fallback — and the claim is what decides which of them
	// parses it. NextQueued has already claimed the one it returned, so only
	// the channel path claims here; a claim it loses means the other runner
	// has the document and this one has nothing to do.
	if !claimed {
		won, err := uc.docs.ClaimQueued(ctx, docID)
		if err != nil {
			slog.ErrorContext(ctx, "parse stage failed", "doc_id", docID, "stage", stageLoadDoc, "error", err)
			return fmt.Errorf("parses.Run: %w", err)
		}
		if !won {
			slog.InfoContext(ctx, "parse skipped", "doc_id", docID, "reason", ReasonAlreadyParsing)
			return nil
		}
	}

	doc, err := uc.docs.GetByID(ctx, docID)
	if err != nil {
		slog.ErrorContext(ctx, "parse stage failed", "doc_id", docID, "stage", stageLoadDoc, "error", err)
		return fmt.Errorf("parses.Run: %w", err)
	}
	slog.InfoContext(ctx, "parse document loaded", "doc_id", docID, "stage", stageLoadDoc,
		"filename", doc.Filename, "object_key", doc.ObjectKey, "size_bytes", doc.SizeBytes,
		"attempt", doc.ParseAttempt)

	// Pages already stored are skipped: SavePage upserts, so a re-run is
	// wasteful rather than wrong — but on a 2000-page document that waste is
	// the difference between one batch and fifty minutes.
	slog.InfoContext(ctx, "parse stage started", "doc_id", docID, "stage", stageStoredPages)
	done, err := uc.parses.ParsedPages(ctx, docID)
	if err != nil {
		return uc.fail(ctx, docID, stageStoredPages, err)
	}
	stored := make(map[int]bool, len(done))
	for _, p := range done {
		stored[p] = true
	}
	slog.InfoContext(ctx, "parse stage finished", "doc_id", docID, "stage", stageStoredPages,
		"already_stored", len(done))

	// The page count is not known yet — that is what the walk is discovering —
	// so the totals are zero until it ends. Zero total_page is also how a batch
	// runner knows more pages may still be coming and that it must not finish
	// the document.
	if err := uc.docs.BeginParse(ctx, docID, 0, 0, len(done)); err != nil {
		return uc.fail(ctx, docID, stageBeginParse, err)
	}

	// liteparse is stateless, so every call re-uploads the document.
	open := func() (io.ReadCloser, error) { return uc.objects.Get(ctx, doc.ObjectKey) }
	docDir := path.Dir(doc.ObjectKey)

	slog.InfoContext(ctx, "parse stage started", "doc_id", docID, "stage", stageTriage)
	triageStarted := time.Now()

	total, ocrPages, dispatched := 0, 0, 0
	windows := 0

	err = uc.parser.TriageStream(ctx, doc.Filename, open, func(pages []parser.PageTriage) error {
		windows++
		windowStarted := time.Now()

		todo := make([]parser.PageTriage, 0, len(pages))
		windowOCR := 0
		for _, pg := range pages {
			total++
			if pg.NeedsOCR {
				ocrPages++
				windowOCR++
			}
			if !stored[pg.Page] {
				todo = append(todo, pg)
			}
		}

		// Queued page by page, in the order the verdicts came back. Nothing is
		// planned here: the pools accumulate what arrives, so a page is on its
		// way to a parser call the moment triage has judged it.
		if err := uc.dispatch(ctx, doc.ID, doc.Filename, docDir, doc.ObjectKey, todo); err != nil {
			return err
		}
		dispatched += len(todo)

		slog.InfoContext(ctx, "triage window dispatched", "doc_id", docID, "stage", stageDispatch,
			"window", windows, "pages", len(pages), "ocr_pages", windowOCR,
			"already_stored", len(pages)-len(todo), "dispatched", len(todo),
			"dispatched_so_far", dispatched, "duration_ms", sinceMS(windowStarted))
		return nil
	})
	if err != nil {
		// dispatch has already failed the document when the error came from
		// there; failing it again is idempotent and covers a triage error.
		return uc.fail(ctx, docID, stageTriage, err)
	}

	slog.InfoContext(ctx, "parse stage finished", "doc_id", docID, "stage", stageTriage,
		"pages", total, "ocr_pages", ocrPages, "windows", windows,
		"dispatched", dispatched, "duration_ms", sinceMS(triageStarted))

	// The count is known now, so the document gets its totals — and with them
	// the marker that lets a batch finish it.
	if err := uc.docs.SetParseTotals(ctx, docID, total, ocrPages); err != nil {
		return uc.fail(ctx, docID, stageBeginParse, err)
	}

	slog.InfoContext(ctx, "parse plan ready", "doc_id", docID, "stage", stageBeginParse,
		"pages", total, "ocr_pages", ocrPages, "resumed", len(done),
		"dispatched", dispatched, "duration_ms", sinceMS(runStarted))

	// Whoever stores the last page finishes the document — but the last page
	// may already have been stored while total_page was still zero, in which
	// case no batch will ever look again. This is that check.
	return uc.completeIfDone(ctx, docID, total)
}

// dispatch hands every triaged page to the pool that parses its kind. Nothing
// is parsed here: the triage runner is released as soon as the pages are
// queued, so one document's OCR pages never hold up the next document's triage.
//
// A full queue fails the document rather than dropping the page. A dropped page
// would leave a document that can never reach its page count, stuck in PARSING
// until a restart releases it; failing it now returns it to IDLE with a reason,
// which is retryable.
func (uc *useCase) dispatch(
	ctx context.Context,
	docID, filename, docDir, objectKey string,
	pages []parser.PageTriage,
) error {
	plain, ocr := 0, 0

	for _, page := range pages {
		job := PageJob{
			DocID:     docID,
			Filename:  filename,
			DocDir:    docDir,
			ObjectKey: objectKey,
			OCR:       page.NeedsOCR,
			Triage:    page,
		}

		queue := uc.plainQueue
		if page.NeedsOCR {
			queue = uc.ocrQueue
		}

		if !queue.Enqueue(job) {
			return uc.fail(ctx, docID, stageDispatch,
				fmt.Errorf("%s parse queue is full at page %d", kindOf(page.NeedsOCR), page.Page))
		}

		if page.NeedsOCR {
			ocr++
		} else {
			plain++
		}
	}

	slog.DebugContext(ctx, "parse pages dispatched", "doc_id", docID, "stage", stageDispatch,
		"plain_pages", plain, "ocr_pages", ocr)
	return nil
}

// RunBatch parses one batch and, if it was the one that completed the document,
// finishes it. A parse pool's runner calls this.
//
// Completion is decided from stored rows rather than from a counter, because
// the batches of one document are spread across two pools and neither knows
// what the other has done. Whoever stores the last page sees the full count.
func (uc *useCase) RunBatch(ctx context.Context, pages []PageJob) error {
	job, ok := assemble(pages)
	if !ok {
		return nil
	}

	open := func() (io.ReadCloser, error) { return uc.objects.Get(ctx, job.ObjectKey) }

	if err := uc.runBatch(ctx, job.DocID, job.Filename, job.DocDir, open, job.Batch); err != nil {
		return uc.fail(ctx, job.DocID, stageBatch, err)
	}

	// The pages are stored, so the render has a row to attach to. It is queued
	// rather than run here: a /screenshots call returns a PNG per page and is
	// most of a plain batch's wall clock, and nothing downstream — not the page
	// count, not completion — waits on it.
	uc.dispatchScreenshots(ctx, job)

	// The page count comes from the document, not from the job: a batch
	// dispatched mid-walk was queued before the count existed.
	doc, err := uc.docs.GetByID(ctx, job.DocID)
	if err != nil {
		slog.ErrorContext(ctx, "parse stage failed", "doc_id", job.DocID,
			"stage", stageAssertComplete, "error", err)
		return fmt.Errorf("parses.RunBatch: %w", err)
	}

	// Zero means triage is still walking and more pages may yet be planned.
	// Whoever sets the totals does the final check, so nothing is lost by
	// declining here.
	if doc.TotalPage == 0 {
		return nil
	}

	return uc.completeIfDone(ctx, job.DocID, doc.TotalPage)
}

// completeIfDone finishes the document when every page it has is stored, and
// says nothing otherwise. Both the last batch and the end of triage call it,
// because either can be the one that leaves nothing outstanding.
func (uc *useCase) completeIfDone(ctx context.Context, docID string, totalPages int) error {
	stored, err := uc.parses.ParsedPages(ctx, docID)
	if err != nil {
		slog.ErrorContext(ctx, "parse stage failed", "doc_id", docID,
			"stage", stageAssertComplete, "error", err)
		return fmt.Errorf("parses.completeIfDone: %w", err)
	}
	if len(stored) < totalPages {
		return nil
	}
	return uc.complete(ctx, docID, totalPages)
}

// complete marks a document FINISHED once every page is stored.
//
// The invariant: FINISHED means every page is stored. Without it a short
// response from liteparse ends as a complete-looking document with pages
// silently missing.
//
// Two runners can arrive here at once — the last plain batch and the last OCR
// batch finishing together — and both would write the same terminal state, so
// the write is left idempotent rather than locked.
func (uc *useCase) complete(ctx context.Context, docID string, totalPages int) error {
	if err := uc.docs.FinishParse(ctx, docID, docentity.ParseStateFinished, ""); err != nil {
		slog.ErrorContext(ctx, "parse stage failed", "doc_id", docID, "stage", stageFinish, "error", err)
		return fmt.Errorf("parses.complete: %w", err)
	}

	slog.InfoContext(ctx, "document parsed", "doc_id", docID, "stage", stageFinish,
		"pages", totalPages)
	return nil
}

// kindOf names a batch for a log line or an error.
func kindOf(ocr bool) string {
	if ocr {
		return "ocr"
	}
	return "plain"
}

// runBatch parses one batch's text and renders its images, then stores a row
// per page and advances the document's progress by the batch size.
func (uc *useCase) runBatch(
	ctx context.Context,
	docID, filename, docDir string,
	open func() (io.ReadCloser, error),
	batch Batch,
) error {
	started := time.Now()

	// OCR is the expensive leg — minutes per page against milliseconds — so a
	// batch says up front which kind it is. A run that looks hung is often an
	// OCR batch behaving normally.
	slog.InfoContext(ctx, "parse batch started", "doc_id", docID, "stage", stageBatch,
		"page_count", len(batch.Pages), "pages", batch.Pages, "ocr", batch.OCR)

	texts, err := withBody(ctx, docID, stageParserText, open, func(body io.ReadCloser) ([]parser.PageText, error) {
		return uc.parser.Text(ctx, filename, body, batch.Pages, batch.OCR)
	})
	if err != nil {
		return fmt.Errorf("pages %v: %w", batch.Pages, err)
	}

	// liteparse can return fewer pages than were asked for without erroring.
	// Treating that as success is how a document reaches FINISHED with pages
	// missing, so the requested set — not the returned one — is the contract.
	got := make(map[int]bool, len(texts))
	for _, t := range texts {
		got[t.Page] = true
	}
	for _, want := range batch.Pages {
		if !got[want] {
			return fmt.Errorf("pages %v: liteparse returned %d of %d, page %d missing",
				batch.Pages, len(texts), len(batch.Pages), want)
		}
	}

	// Per page, so a slow page is findable. Text is the payload the batch is
	// billed for; dividing it is honest enough and costs nothing.
	finished := time.Now()
	perPage := finished.Sub(started).Milliseconds() / int64(max(len(texts), 1))

	slog.DebugContext(ctx, "parse stage started", "doc_id", docID, "stage", stageSavePages,
		"page_count", len(texts))

	for _, text := range texts {
		triage := batch.Triage[text.Page]

		if err := uc.parses.SavePage(ctx, parsesvc.SavePageInput{
			DocumentID: docID,
			Page:       text.Page,
			Text:       text.Text,
			Markdown:   text.Markdown,
			NeedsOCR:   triage.NeedsOCR,
			OCRReasons: triage.Reasons,
			ParseDPI:   uc.opts.ParseDPI,
			DurationMS: perPage,
			StartedAt:  started,
			FinishedAt: finished,

			TextLength:           triage.TextLength,
			TextCoverage:         triage.TextCoverage,
			HasSubstantialImages: triage.HasSubstantialImages,
			ImageBlockCount:      triage.ImageBlockCount,
			ImageCoverage:        triage.ImageCoverage,
			LargestImageCoverage: triage.LargestImageCoverage,
			FullPageImage:        triage.FullPageImage,
			IsGarbled:            triage.IsGarbled,
			PageArea:             triage.PageArea,
		}); err != nil {
			slog.ErrorContext(ctx, "parse stage failed", "doc_id", docID, "stage", stageSavePages,
				"page", text.Page, "error", err)
			return fmt.Errorf("page %d: %w", text.Page, err)
		}
	}

	// Progress moves per batch rather than per document: a large parse runs for
	// the better part of an hour, and a UI stuck at 0% looks broken.
	if err := uc.docs.AdvanceParsed(ctx, docID, len(texts)); err != nil {
		slog.ErrorContext(ctx, "parse stage failed", "doc_id", docID, "stage", stageAdvance,
			"pages", len(texts), "error", err)
		return err
	}

	slog.InfoContext(ctx, "parse batch finished", "doc_id", docID, "stage", stageBatch,
		"page_count", len(texts), "ocr", batch.OCR,
		"duration_ms", sinceMS(started), "per_page_ms", perPage)
	return nil
}

// dispatchScreenshots hands one finished batch's pages to the screenshot pool.
//
// A full queue is logged, not failed. The document is complete without its
// renders — the page rows are stored and the count is advanced — so failing it
// here would throw away a finished parse over an artefact, and a page with no
// image is already a case the reader handles.
func (uc *useCase) dispatchScreenshots(ctx context.Context, job BatchJob) {
	for _, page := range job.Batch.Pages {
		queued := uc.shotQueue.Enqueue(ScreenshotJob{
			DocID:     job.DocID,
			Filename:  job.Filename,
			DocDir:    job.DocDir,
			ObjectKey: job.ObjectKey,
			Page:      page,
		})
		if !queued {
			slog.WarnContext(ctx, "screenshot queue is full", "doc_id", job.DocID,
				"stage", stageDispatch, "page", page)
		}
	}
}

// RunScreenshots renders one pool's accumulated pages in a single parser call
// and attaches each PNG to the page row already stored for it. The screenshot
// pool calls this; it is exported so a job can be driven synchronously in
// tests.
//
// A failure here is logged and dropped rather than failing the document: the
// document has already been counted as parsed, and the only thing lost is an
// image the reader treats as optional.
func (uc *useCase) RunScreenshots(ctx context.Context, jobs []ScreenshotJob) error {
	if len(jobs) == 0 {
		return nil
	}

	first := jobs[0]
	pages := make([]int, 0, len(jobs))
	seen := make(map[int]bool, len(jobs))
	for _, j := range jobs {
		if seen[j.Page] {
			continue
		}
		seen[j.Page] = true
		pages = append(pages, j.Page)
	}
	sort.Ints(pages)

	started := time.Now()
	open := func() (io.ReadCloser, error) { return uc.objects.Get(ctx, first.ObjectKey) }

	images, err := withBody(ctx, first.DocID, stageParserImages, open, func(body io.ReadCloser) ([]parser.PageImage, error) {
		return uc.parser.Images(ctx, first.Filename, body, pages)
	})
	if err != nil {
		return fmt.Errorf("parses.RunScreenshots: pages %v: %w", pages, err)
	}

	stored := 0
	for _, img := range images {
		if err := uc.parses.SavePageImage(ctx, parsesvc.SavePageImageInput{
			DocumentID: first.DocID,
			DocDir:     first.DocDir,
			Page:       img.Page,
			PNG:        img.PNG,
			ImgWidth:   img.Width,
			ImgHeight:  img.Height,
			ImgMime:    img.MIMEType,
		}); err != nil {
			return fmt.Errorf("parses.RunScreenshots: page %d: %w", img.Page, err)
		}
		stored++
	}

	// Short is worth saying but not worth failing: liteparse can return fewer
	// pages than asked for, and unlike text there is nothing here that a
	// missing page makes wrong.
	if stored < len(pages) {
		slog.WarnContext(ctx, "no page image returned", "doc_id", first.DocID,
			"asked", len(pages), "rendered", stored)
	}

	slog.InfoContext(ctx, "screenshot batch finished", "doc_id", first.DocID,
		"page_count", stored, "duration_ms", sinceMS(started))
	return nil
}

// withBody opens the document, runs one parser call, and always closes the
// body — the pattern repeats for every call because the parser is stateless.
//
// The object fetch is logged in its own right. It is the step immediately
// before every parser call and the only one that can block with nothing to
// show for it at either end: liteparse never hears about the request, so a
// stall here is invisible in the parser's log and used to look like a parse
// that simply stopped.
func withBody[T any](
	ctx context.Context,
	docID, stage string,
	open func() (io.ReadCloser, error),
	call func(io.ReadCloser) ([]T, error),
) ([]T, error) {
	fetchStarted := time.Now()
	slog.DebugContext(ctx, "parse stage started", "doc_id", docID, "stage", stageFetchObject, "for", stage)

	body, err := open()
	if err != nil {
		slog.ErrorContext(ctx, "parse stage failed", "doc_id", docID, "stage", stageFetchObject,
			"for", stage, "duration_ms", sinceMS(fetchStarted), "error", err)
		return nil, err
	}
	defer body.Close()

	slog.DebugContext(ctx, "parse stage finished", "doc_id", docID, "stage", stageFetchObject,
		"for", stage, "duration_ms", sinceMS(fetchStarted))

	callStarted := time.Now()
	slog.DebugContext(ctx, "parse stage started", "doc_id", docID, "stage", stage)

	out, err := call(body)
	if err != nil {
		slog.ErrorContext(ctx, "parse stage failed", "doc_id", docID, "stage", stage,
			"duration_ms", sinceMS(callStarted), "error", err)
		return nil, err
	}

	slog.DebugContext(ctx, "parse stage finished", "doc_id", docID, "stage", stage,
		"returned", len(out), "duration_ms", sinceMS(callStarted))
	return out, nil
}

// fail returns the document to IDLE so it stays retryable, and records why.
// Pages already written are kept: a re-run resumes from them.
//
// The stage travels with the error so the log says which step gave up, not
// only that the run did.
func (uc *useCase) fail(ctx context.Context, docID, stage string, cause error) error {
	slog.ErrorContext(ctx, "parse stage failed", "doc_id", docID, "stage", stage, "error", cause)

	if err := uc.docs.FinishParse(ctx, docID, docentity.ParseStateIdle, cause.Error()); err != nil {
		slog.ErrorContext(ctx, "could not reset parse state", "doc_id", docID, "stage", stage, "error", err)
	}
	return fmt.Errorf("parses.Run: %w", cause)
}

func (uc *useCase) PageStats(ctx context.Context, docID string) (entity.PageStats, error) {
	return uc.parses.PageStats(ctx, docID)
}

func (uc *useCase) GetByID(ctx context.Context, id string) (entity.Parse, error) {
	parse, err := uc.parses.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return entity.Parse{}, err
		}
		return entity.Parse{}, fmt.Errorf("parses.GetByID: %w", err)
	}
	return parse, nil
}

func (uc *useCase) GetByDocPage(ctx context.Context, docID string, page int) (entity.Parse, error) {
	parse, err := uc.parses.GetByDocPage(ctx, docID, page)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return entity.Parse{}, err
		}
		return entity.Parse{}, fmt.Errorf("parses.GetByDocPage: %w", err)
	}
	return parse, nil
}

func (uc *useCase) OpenImage(ctx context.Context, id string) (io.ReadCloser, error) {
	rc, err := uc.parses.OpenImage(ctx, id)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("parses.OpenImage: %w", err)
	}
	return rc, nil
}

func (uc *useCase) ListOffset(ctx context.Context, docID string, page paginate.Offset) (parsesvc.ListResult, error) {
	if _, err := uc.docs.GetByID(ctx, docID); err != nil {
		return parsesvc.ListResult{}, entity.ErrDocNotFound
	}
	return uc.parses.ListOffset(ctx, docID, page)
}

func (uc *useCase) ListCursor(ctx context.Context, docID string, page paginate.Cursor) (parsesvc.CursorResult, error) {
	if _, err := uc.docs.GetByID(ctx, docID); err != nil {
		return parsesvc.CursorResult{}, entity.ErrDocNotFound
	}
	return uc.parses.ListCursor(ctx, docID, page)
}
