package doc

import (
	"context"
	"fmt"
	"time"

	"github.com/moeghifar/hawkeye/module/docs/entity"
)

// ClaimForParsing moves a document into PARSING and reports whether this caller
// won the claim. The state check lives in the WHERE clause so two concurrent
// requests cannot both start a job — that is the spec's idempotency rule.
func (r *Repository) ClaimForParsing(ctx context.Context, id string) (bool, error) {
	query := r.db.Rebind(`
		UPDATE docs SET parse_state = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL AND parse_state <> ?`)

	res, err := r.db.ExecContext(ctx, query,
		entity.ParseStateParsing, time.Now().UTC(), id, entity.ParseStateParsing)
	if err != nil {
		return false, fmt.Errorf("claim doc for parsing: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("claim doc for parsing rows: %w", err)
	}
	return affected > 0, nil
}

func (r *Repository) SetParseState(ctx context.Context, id string, state entity.ParseState) error {
	query := r.db.Rebind(`UPDATE docs SET parse_state = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`)
	if _, err := r.db.ExecContext(ctx, query, state, time.Now().UTC(), id); err != nil {
		return fmt.Errorf("set parse state: %w", err)
	}
	return nil
}

// SetTotalPage records the page count before any page is parsed, so the
// percentage has a denominator from the first status poll.
func (r *Repository) SetTotalPage(ctx context.Context, id string, total int) error {
	query := r.db.Rebind(`
		UPDATE docs
		SET total_page = ?, page_parsed = 0, page_parsed_percentage = 0, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`)

	if _, err := r.db.ExecContext(ctx, query, total, time.Now().UTC(), id); err != nil {
		return fmt.Errorf("set total page: %w", err)
	}
	return nil
}

// AdvanceParsed increments the parsed-page counter and derives the percentage
// from it in the same statement. The increment is relative so two batches
// finishing at once cannot lose each other's progress.
func (r *Repository) AdvanceParsed(ctx context.Context, id string, delta int) error {
	query := r.db.Rebind(`
		UPDATE docs
		SET page_parsed = page_parsed + ?,
		    page_parsed_percentage = CASE
		        WHEN total_page > 0 THEN ((page_parsed + ?) * 100.0) / total_page
		        ELSE 0
		    END,
		    updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`)

	if _, err := r.db.ExecContext(ctx, query, delta, delta, time.Now().UTC(), id); err != nil {
		return fmt.Errorf("advance parsed pages: %w", err)
	}
	return nil
}

// ResetStuckParsing returns documents left mid-parse by a dead process to IDLE.
// A parse can outlive a deploy, so without this one restart makes a document
// permanently unparseable.
func (r *Repository) ResetStuckParsing(ctx context.Context) (int64, error) {
	query := r.db.Rebind(`UPDATE docs SET parse_state = ?, updated_at = ? WHERE parse_state = ?`)

	res, err := r.db.ExecContext(ctx, query,
		entity.ParseStateIdle, time.Now().UTC(), entity.ParseStateParsing)
	if err != nil {
		return 0, fmt.Errorf("reset stuck parsing: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("reset stuck parsing rows: %w", err)
	}
	return affected, nil
}
