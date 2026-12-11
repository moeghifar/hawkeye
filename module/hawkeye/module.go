package hawkeye

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/gofiber/fiber/v3"

	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs"
	docspresenter "github.com/moeghifar/hawkeye/module/hawkeye/docs/presenter"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses"
	parsespresenter "github.com/moeghifar/hawkeye/module/hawkeye/parses/presenter"
	"github.com/moeghifar/hawkeye/module/hawkeye/stats"
)

// Hawkeye is the wired module: two bounded contexts over the host's handles.
type Hawkeye struct {
	deps   *infra.Dependencies
	docs   docs.Module
	parses parses.Module
}

// Init wires both bounded contexts over the infrastructure the host already
// opened. The module owns no connection of its own: the Postgres pool and the
// object store come from infra, and its tables are created by `db up` along
// with everybody else's.
func Init(deps *infra.Dependencies, conf config.Config) *Hawkeye {
	docsModule := docs.Init(deps, conf)
	parsesModule := parses.Init(deps, conf, docsModule.Usecases.Document)

	return &Hawkeye{deps: deps, docs: docsModule, parses: parsesModule}
}

// Start releases work stranded by a previous process and starts the parse
// pools. A parse can outlive a deploy, so anything left mid-parse is released
// before new work is accepted.
func (h *Hawkeye) Start(ctx context.Context) error {
	n, err := h.docs.Usecases.Document.ResetStuckParsing(ctx)
	if err != nil {
		return fmt.Errorf("release stuck parses: %w", err)
	}
	if n > 0 {
		slog.InfoContext(ctx, "released documents stuck in PARSING", "count", n)
	}

	h.parses.Pools.Start(ctx)
	return nil
}

// Register mounts hawkeye's routes onto the shared app. Its API reference is not
// mounted here: the host merges the spec into the single /openapi.yaml.
//
// The parse starter is wired here rather than inside docs: an upload asking for
// auto_parse crosses both bounded contexts, and this is the one place that
// already knows about both.
func (h *Hawkeye) Register(router fiber.Router) {
	docspresenter.Register(router, h.docs.Usecases, docspresenter.Options{
		StartParse: func(ctx context.Context, docID string) (bool, string) {
			results := h.parses.Usecases.Parse.Start(ctx, []string{docID})
			if len(results) == 0 {
				return false, "not_started"
			}
			return results[0].Accepted, results[0].Reason
		},
		// Same reason as the starter: a document's progress is counted from
		// rows that belong to the parses context, and this is the one place
		// that knows about both.
		PageStats: func(ctx context.Context, docID string) (docspresenter.PageStats, error) {
			stats, err := h.parses.Usecases.Parse.PageStats(ctx, docID)
			if err != nil {
				return docspresenter.PageStats{}, err
			}
			return docspresenter.PageStats{
				Parsed:     stats.Parsed,
				Screenshot: stats.Screenshot,
				OCR:        stats.OCR,
			}, nil
		},
	})
	parsespresenter.Register(router, h.parses.Usecases, h.docs.Usecases.Document)
	stats.Register(router, stats.Init(h.deps))
}
