package parse

import (
	"context"
	"io"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/parses/entity"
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

// SavePageInput is one finished page on its way to storage and the database.
type SavePageInput struct {
	DocsID string
	Page   int
	Text   string
	PNG    []byte
}

type ParseService interface {
	SavePage(ctx context.Context, in SavePageInput) error
	GetByID(ctx context.Context, id string) (entity.Parse, error)
	OpenImage(ctx context.Context, id string) (io.ReadCloser, error)
	ListOffset(ctx context.Context, docID string, page paginate.Offset) (ListResult, error)
	ListCursor(ctx context.Context, docID string, page paginate.Cursor) (CursorResult, error)
}
