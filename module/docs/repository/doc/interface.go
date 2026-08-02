package doc

import (
	"context"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/docs/entity"
)

// ListFilter narrows an offset-paginated listing. Cursor listings take no
// filters, so this only pairs with ListOffset.
type ListFilter struct {
	// Name matches docs whose display name contains this substring.
	Name string
	// Ext matches an exact extension.
	Ext string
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
}
