package parse

import (
	"context"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
)

type ParseRepository interface {
	// Save writes one page, replacing the existing row for that
	// (document, page) if there is one, so a re-parse updates in place.
	Save(ctx context.Context, in entity.Parse) error
	// SaveImage writes only the image columns of an already-stored page. The
	// screenshot pool runs behind the parse pools, so it must not carry a
	// stale copy of the columns they own.
	SaveImage(ctx context.Context, in entity.PageImage) error
	GetByID(ctx context.Context, id string) (entity.Parse, error)
	// GetByDocPage addresses a page by its number within the document.
	GetByDocPage(ctx context.Context, docID string, page int) (entity.Parse, error)
	// ParsedPages backs both resume and the completeness check, so it must
	// stay page-numbers-only — never a query that pulls raw_txt.
	ParsedPages(ctx context.Context, docID string) ([]int, error)
	// Stats counts the stored rows: parsed, rendered, and OCR'd. It is what
	// the progress numbers are derived from, so they can never exceed the
	// document's page count.
	Stats(ctx context.Context, docID string) (entity.PageStats, error)
	ListOffset(ctx context.Context, docID string, page paginate.Offset) ([]entity.Parse, int, error)
	ListCursor(ctx context.Context, docID string, page paginate.Cursor) ([]entity.Parse, error)
}
