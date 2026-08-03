package parse

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/parses/entity"
)

const columns = `id, docs_id, page, raw_img, raw_txt, status, created_at, updated_at, deleted_at`

type Repository struct {
	db *sqlx.DB
}

func Init(deps *infra.Dependencies) *Repository {
	return &Repository{db: deps.DB}
}

// Save updates the live row for this (document, page) or inserts it. Update
// first, insert if nothing matched: portable across both drivers, and no
// dialect-specific upsert syntax to keep in sync.
func (r *Repository) Save(ctx context.Context, in entity.Parse) error {
	model := FromEntity(in)

	update := r.db.Rebind(`
		UPDATE parses
		SET raw_img = ?, raw_txt = ?, status = ?, updated_at = ?
		WHERE docs_id = ? AND page = ? AND deleted_at IS NULL`)

	res, err := r.db.ExecContext(ctx, update,
		model.RawImg, model.RawTxt, model.Status, model.UpdatedAt, model.DocsID, model.Page)
	if err != nil {
		return fmt.Errorf("update parse: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update parse rows: %w", err)
	}
	if affected > 0 {
		return nil
	}

	insert := r.db.Rebind(`INSERT INTO parses (` + columns + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := r.db.ExecContext(ctx, insert,
		model.ID, model.DocsID, model.Page, model.RawImg, model.RawTxt, model.Status,
		model.CreatedAt, model.UpdatedAt, model.DeletedAt,
	); err != nil {
		return fmt.Errorf("insert parse: %w", err)
	}
	return nil
}

func (r *Repository) GetByID(ctx context.Context, id string) (entity.Parse, error) {
	var model Model

	query := r.db.Rebind(`SELECT ` + columns + ` FROM parses WHERE id = ? AND deleted_at IS NULL`)
	if err := r.db.GetContext(ctx, &model, query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return entity.Parse{}, entity.ErrNotFound
		}
		return entity.Parse{}, fmt.Errorf("select parse by id: %w", err)
	}
	return model.ToEntity(), nil
}

// ListOffset returns one page of a document's parses, ordered by page number —
// the order a reader expects, unlike the keyset walk below.
func (r *Repository) ListOffset(ctx context.Context, docID string, page paginate.Offset) ([]entity.Parse, int, error) {
	var total int
	countQuery := r.db.Rebind(`SELECT COUNT(*) FROM parses WHERE docs_id = ? AND deleted_at IS NULL`)
	if err := r.db.GetContext(ctx, &total, countQuery, docID); err != nil {
		return nil, 0, fmt.Errorf("count parses: %w", err)
	}

	listQuery := r.db.Rebind(`SELECT ` + columns + ` FROM parses
		WHERE docs_id = ? AND deleted_at IS NULL
		ORDER BY page ASC LIMIT ? OFFSET ?`)

	var models []Model
	if err := r.db.SelectContext(ctx, &models, listQuery, docID, page.Limit, page.Offset); err != nil {
		return nil, 0, fmt.Errorf("select parses: %w", err)
	}
	return toEntities(models), total, nil
}

// ListCursor walks (created_at, id) descending within one document. The
// document scope is fixed for the whole walk, so the keyset stays stable.
func (r *Repository) ListCursor(ctx context.Context, docID string, page paginate.Cursor) ([]entity.Parse, error) {
	query := `SELECT ` + columns + ` FROM parses WHERE docs_id = ? AND deleted_at IS NULL`
	args := []any{docID}

	if page.After != nil {
		query += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, page.After.CreatedAt, page.After.CreatedAt, page.After.ID)
	}

	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, page.Limit)

	var models []Model
	if err := r.db.SelectContext(ctx, &models, r.db.Rebind(query), args...); err != nil {
		return nil, fmt.Errorf("select parses by cursor: %w", err)
	}
	return toEntities(models), nil
}
