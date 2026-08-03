package parse

import (
	"context"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/parses/entity"
)

type ParseRepository interface {
	// Save writes one page, replacing the existing row for that
	// (document, page) if there is one, so a re-parse updates in place.
	Save(ctx context.Context, in entity.Parse) error
	GetByID(ctx context.Context, id string) (entity.Parse, error)
	ListOffset(ctx context.Context, docID string, page paginate.Offset) ([]entity.Parse, int, error)
	ListCursor(ctx context.Context, docID string, page paginate.Cursor) ([]entity.Parse, error)
}
