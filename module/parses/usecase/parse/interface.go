package parse

import (
	"context"
	"io"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/parses/entity"
	parsesvc "github.com/moeghifar/hawkeye/module/parses/service/parse"
)

// StartResult reports what happened to one requested document. A batch of ids
// is partially acceptable: an unknown id must not reject its neighbours.
type StartResult struct {
	DocID    string
	Accepted bool
	Reason   string
}

// Reasons a document was not accepted.
const (
	ReasonAlreadyParsing = "already_parsing"
	ReasonNotFound       = "not_found"
)

// ParseUsecase is the published contract of the parses module.
type ParseUsecase interface {
	// Start claims each document and queues it. It returns as soon as the
	// documents are queued — parsing itself takes minutes.
	Start(ctx context.Context, docIDs []string) []StartResult
	// Run performs one document's parse. The worker calls this; it is exported
	// so a job can also be driven synchronously in tests.
	Run(ctx context.Context, docID string) error

	GetByID(ctx context.Context, id string) (entity.Parse, error)
	OpenImage(ctx context.Context, id string) (io.ReadCloser, error)
	ListOffset(ctx context.Context, docID string, page paginate.Offset) (parsesvc.ListResult, error)
	ListCursor(ctx context.Context, docID string, page paginate.Cursor) (parsesvc.CursorResult, error)
}
