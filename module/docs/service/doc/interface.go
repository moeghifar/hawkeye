package doc

import (
	"context"
	"io"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/docs/entity"
	docrepo "github.com/moeghifar/hawkeye/module/docs/repository/doc"
)

// UploadInput carries an upload without binding the domain to multipart. Open
// may be called more than once — the content is read twice, first to hash it,
// then to store it — which avoids buffering the whole file in memory.
type UploadInput struct {
	Filename string
	Name     string
	Size     int64
	Open     func() (io.ReadCloser, error)
}

// ListResult is one offset page plus the total matching the filter.
type ListResult struct {
	Docs  []entity.Doc
	Total int
}

// CursorResult is one keyset page plus the token to fetch the next.
type CursorResult struct {
	Docs       []entity.Doc
	NextCursor string
}

type DocService interface {
	Upload(ctx context.Context, in UploadInput) (entity.Doc, error)
	GetByID(ctx context.Context, id string) (entity.Doc, error)
	ListOffset(ctx context.Context, filter docrepo.ListFilter, page paginate.Offset) (ListResult, error)
	ListCursor(ctx context.Context, page paginate.Cursor) (CursorResult, error)
	Delete(ctx context.Context, id string) error

	// Parse lifecycle, driven by the parses module's worker.
	ClaimForParsing(ctx context.Context, id string) (bool, error)
	SetParseState(ctx context.Context, id string, state entity.ParseState) error
	SetTotalPage(ctx context.Context, id string, total int) error
	AdvanceParsed(ctx context.Context, id string, delta int) error
	ResetStuckParsing(ctx context.Context) (int64, error)
}
