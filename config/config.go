package config

import (
	"strings"

	"github.com/moeghifar/libgo/pkg/envy"
)

type Config struct {
	// AppVersion is injected from the linker at runtime. It has no env tag,
	// so envy skips it.
	AppVersion string

	App struct {
		Name string `env:"APP_NAME" default:"hawkeye"`
		Env  string `env:"APP_ENV" default:"local"`
		Port int    `env:"APP_PORT" default:"8080"`
		// BodyLimitMB caps a request body, so a malformed or hostile client
		// cannot make the decoder allocate without bound. Fiber applies it to
		// the whole app, so serve.go raises it to hawkeye's upload cap when that
		// is larger — otherwise a document upload is rejected before any
		// handler sees it.
		BodyLimitMB int `env:"APP_BODY_LIMIT_MB" default:"4"`
	}

	// Database is the Postgres store (bun + pgdialect): the one the migrations
	// run against and the only one this service writes to. hawkeye's documents,
	// pages and taxonomies live here.
	Database struct {
		DSN         string `env:"SASN_DB_DSN" default:"postgres://postgres:postgres@localhost:5432/hawkeye?sslmode=disable"`
		MaxPoolSize int    `env:"SASN_DB_MAX_POOL" default:"10"`
	}

	// Auth is the bearer token every /api route must present. It has no
	// default: the HTTP presenter refuses to start without one. Several
	// tokens may be listed comma-separated (API_TOKEN=tokenA,tokenB), so one
	// can be rotated out while the others keep working.
	Auth struct {
		Token string `env:"API_TOKEN"`
	}

	// Storage is the S3-compatible object store: Garage locally, AWS/OSS/GCS
	// remote. hawkeye keeps document bytes and page renders here; the Postgres
	// row only carries the key.
	Storage Storage

	// Liteparse is the parser client every parse goes through.
	Liteparse Liteparse

	// Hawkeye is the document module's own settings. Its tables live in the
	// primary Postgres above and its migrations run with everything else's, so
	// nothing here describes a database — only upload rules, the parser, and
	// the worker.
	Hawkeye Hawkeye

	Log struct {
		Level  string `env:"LOG_LEVEL" default:"info"`
		Format string `env:"LOG_FORMAT" default:"json"`
	}

	FeatureFlag FeatureFlag
}

type Storage struct {
	// Type switches the object backend: local | s3.
	// s3 covers GarageFS, MinIO, AWS S3, Alibaba OSS and GCS.
	Type      string `env:"SASN_STORAGE_TYPE" default:"s3"`
	LocalPath string `env:"SASN_STORAGE_LOCAL_PATH" default:"./storage"`
	// DefaultDir is the top-level directory every object key starts with,
	// separating environments that share one bucket: dev, training, prod. It
	// defaults to dev so an unconfigured deployment cannot write into the
	// production tree by omission.
	DefaultDir string `env:"SASN_STORAGE_DEFAULT_DIR" default:"dev"`

	S3 struct {
		Bucket string `env:"SASN_S3_BUCKET" default:"hawkeye"`
		// Endpoint is empty for real AWS; every self-hosted gateway
		// (Garage, MinIO) needs it.
		Endpoint  string `env:"SASN_S3_ENDPOINT" default:"http://localhost:3900"`
		Region    string `env:"SASN_S3_REGION" default:"garage"`
		AccessKey string `env:"SASN_S3_ACCESS_KEY"`
		SecretKey string `env:"SASN_S3_SECRET_KEY"`
		// PathStyle addresses buckets as endpoint/bucket/key. Garage and
		// MinIO have no per-bucket DNS, so this defaults on; set it false
		// only for real AWS.
		PathStyle bool `env:"SASN_S3_PATH_STYLE" default:"true"`
	}
}

