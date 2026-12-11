package presenter

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase"
)

// ParseStarter queues a freshly uploaded document, for `auto_parse=true`.
//
// It is a function rather than an imported usecase on purpose: docs has no
// business knowing that parsing exists, so the host supplies the behaviour and
// this context only knows that something may happen after an upload. Nil
// disables the feature, and an upload asking for it is told so in the response
// rather than left to assume a parse is running.
type ParseStarter func(ctx context.Context, docID string) (accepted bool, reason string)

// PageStats is what a document's parsed pages add up to. Counted rows, not
// accumulated counters: a document cannot report more parsed pages than it has.
type PageStats struct {
	Parsed     int
	Screenshot int
	OCR        int
}

// PageStatsReader counts a document's stored pages for the detail response.
//
// A function for the same reason as ParseStarter: the pages belong to the
// parses context, docs has no business importing it, and the host supplies the
// one thing this context needs. Nil leaves the page counts out of the response
// rather than reporting them as zero, which would read as "nothing parsed".
type PageStatsReader func(ctx context.Context, docID string) (PageStats, error)

// Options are the optional collaborators a host can hand the docs routes.
type Options struct {
	StartParse ParseStarter
	PageStats  PageStatsReader
}

// Register mounts the docs routes onto the shared app. The server itself is
// owned by lib/httpsrv, so several modules can serve from one process.
func Register(router fiber.Router, ucs usecase.Usecases, opts Options) {
	registerAPI(router, ucs.Document, opts.StartParse, opts.PageStats)
	registerTaxonomyAPI(router, ucs.Taxonomy)
}
