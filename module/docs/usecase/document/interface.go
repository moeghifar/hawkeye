package document

import (
	"context"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/docs/entity"
	docrepo "github.com/moeghifar/hawkeye/module/docs/repository/doc"
	docsvc "github.com/moeghifar/hawkeye/module/docs/service/doc"
)

// DocumentUsecase is the published contract of the docs module. Other modules
// and every presenter depend on this, never on the layers beneath it.
type DocumentUsecase interface {
	Upload(ctx context.Context, in docsvc.UploadInput) (entity.Doc, error)
	GetByID(ctx context.Context, id string) (entity.Doc, error)
	ListOffset(ctx context.Context, filter docrepo.ListFilter, page paginate.Offset) (docsvc.ListResult, error)
	ListCursor(ctx context.Context, page paginate.Cursor) (docsvc.CursorResult, error)
	Delete(ctx context.Context, id string) error

	// Parse lifecycle. The parses module drives these; the docs module owns
	// the state and the progress counters shown in the UI.
	ClaimForParsing(ctx context.Context, id string) (bool, error)
	SetParseState(ctx context.Context, id string, state entity.ParseState) error
	SetTotalPage(ctx context.Context, id string, total int) error
	AdvanceParsed(ctx context.Context, id string, delta int) error
	ResetStuckParsing(ctx context.Context) (int64, error)
}
