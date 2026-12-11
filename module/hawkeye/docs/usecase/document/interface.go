package document

import (
	"context"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	docrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/doc"
	docsvc "github.com/moeghifar/hawkeye/module/hawkeye/docs/service/doc"
)

// DocumentUsecase is the published contract of the docs module. Other modules
// and every presenter depend on this, never on the layers beneath it.
type DocumentUsecase interface {
	Upload(ctx context.Context, in docsvc.UploadInput) (entity.Doc, error)
	GetByID(ctx context.Context, id string) (entity.Doc, error)
	ListOffset(ctx context.Context, filter docrepo.ListFilter, page paginate.Offset) (docsvc.ListResult, error)
	ListCursor(ctx context.Context, page paginate.Cursor) (docsvc.CursorResult, error)
	Delete(ctx context.Context, id string) error
	SetTags(ctx context.Context, id string, paths []string) (entity.Doc, error)
	SetCategory(ctx context.Context, id, path string) (entity.Doc, error)

	// Parse lifecycle. The parses module drives these; the docs module owns
	// the state and the progress counters shown in the UI.
	// QueueForParsing marks a document as asked-for. A worker claims it
	// afterwards, from the channel it was also handed to or, if that was lost,
	// from the database.
	QueueForParsing(ctx context.Context, id string) (bool, error)
	ClaimQueued(ctx context.Context, id string) (bool, error)
	// ClaimNextQueued hands an idle worker the document that has waited
	// longest, so nothing asked for is ever stranded by a lost channel.
	ClaimNextQueued(ctx context.Context) (string, bool, error)
	SetParseState(ctx context.Context, id string, state entity.ParseState) error
	BeginParse(ctx context.Context, id string, total, ocrPages, alreadyDone int) error
	// SetParseTotals records the page count once triage knows it, which is
	// after batches have already started landing.
	SetParseTotals(ctx context.Context, id string, total, ocrPages int) error
	FinishParse(ctx context.Context, id string, state entity.ParseState, parseErr string) error
	AdvanceParsed(ctx context.Context, id string, delta int) error
	ResetStuckParsing(ctx context.Context) (int64, error)
}
