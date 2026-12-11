package parses

import (
	"context"
	"time"

	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/hawkeye/infra"
	document "github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository/parser"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/service"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/usecase"
	parseuc "github.com/moeghifar/hawkeye/module/hawkeye/parses/usecase/parse"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/worker"
)

// Pools are the four stages a parse moves through. They are separate because
// their work is not interchangeable: triage is one call per window, a plain
// batch returns in under a minute, an OCR batch can hold a runner for an hour,
// and a render is megabytes of PNG nothing downstream waits on. Sharing one
// pool lets the slowest kind starve the rest.
type Pools struct {
	Triage     *worker.Pool[parseuc.TriageJob]
	ParseNoOCR *worker.Batcher[parseuc.PageJob]
	ParseOCR   *worker.Batcher[parseuc.PageJob]
	Screenshot *worker.Batcher[parseuc.ScreenshotJob]
}

// Start launches all four. Order does not matter: a pool with an empty queue
// costs one wakeup per tick.
func (p Pools) Start(ctx context.Context) {
	p.Triage.Start(ctx)
	p.ParseNoOCR.Start(ctx)
	p.ParseOCR.Start(ctx)
	p.Screenshot.Start(ctx)
}

type Module struct {
	Repositories repository.Repositories
	Services     service.Services
	Usecases     usecase.Usecases
	Pools        Pools
}

// Init wires the parses module. The pools and the usecase know about each
// other — the usecase queues jobs, the pools run them — so the pools are
// created first with callbacks that close over the finished usecase.
func Init(deps *infra.Dependencies, conf config.Config, docs document.DocumentUsecase) Module {
	// The client is infra's, like every other third-party handle: the module
	// says what to parse, never how to reach the parser.
	repos := repository.Init(deps, deps.Liteparse, repository.Options{
		Parser: parser.Options{
			OCRServerURL:  conf.Liteparse.OCRServerURL,
			OCRLanguage:   conf.Liteparse.OCRLanguage,
			NumWorkers:    conf.Liteparse.NumWorkers,
			ParseDPI:      conf.Liteparse.ParseDPI,
			ScreenshotDPI: conf.Liteparse.ScreenshotDPI,

			Markdown:              conf.Liteparse.Markdown,
			MaxPages:              conf.Liteparse.MaxPages,
			PreserveVerySmallText: conf.Liteparse.PreserveVerySmallText,
			ContinueOnPageError:   conf.Liteparse.ContinueOnPageError,
			TriageMaxPages:        conf.Liteparse.TriageMaxBatchSize,
		},
	})
	svcs := service.Init(repos)

	// Each pool ticks on its own interval, because they are waiting for
	// different things. Triage looks once a minute: a document arrives on the
	// channel, and the tick is only the fallback that sweeps the database, so
	// polling faster buys nothing. The parse pools look every five seconds:
	// they are accumulating pages that triage is producing continuously, and
	// the tick is what flushes a batch that will never fill on its own.
	triageTick := time.Duration(conf.Hawkeye.Worker.TickSeconds) * time.Second
	parseTick := time.Duration(conf.Hawkeye.Worker.ParseTickSeconds) * time.Second

	var ucs usecase.Usecases

	triage := worker.New(worker.Options[parseuc.TriageJob]{
		Name:        "parser",
		QueueSize:   conf.Hawkeye.Worker.QueueSize,
		Concurrency: conf.Hawkeye.Worker.Concurrency,
		Tick:        triageTick,
		Describe:    func(job parseuc.TriageJob) []any { return []any{"doc_id", job.DocID} },
		// An idle runner reads the queue out of the database, so a document
		// asked for while the channel was full — or before a restart — is
		// picked up rather than stranded.
		Fallback: func(ctx context.Context) (parseuc.TriageJob, bool) {
			return ucs.Parse.NextQueued(ctx)
		},
	}, func(ctx context.Context, job parseuc.TriageJob) error {
		// Whether the document is already claimed is the sender's to say, not
		// this handler's to assume: the channel sends unclaimed ids, the
		// fallback sends ids it claimed as it read them. Deciding here instead
		// is what stranded every resumed document in PARSING — Run would try to
		// claim a document the fallback had already moved out of QUEUED, lose,
		// and return without parsing it.
		return ucs.Parse.Run(ctx, job.DocID, job.Claimed)
	})

	// Both parse pools run the same job; only their batch size and capacity
	// differ, and that is the whole point of having two. A batch is one
	// document's pages — the key is the document id — because a parser call
	// names one file.
	runBatch := func(ctx context.Context, pages []parseuc.PageJob) error {
		return ucs.Parse.RunBatch(ctx, pages)
	}
	keyByDoc := func(job parseuc.PageJob) string { return job.DocID }
	describeBatch := func(pages []parseuc.PageJob) []any {
		if len(pages) == 0 {
			return nil
		}
		return []any{"doc_id", pages[0].DocID, "ocr", pages[0].OCR}
	}

	plain := worker.NewBatcher(worker.BatchOptions[parseuc.PageJob]{
		Name:        "parse-noocr",
		QueueSize:   conf.Hawkeye.Worker.ParseNoOCRQueueSize,
		Size:        conf.Hawkeye.Worker.ParseNoOCRBatchSize,
		Concurrency: conf.Hawkeye.Worker.ParseNoOCRConcurrency,
		Tick:        parseTick,
		Key:         keyByDoc,
		Describe:    describeBatch,
	}, runBatch)

	ocr := worker.NewBatcher(worker.BatchOptions[parseuc.PageJob]{
		Name:        "parse-ocr",
		QueueSize:   conf.Hawkeye.Worker.ParseOCRQueueSize,
		Size:        conf.Hawkeye.Worker.ParseOCRBatchSize,
		Concurrency: conf.Hawkeye.Worker.ParseOCRConcurrency,
		Tick:        parseTick,
		Key:         keyByDoc,
		Describe:    describeBatch,
	}, runBatch)

	// The screenshot pool runs behind the parse pools: a page is queued here
	// only once its row is stored, and its batch is keyed by document like
	// theirs because /screenshots also names one file.
	shots := worker.NewBatcher(worker.BatchOptions[parseuc.ScreenshotJob]{
		Name:        "parse-screenshot",
		QueueSize:   conf.Hawkeye.Worker.ParseScreenshotQueueSize,
		Size:        conf.Hawkeye.Worker.ParseScreenshotBatchSize,
		Concurrency: conf.Hawkeye.Worker.ParseScreenshotConcurrency,
		Tick:        parseTick,
		Key:         func(job parseuc.ScreenshotJob) string { return job.DocID },
		Describe: func(jobs []parseuc.ScreenshotJob) []any {
			if len(jobs) == 0 {
				return nil
			}
			return []any{"doc_id", jobs[0].DocID}
		},
	}, func(ctx context.Context, jobs []parseuc.ScreenshotJob) error {
		return ucs.Parse.RunScreenshots(ctx, jobs)
	})

	ucs = usecase.Init(repos, svcs, docs, parseuc.Queues{
		Triage:     triage,
		ParseNoOCR: plain,
		ParseOCR:   ocr,
		Screenshot: shots,
	}, parseuc.Options{
		ParseDPI: conf.Liteparse.ParseDPI,
	})

	return Module{
		Repositories: repos,
		Services:     svcs,
		Usecases:     ucs,
		Pools:        Pools{Triage: triage, ParseNoOCR: plain, ParseOCR: ocr, Screenshot: shots},
	}
}
