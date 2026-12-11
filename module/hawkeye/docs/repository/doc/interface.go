package doc

import (
	"context"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

// ListFilter narrows an offset-paginated listing. Cursor listings take no
// filters, so this only pairs with ListOffset.
type ListFilter struct {
	// Name matches docs whose display name contains this substring.
	Name string
	// Ext matches an exact extension.
	Ext string
	// Tag matches docs carrying the tag with this exact path.
	Tag string
	// Category matches docs filed under this path or anywhere beneath it —
	// browsing a folder shows what is in its subfolders too.
	Category string
	// ParseState matches an exact lifecycle state.
	ParseState string
}

type DocRepository interface {
	Create(ctx context.Context, in entity.Doc) error
	GetByID(ctx context.Context, id string) (entity.Doc, error)
	GetByHash(ctx context.Context, hash string) (entity.Doc, error)
	ListOffset(ctx context.Context, filter ListFilter, page paginate.Offset) ([]entity.Doc, int, error)
	ListCursor(ctx context.Context, page paginate.Cursor) ([]entity.Doc, error)
	SoftDelete(ctx context.Context, id string) error

	// Parse lifecycle, driven by the parses module's worker.
	QueueForParsing(ctx context.Context, id string) (bool, error)
	ClaimQueued(ctx context.Context, id string) (bool, error)
	ClaimNextQueued(ctx context.Context) (string, bool, error)
	SetParseTotals(ctx context.Context, id string, total, ocrPages int) error
	SetParseState(ctx context.Context, id string, state entity.ParseState) error
	BeginParse(ctx context.Context, id string, total, ocrPages, alreadyDone int) error
	FinishParse(ctx context.Context, id string, state entity.ParseState, parseErr string) error
	AdvanceParsed(ctx context.Context, id string, delta int) error
	ResetStuckParsing(ctx context.Context) (int64, error)
}
