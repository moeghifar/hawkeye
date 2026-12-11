package doc

import (
	"context"
	"io"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	docrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/doc"
)

// UploadInput carries an upload without binding the domain to multipart. Open
// may be called more than once — the content is read twice, first to hash it,
// then to store it — which avoids buffering the whole file in memory.
type UploadInput struct {
	Filename string
	Name     string
	Size     int64
	MimeType string
	// Tags are tag paths, which must already exist in the vocabulary. Empty
	// means the default tag.
	Tags []string
	// Category is the path of the category to file the document under, or
	// empty to leave it unfiled. There is no default: unfiled is a normal state.
	Category string

	Open func() (io.ReadCloser, error)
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
	SetTags(ctx context.Context, id string, paths []string) (entity.Doc, error)
	SetCategory(ctx context.Context, id, path string) (entity.Doc, error)

	// Parse lifecycle, driven by the parses module's worker.
	QueueForParsing(ctx context.Context, id string) (bool, error)
	ClaimQueued(ctx context.Context, id string) (bool, error)
	ClaimNextQueued(ctx context.Context) (string, bool, error)
	SetParseState(ctx context.Context, id string, state entity.ParseState) error
	BeginParse(ctx context.Context, id string, total, ocrPages, alreadyDone int) error
	SetParseTotals(ctx context.Context, id string, total, ocrPages int) error
	FinishParse(ctx context.Context, id string, state entity.ParseState, parseErr string) error
	AdvanceParsed(ctx context.Context, id string, delta int) error
	ResetStuckParsing(ctx context.Context) (int64, error)
}
