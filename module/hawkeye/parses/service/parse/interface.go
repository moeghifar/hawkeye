package parse

import (
	"context"
	"io"
	"time"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
)

// ListResult is one offset page plus the document's total page count.
type ListResult struct {
	Parses []entity.Parse
	Total  int
}

// CursorResult is one keyset page plus the token for the next.
type CursorResult struct {
	Parses     []entity.Parse
	NextCursor string
}

// SavePageInput is one finished page on its way to storage and the database,
// carrying the provenance of how it was produced: the triage verdict that
// routed it, the DPI that rendered it, and how long its batch took.
type SavePageInput struct {
	DocumentID string
	Page       int
	Text       string
	// Markdown is the same page with its structure intact. Text stays the
	// cheap thing to search and count.
	Markdown string

	NeedsOCR   bool
	OCRReasons []string
	ParseDPI   int
	DurationMS int64
	// StartedAt and FinishedAt are the batch's wall clock. Every page in a
	// batch shares them: the parser is called once per batch, so there is no
	// per-page instant to record and pretending otherwise would invent
	// precision the measurement does not have.
	StartedAt  time.Time
	FinishedAt time.Time

	// The rest of the /is-complex verdict, carried through so a stored page
	// explains itself: whether it was a scan, whether the text came back
	// garbled, how much of the page anything covered.
	TextLength           int
	TextCoverage         float64
	HasSubstantialImages bool
	ImageBlockCount      int
	ImageCoverage        float64
	LargestImageCoverage float64
	FullPageImage        bool
	IsGarbled            bool
	PageArea             float64
}

// SavePageImageInput is one rendered page on its way to object storage, from
// the screenshot pool. It names the page rather than carrying the rest of it:
// the row is already there, and only the image columns are this writer's.
type SavePageImageInput struct {
	DocumentID string
	// DocDir is the document's own object-storage directory, taken from its
	// object key. Page images live beside the original, so this module never
	// needs to know how that directory was chosen.
	DocDir string
	Page   int
	PNG    []byte

	// Geometry of PNG, in pixels.
	ImgWidth  int
	ImgHeight int
	ImgMime   string
}

type ParseService interface {
	SavePage(ctx context.Context, in SavePageInput) error
	// SavePageImage attaches a render to a page SavePage already stored. A
	// page with no image is not an error: text is the payload.
	SavePageImage(ctx context.Context, in SavePageImageInput) error
	// ParsedPages is the page numbers already stored — the resume filter and
	// the completeness check both read it.
	ParsedPages(ctx context.Context, docID string) ([]int, error)
	// PageStats is the progress numbers, counted from the stored rows so they
	// cannot exceed the document's page count.
	PageStats(ctx context.Context, docID string) (entity.PageStats, error)
	GetByID(ctx context.Context, id string) (entity.Parse, error)
	// GetByDocPage addresses a page by its number within the document.
	GetByDocPage(ctx context.Context, docID string, page int) (entity.Parse, error)
	OpenImage(ctx context.Context, id string) (io.ReadCloser, error)
	ListOffset(ctx context.Context, docID string, page paginate.Offset) (ListResult, error)
	ListCursor(ctx context.Context, docID string, page paginate.Cursor) (CursorResult, error)
}