// Liteparse is the document parser this service calls out to. It lives
// beside the other third-party clients rather than under Hawkeye: infra
// owns it, and anything in the process may use it.
type Liteparse struct {
	URL string `env:"HAWKEYE_LITEPARSE_URL" default:"https://dev-ai-smartasn.inagov.go.id/liteparse"`
	// OCRServerURL is passed through to liteparse, which dials it itself —
	// so it must resolve from liteparse's network, not ours. Unset by
	// default: a hosted liteparse already knows its own OCR server, and
	// sending an address it cannot reach hangs the request until it 500s.
	OCRServerURL string `env:"HAWKEYE_LITEPARSE_OCR_SERVER_URL"`
	OCRLanguage  string `env:"HAWKEYE_LITEPARSE_OCR_LANGUAGE" default:"en"`
	// TimeoutSeconds covers a whole batch: OCR of five pages can take
	// minutes, so this is deliberately large.
	TimeoutSeconds int `env:"HAWKEYE_LITEPARSE_TIMEOUT_SECONDS" default:"3600"`
	// Retries covers a parser that is momentarily unavailable — 502, 503,
	// 504, 429 — not one that looked at the document and failed on it. A 500
	// is deterministic, so it is never retried. Worth having because one
	// refused request costs a whole document, which then has to be
	// resubmitted by hand.
	Retries int `env:"HAWKEYE_LITEPARSE_RETRIES" default:"3"`
	// RetryBackoffMS is the first wait between attempts, doubling each time
	// with jitter, capped at 30s. Long enough to let a scaling parser come
	// back, short enough that a runner is not parked for minutes.
	RetryBackoffMS int `env:"HAWKEYE_LITEPARSE_RETRY_BACKOFF_MS" default:"2000"`
	// NumWorkers caps liteparse's per-request OCR fan-out. The upstream
	// default (CPU cores - 1) saturates a single OCR sidecar and fails the
	// whole request.
	NumWorkers int `env:"HAWKEYE_LITEPARSE_NUM_WORKERS" default:"4"`
	// TriageMaxBatchSize is how many pages one /is-complex window asks for.
	//
	// The rule this implements is "a quarter of the document, capped at 250".
	// It is a flat 250 rather than a real quarter because the page count is
	// not known until triage has walked the document — that is what triage
	// discovers — and finding it first would mean either opening the PDF here
	// or an extra upload, both of which cost more than the rule saves. For
	// every document long enough for the difference to matter (over 1000
	// pages) the cap binds anyway and a quarter *is* 250.
	//
	// Measured: /is-complex costs ~90s for 1000 pages of an 11MB document and
	// is dominated by re-uploading it, so smaller windows cost more in total.
	// 250 is the compromise: the pages of window 1 reach the parse pools after
	// roughly a quarter of the walk instead of after all of it, which is what
	// lets parsing overlap triage at all.
	TriageMaxBatchSize int `env:"HAWKEYE_LITEPARSE_TRIAGE_MAX_BATCH_SIZE" default:"250"`
	// ParseDPI renders the raster OCR reads. Measured: at 100 and below,
	// OCR returns nothing at all for a scanned page — 120 is the lowest
	// value that produced text, so 150 keeps a margin. Lowering this to
	// save space silently empties raw_txt.
	ParseDPI int `env:"HAWKEYE_LITEPARSE_PARSE_DPI" default:"150"`
	// ScreenshotDPI renders the stored page image, which is never OCR'd,
	// so it can be lower: area scales with the square of DPI.
	ScreenshotDPI int `env:"HAWKEYE_LITEPARSE_SCREENSHOT_DPI" default:"100"`
	// Markdown asks liteparse for markdown-formatted page bodies, so
	// headings, tables and lists survive into raw_md instead of collapsing
	// into flat text. On by default: raw_txt is still stored either way,
	// and structure is the thing downstream extraction actually needs.
	Markdown bool `env:"HAWKEYE_LITEPARSE_MARKDOWN" default:"true"`
	// MaxPages caps how many pages of a document are parsed at all. 0 means
	// every page, which is the intent for a document store.
	MaxPages int `env:"HAWKEYE_LITEPARSE_MAX_PAGES" default:"0"`
	// PreserveVerySmallText keeps text liteparse would drop as noise. Off
	// by default because it usually is noise; turn it on for documents
	// whose real content lives in footnotes and table footers.
	PreserveVerySmallText bool `env:"HAWKEYE_LITEPARSE_PRESERVE_SMALL_TEXT" default:"false"`
	// ContinueOnPageError returns the pages that did parse instead of
	// failing the call. On by default: without it one damaged page costs
	// the whole document, and a partly-extracted document beats none.
	ContinueOnPageError bool `env:"HAWKEYE_LITEPARSE_CONTINUE_ON_PAGE_ERROR" default:"true"`
}

