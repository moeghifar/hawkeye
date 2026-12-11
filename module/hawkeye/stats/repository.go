// Package stats answers "what is this instance doing" in one request: how many
// documents there are and what state they are in, how many pages have been
// parsed and how fast, and how large the classification vocabulary is.
//
// It reads the tables directly rather than going through the docs and parses
// modules. Those own writes and the rules around them; a dashboard needs
// aggregates across both, and routing four GROUP BY queries through two
// bounded contexts would buy nothing.
package stats

import (
	"context"
	"fmt"

	"github.com/moeghifar/hawkeye/infra"
	"github.com/uptrace/bun"
)

// Stats is one snapshot. Every number is a live count — nothing is cached, so
// two calls a second apart may legitimately disagree.
type Stats struct {
	Documents  Documents
	Pages      Pages
	Taxonomies Taxonomies
}

// Documents is the corpus and what each document is currently doing.
type Documents struct {
	Total int
	// ByState counts live documents per parse_state. States with no documents
	// are still present, at zero: a dashboard column that vanishes when it
	// empties reads as a bug.
	ByState map[string]int
	// Failed is documents that stopped with a reason. They are IDLE, so they
	// are indistinguishable from never-parsed ones without this.
	Failed int
	// TotalPage is the sum of the documents' page counts — what a complete
	// parse of everything would produce.
	TotalPage int
}

// Pages is what has actually been parsed, and how fast.
type Pages struct {
	Total    int
	OCRPages int
	// AvgDurationMS is the mean per-page parse time. OCR pages run orders of
	// magnitude slower than text ones, so read it next to OCRPages.
	AvgDurationMS float64
	// PagesPerMinute is derived from AvgDurationMS: throughput while the
	// worker is busy, not an average over wall-clock time that includes the
	// hours it sat idle.
	PagesPerMinute float64
	// TotalChars is one cheap proxy for how much text came out of it all.
	TotalChars int64
}

// Taxonomies is the size of the vocabulary, per kind.
type Taxonomies struct {
	Tags       int
	Categories int
}

type Repository struct {
	db *bun.DB
}

func Init(deps *infra.Dependencies) *Repository {
	return &Repository{db: deps.Postgres.Main()}
}

// Snapshot runs the four aggregates. They are separate queries rather than one
// joined statement: joining docs to parses would multiply the document rows by
// their pages and make every count in the first group wrong.
func (r *Repository) Snapshot(ctx context.Context) (Stats, error) {
	docs, err := r.documents(ctx)
	if err != nil {
		return Stats{}, err
	}

	pages, err := r.pages(ctx)
	if err != nil {
		return Stats{}, err
	}

	taxonomies, err := r.taxonomies(ctx)
	if err != nil {
		return Stats{}, err
	}

	return Stats{Documents: docs, Pages: pages, Taxonomies: taxonomies}, nil
}

// knownStates seeds ByState so a state with no documents reports zero rather
// than being absent from the response.
var knownStates = []string{"IDLE", "PARSING", "FINISHED"}

func (r *Repository) documents(ctx context.Context) (Documents, error) {
	out := Documents{ByState: make(map[string]int, len(knownStates))}
	for _, state := range knownStates {
		out.ByState[state] = 0
	}

	var rows []struct {
		ParseState string `bun:"parse_state"`
		Count      int    `bun:"count"`
		TotalPage  int    `bun:"total_page"`
		Failed     int    `bun:"failed"`
	}

	// One pass over docs, grouped: the totals are sums of the groups, so the
	// table is not scanned again to produce them.
	query := `
		SELECT parse_state,
		       COUNT(*)          AS count,
		       SUM(total_page)   AS total_page,
		       SUM(CASE WHEN parse_error <> '' THEN 1 ELSE 0 END) AS failed
		FROM hawkeye_documents
		WHERE deleted_at IS NULL
		GROUP BY parse_state`

	if err := r.db.NewRaw(query).Scan(ctx, &rows); err != nil {
		return Documents{}, fmt.Errorf("stats documents: %w", err)
	}

	for _, row := range rows {
		out.ByState[row.ParseState] = row.Count
		out.Total += row.Count
		out.TotalPage += row.TotalPage
		out.Failed += row.Failed
	}
	return out, nil
}

func (r *Repository) pages(ctx context.Context) (Pages, error) {
	var row struct {
		Total     int     `bun:"total"`
		OCRPages  int     `bun:"ocr_pages"`
		AvgMS     float64 `bun:"avg_ms"`
		TotalChar int64   `bun:"total_char"`
	}

	// COALESCE throughout: the aggregates return NULL on an empty table, and a
	// fresh install asking for stats is a normal thing to do.
	//
	// The join to hawkeye_documents is what makes this a count of pages that
	// actually exist:
	// deleting a document soft-deletes the row and drops its stored bytes, but
	// leaves its parse rows behind, so counting `hawkeye_pages` alone reports
	// pages of documents that are gone.
	query := `
		SELECT COUNT(*)                                              AS total,
		       COALESCE(SUM(CASE WHEN p.needs_ocr THEN 1 ELSE 0 END), 0) AS ocr_pages,
		       COALESCE(AVG(p.duration_ms), 0)                       AS avg_ms,
		       COALESCE(SUM(p.char_count), 0)                        AS total_char
		FROM hawkeye_pages p
		JOIN hawkeye_documents d ON d.id = p.document_id AND d.deleted_at IS NULL
		WHERE p.deleted_at IS NULL`

	if err := r.db.NewRaw(query).Scan(ctx, &row); err != nil {
		return Pages{}, fmt.Errorf("stats pages: %w", err)
	}

	out := Pages{
		Total:         row.Total,
		OCRPages:      row.OCRPages,
		AvgDurationMS: row.AvgMS,
		TotalChars:    row.TotalChar,
	}
	if row.AvgMS > 0 {
		out.PagesPerMinute = 60000 / row.AvgMS
	}
	return out, nil
}

func (r *Repository) taxonomies(ctx context.Context) (Taxonomies, error) {
	var rows []struct {
		Type  string `bun:"type"`
		Count int    `bun:"count"`
	}

	query := `SELECT type, COUNT(*) AS count FROM hawkeye_taxonomies
		WHERE deleted_at IS NULL GROUP BY type`

	if err := r.db.NewRaw(query).Scan(ctx, &rows); err != nil {
		return Taxonomies{}, fmt.Errorf("stats taxonomies: %w", err)
	}

	var out Taxonomies
	for _, row := range rows {
		switch row.Type {
		case "tag":
			out.Tags = row.Count
		case "category":
			out.Categories = row.Count
		}
	}
	return out, nil
}
