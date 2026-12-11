package parse

import (
	"context"
	"io"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
	parsesvc "github.com/moeghifar/hawkeye/module/hawkeye/parses/service/parse"
)

// StartResult reports what happened to one requested document. A batch of ids
// is partially acceptable: an unknown id must not reject its neighbours.
type StartResult struct {
	DocID    string
	Accepted bool
	Reason   string
}

// Reasons a document was not accepted.
const (
	ReasonAlreadyParsing = "already_parsing"
	ReasonNotFound       = "not_found"
)

// ParseUsecase is the published contract of the parses module.
type ParseUsecase interface {
	// Start claims each document and queues it. It returns as soon as the
	// documents are queued — parsing itself takes minutes.
	Start(ctx context.Context, docIDs []string) []StartResult
	// NextQueued claims the document that has waited longest, for a triage
	// runner whose channel is empty. It returns ok=false when nothing is
	// waiting. The job it returns carries Claimed=true, because the read and
	// the claim were the same statement — the caller hands that straight to
	// Run rather than deciding for itself.
	NextQueued(ctx context.Context) (TriageJob, bool)
	// Run triages one document and hands its pages to the parse pools as each
	// verdict arrives. It returns when the walk is done, with the pages still
	// being parsed. The triage pool calls this.
	//
	// claimed says whether the caller already owns the document. A runner that
	// took the id off its channel has not, and Run claims it — that is what
	// stops a document reached down both paths from being parsed twice.
	Run(ctx context.Context, docID string, claimed bool) error
	// RunBatch parses one pool's accumulated pages as a single parser call and
	// finishes the document if it was the last one outstanding. The two parse
	// pools call this; both are exported so a job can be driven synchronously
	// in tests.
	RunBatch(ctx context.Context, pages []PageJob) error
	// RunScreenshots renders one pool's accumulated pages and attaches each
	// PNG to the page row already stored for it. The screenshot pool calls
	// this; a document does not wait on it to reach FINISHED.
	RunScreenshots(ctx context.Context, jobs []ScreenshotJob) error

	// PageStats counts a document's stored pages: parsed, rendered, OCR'd.
	// The status endpoint reports progress from these rather than from the
	// document's counter, which counts writes and can overshoot.
	PageStats(ctx context.Context, docID string) (entity.PageStats, error)

	GetByID(ctx context.Context, id string) (entity.Parse, error)
	// GetByDocPage addresses a page by its number within the document.
	GetByDocPage(ctx context.Context, docID string, page int) (entity.Parse, error)
	OpenImage(ctx context.Context, id string) (io.ReadCloser, error)
	ListOffset(ctx context.Context, docID string, page paginate.Offset) (parsesvc.ListResult, error)
	ListCursor(ctx context.Context, docID string, page paginate.Cursor) (parsesvc.CursorResult, error)
}