type Hawkeye struct {
	Upload struct {
		MaxSizeMB  int      `env:"HAWKEYE_UPLOAD_MAX_SIZE_MB" default:"64"`
		AllowedExt []string `env:"HAWKEYE_UPLOAD_ALLOWED_EXT" default:"pdf,xlsx,docx,txt,pptx,csv,png,jpg,jpeg"`
	}

	// Worker sizes the parse queue. Enqueue never blocks: a full queue is
	// reported to the caller rather than stalling an HTTP handler.
	// Worker sizes the three pools a parse moves through. They are separate
	// because their work is not interchangeable: triage is one call per window
	// and finishes in minutes, a plain-text batch returns in under a minute,
	// and an OCR batch can hold a runner for an hour. One shared pool lets the
	// slowest kind starve the other two.
	Worker struct {
		QueueSize int `env:"HAWKEYE_WORKER_QUEUE_SIZE" default:"100"`
		// Concurrency is how many documents are triaged at once. Two: a
		// document's triage is one /is-complex call after another with nothing
		// in between, so a second document keeps the parse pools fed while the
		// first is between windows — and a third only queues behind the same
		// parser. Claiming is atomic, so raising it can never have two runners
		// take the same document.
		Concurrency int `env:"HAWKEYE_WORKER_CONCURRENCY" default:"2"`

		// TickSeconds is how often a triage runner looks for work. A minute,
		// because the channel is the fast path and this tick is only the
		// database sweep behind it: a document handed over normally starts at
		// once, and the tick is the worst case for one that was not — a
		// restart, or a channel that was full.
		TickSeconds int `env:"HAWKEYE_WORKER_TICK_SECONDS" default:"60"`

		// ParseTickSeconds flushes a parse pool's part-filled batch. Five
		// seconds: the pools are fed a page at a time while triage walks, so a
		// batch normally fills on its own, and this only decides how long the
		// last few pages of a document wait before they go anyway.
		ParseTickSeconds int `env:"HAWKEYE_WORKER_PARSE_TICK_SECONDS" default:"5"`

		// The plain-text pool. Its batches are the cheap ones, so it carries
		// the most runners: this is where a document's page count is burned
		// down.
		//
		// BatchSize is large because a plain /parse call is dominated by the
		// upload — measured at ~55s before it looks at a single page, plus
		// ~0.29s per page — so pages are nearly free once a call is paid for
		// and the fewer calls the better. The ceiling is memory: a call holds
		// every page's text and rendered image at both ends.
		ParseNoOCRBatchSize   int `env:"HAWKEYE_WORKER_PARSE_NOOCR_BATCH_SIZE" default:"250"`
		ParseNoOCRConcurrency int `env:"HAWKEYE_WORKER_PARSE_NOOCR_CONCURRENCY" default:"2"`
		ParseNoOCRQueueSize   int `env:"HAWKEYE_WORKER_PARSE_NOOCR_QUEUE_SIZE" default:"4000"`

		// The OCR pool. Kept small on purpose: OCR is what saturates the
		// parser's sidecar, and queueing more of it does not make it finish
		// sooner. Its batch is a fifth of the plain one because an OCR page
		// costs minutes rather than milliseconds — the upload stops being what
		// the call is billed for — so a smaller batch loses less to a failure
		// and moves the progress bar more often.
		ParseOCRBatchSize   int `env:"HAWKEYE_WORKER_PARSE_OCR_BATCH_SIZE" default:"50"`
		ParseOCRConcurrency int `env:"HAWKEYE_WORKER_PARSE_OCR_CONCURRENCY" default:"1"`
		ParseOCRQueueSize   int `env:"HAWKEYE_WORKER_PARSE_OCR_QUEUE_SIZE" default:"4000"`

		// The screenshot pool. Rendering a page to PNG used to ride along in
		// the parse call, where it held a parse runner for as long as the
		// render took — on a plain batch that is most of the wall clock, for
		// an artefact nothing downstream waits on. It is its own pool so the
		// parse pools burn a document's page count down at their own pace.
		//
		// BatchSize is small: /screenshots returns a PNG per page, so the
		// response is megabytes per page and a large batch is only a larger
		// thing to hold in memory at both ends.
		ParseScreenshotBatchSize   int `env:"HAWKEYE_WORKER_PARSE_SCREENSHOT_BATCH_SIZE" default:"10"`
		ParseScreenshotConcurrency int `env:"HAWKEYE_WORKER_PARSE_SCREENSHOT_CONCURRENCY" default:"2"`
		ParseScreenshotQueueSize   int `env:"HAWKEYE_WORKER_PARSE_SCREENSHOT_QUEUE_SIZE" default:"4000"`
	}
}

// FeatureFlag switches behaviour per environment. Most flags are named for what
// they turn *off*, so the zero value is the full service and an environment only
// carries the settings that make it unusual. FF_RUN_MIGRATION is the exception:
// it reads as what it does, and its default is on.
type FeatureFlag struct {
	// DisableDocs withholds the API reference: neither the viewers under /docs
	// nor the /openapi.yaml they read are mounted, so the contract is not
	// published by a deployment that should not publish it. The routes are
	// absent rather than refused — a 404 says nothing about what is behind it.
	DisableDocs bool `env:"FF_DISABLE_DOCS" default:"false"`

	// RunMigration applies every pending migration during `serve` boot, before
	// any module is wired, so a deployment does not need a separate `db up`
	// step. Migrating is guarded by bun's own lock table, so replicas starting
	// together do not race — one applies, the rest wait and find nothing to do.
	//
	// Turn it off where migrations are someone else's job: a release pipeline
	// that runs `db up` itself, or an environment whose database user is not
	// allowed to change the schema.
	RunMigration bool `env:"FF_RUN_MIGRATION" default:"true"`
}

// APITokens splits API_TOKEN on commas and drops blanks and surrounding
// whitespace, so a rotation can list several accepted tokens at once. It
// returns nil when nothing usable is configured.
func (c Config) APITokens() []string {
	var tokens []string
	for _, t := range strings.Split(c.Auth.Token, ",") {
		if t = strings.TrimSpace(t); t != "" {
			tokens = append(tokens, t)
		}
	}
	return tokens
}

func Load() Config {
	var c Config
	if err := envy.Load(&c); err != nil {
		panic("config: " + err.Error())
	}
	return c
}
