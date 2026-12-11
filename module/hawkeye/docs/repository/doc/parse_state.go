package doc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

// QueueForParsing moves a document into QUEUED and reports whether this caller
// won it. The state check lives in the WHERE clause so two concurrent requests
// cannot both queue the same document — that is the spec's idempotency rule.
//
// It stops at QUEUED rather than going straight to PARSING because the work is
// not started here: a worker still has to pick it up, and a row saying PARSING
// while nothing is parsing it is indistinguishable from a stranded one.
func (r *Repository) QueueForParsing(ctx context.Context, id string) (bool, error) {
	query := `
		UPDATE hawkeye_documents SET parse_state = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL AND parse_state NOT IN (?, ?)`

	res, err := r.db.NewRaw(query, entity.ParseStateQueued, time.Now().UTC(), id,
		entity.ParseStateQueued, entity.ParseStateParsing).Exec(ctx)
	if err != nil {
		return false, fmt.Errorf("queue doc for parsing: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("queue doc for parsing rows: %w", err)
	}
	return affected > 0, nil
}

// ClaimQueued moves one named QUEUED document into PARSING and reports whether
// this caller won it. The triage runner calls it for the id it took off its
// channel: the same document may also have been handed to another runner by the
// database fallback, and only one of them may parse it.
//
// The attempt counter moves here rather than at the end: a process that dies
// mid-parse must still have consumed an attempt, or a crash-looping document
// never reaches its limit.
func (r *Repository) ClaimQueued(ctx context.Context, id string) (bool, error) {
	query := `
		UPDATE hawkeye_documents SET parse_state = ?, parse_attempt = parse_attempt + 1, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL AND parse_state = ?`

	res, err := r.db.NewRaw(query, entity.ParseStateParsing, time.Now().UTC(), id,
		entity.ParseStateQueued).Exec(ctx)
	if err != nil {
		return false, fmt.Errorf("claim queued doc: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("claim queued doc rows: %w", err)
	}
	return affected > 0, nil
}

// ClaimNextQueued claims the document that has been waiting longest and returns
// its id, or ok=false when nothing is waiting. It is what an idle triage runner
// calls: the channel is the fast path, this is the one that cannot lose work.
//
// SKIP LOCKED is what lets two runners — or two replicas — poll at the same
// instant and each take a different document instead of blocking on the same
// row.
func (r *Repository) ClaimNextQueued(ctx context.Context) (string, bool, error) {
	query := `
		UPDATE hawkeye_documents SET parse_state = ?, parse_attempt = parse_attempt + 1, updated_at = ?
		WHERE id = (
			SELECT id FROM hawkeye_documents
			WHERE parse_state = ? AND deleted_at IS NULL
			ORDER BY updated_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id`

	var id string
	err := r.db.NewRaw(query, entity.ParseStateParsing, time.Now().UTC(), entity.ParseStateQueued).
		Scan(ctx, &id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("claim next queued doc: %w", err)
	}
	return id, true, nil
}

func (r *Repository) SetParseState(ctx context.Context, id string, state entity.ParseState) error {
	query := `UPDATE hawkeye_documents SET parse_state = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`
	if _, err := r.db.NewRaw(query, state, time.Now().UTC(), id).Exec(ctx); err != nil {
		return fmt.Errorf("set parse state: %w", err)
	}
	return nil
}

// BeginParse records everything known once triage has run and before any page
// is parsed: the page count (so the percentage has a denominator from the first
// poll), how many of those pages need OCR, and the start of the wall clock.
//
// page_parsed is seeded rather than zeroed, so a resumed run reports the pages
// already stored instead of dropping back to 0%.
func (r *Repository) BeginParse(ctx context.Context, id string, total, ocrPages, alreadyDone int) error {
	pct := float64(0)
	if total > 0 {
		pct = float64(alreadyDone) * 100.0 / float64(total)
	}

	query := `
		UPDATE hawkeye_documents
		SET total_page = ?, ocr_page_count = ?, page_parsed = ?, page_parsed_percentage = ?,
		    parse_started_at = ?, parse_finished_at = NULL, parse_error = '', updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`

	now := time.Now().UTC()
	if _, err := r.db.NewRaw(query, total, ocrPages, alreadyDone, pct, now, now, id).Exec(ctx); err != nil {
		return fmt.Errorf("begin parse: %w", err)
	}
	return nil
}

// FinishParse closes a run, successfully or not. One method for both outcomes
// so the timestamp and the terminal state can never be written apart.
//
// A successful run clears the attempt counter: a document that succeeds has no
// history worth keeping, and a stale count would fail its next genuine parse
// early.
func (r *Repository) FinishParse(ctx context.Context, id string, state entity.ParseState, parseErr string) error {
	query := `
		UPDATE hawkeye_documents
		SET parse_state = ?, parse_error = ?, parse_finished_at = ?, updated_at = ?`
	if state == entity.ParseStateFinished {
		query += `, parse_attempt = 0`
	}
	query += ` WHERE id = ? AND deleted_at IS NULL`

	now := time.Now().UTC()
	if _, err := r.db.NewRaw(query, state, parseErr, now, now, id).Exec(ctx); err != nil {
		return fmt.Errorf("finish parse: %w", err)
	}
	return nil
}

// AdvanceParsed increments the parsed-page counter and derives the percentage
// from it in the same statement. The increment is relative so two batches
// finishing at once cannot lose each other's progress.
//
// It also moves updated_at, which is what makes that column the liveness signal
// for a stuck parse — no separate checkpoint column to keep in sync.
// SetParseTotals records the document's page count once triage has walked the
// whole document.
//
// Separate from BeginParse because the two now happen minutes apart: batches
// are dispatched window by window and are already storing pages by the time the
// count is known. So this writes the totals and recomputes the percentage from
// whatever has been parsed so far, rather than setting page_parsed and undoing
// that progress.
//
// total_page is also the pipeline's marker for "triage has finished": while it
// is zero a batch cannot know whether more pages are still coming, so it never
// finishes the document.
func (r *Repository) SetParseTotals(ctx context.Context, id string, total, ocrPages int) error {
	query := `
		UPDATE hawkeye_documents
		SET total_page = ?, ocr_page_count = ?,
		    page_parsed_percentage = CASE
		        WHEN ? > 0 THEN (page_parsed * 100.0) / ?
		        ELSE 0
		    END,
		    updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`

	if _, err := r.db.NewRaw(query, total, ocrPages, total, total, time.Now().UTC(), id).Exec(ctx); err != nil {
		return fmt.Errorf("set parse totals: %w", err)
	}
	return nil
}

func (r *Repository) AdvanceParsed(ctx context.Context, id string, delta int) error {
	query := `
		UPDATE hawkeye_documents
		SET page_parsed = page_parsed + ?,
		    page_parsed_percentage = CASE
		        WHEN total_page > 0 THEN ((page_parsed + ?) * 100.0) / total_page
		        ELSE 0
		    END,
		    updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`

	if _, err := r.db.NewRaw(query, delta, delta, time.Now().UTC(), id).Exec(ctx); err != nil {
		return fmt.Errorf("advance parsed pages: %w", err)
	}
	return nil
}

// ResetStuckParsing returns documents left mid-parse by a dead process to
// QUEUED. A parse can outlive a deploy, so without this one restart makes a
// document permanently unparseable.
//
// QUEUED rather than IDLE: the document was asked for and never finished, so
// the next idle triage runner picks it up on its own rather than waiting for
// someone to notice and ask again.
func (r *Repository) ResetStuckParsing(ctx context.Context) (int64, error) {
	query := `UPDATE hawkeye_documents SET parse_state = ?, updated_at = ? WHERE parse_state = ?`

	res, err := r.db.NewRaw(query, entity.ParseStateQueued, time.Now().UTC(), entity.ParseStateParsing).Exec(ctx)
	if err != nil {
		return 0, fmt.Errorf("reset stuck parsing: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("reset stuck parsing rows: %w", err)
	}
	return affected, nil
}
