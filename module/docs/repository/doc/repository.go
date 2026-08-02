package doc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/docs/entity"
)

const columns = `id, filename, name, ext, hashed, object_key, size_bytes,
	parse_state, total_page, page_parsed, page_parsed_percentage,
	created_at, updated_at, deleted_at`

type Repository struct {
	db *sqlx.DB
}

func Init(deps *infra.Dependencies) *Repository {
	return &Repository{db: deps.DB}
}

func (r *Repository) Create(ctx context.Context, in entity.Doc) error {
	model := FromEntity(in)

	query := r.db.Rebind(`
		INSERT INTO docs (` + columns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)

	_, err := r.db.ExecContext(ctx, query,
		model.ID, model.Filename, model.Name, model.Ext, model.Hashed,
		model.ObjectKey, model.SizeBytes, model.ParseState, model.TotalPage,
		model.PageParsed, model.PageParsedPercentage,
		model.CreatedAt, model.UpdatedAt, model.DeletedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return entity.ErrDuplicate
		}
		return fmt.Errorf("insert doc: %w", err)
	}
	return nil
}

func (r *Repository) GetByID(ctx context.Context, id string) (entity.Doc, error) {
	var model Model

	query := r.db.Rebind(`SELECT ` + columns + ` FROM docs WHERE id = ? AND deleted_at IS NULL`)
	if err := r.db.GetContext(ctx, &model, query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return entity.Doc{}, entity.ErrNotFound
		}
		return entity.Doc{}, fmt.Errorf("select doc by id: %w", err)
	}
	return model.ToEntity(), nil
}

func (r *Repository) GetByHash(ctx context.Context, hash string) (entity.Doc, error) {
	var model Model

	query := r.db.Rebind(`SELECT ` + columns + ` FROM docs WHERE hashed = ? AND deleted_at IS NULL`)
	if err := r.db.GetContext(ctx, &model, query, hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return entity.Doc{}, entity.ErrNotFound
		}
		return entity.Doc{}, fmt.Errorf("select doc by hash: %w", err)
	}
	return model.ToEntity(), nil
}

// ListOffset returns one filtered page plus the total row count for that filter.
func (r *Repository) ListOffset(ctx context.Context, filter ListFilter, page paginate.Offset) ([]entity.Doc, int, error) {
	where := []string{"deleted_at IS NULL"}
	args := []any{}

	if filter.Name != "" {
		where = append(where, "name LIKE ?")
		args = append(args, "%"+filter.Name+"%")
	}
	if filter.Ext != "" {
		where = append(where, "ext = ?")
		args = append(args, filter.Ext)
	}
	if filter.ParseState != "" {
		where = append(where, "parse_state = ?")
		args = append(args, filter.ParseState)
	}

	clause := " WHERE " + strings.Join(where, " AND ")

	var total int
	countQuery := r.db.Rebind(`SELECT COUNT(*) FROM docs` + clause)
	if err := r.db.GetContext(ctx, &total, countQuery, args...); err != nil {
		return nil, 0, fmt.Errorf("count docs: %w", err)
	}

	listQuery := r.db.Rebind(`SELECT ` + columns + ` FROM docs` + clause +
		` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`)

	var models []Model
	listArgs := append(append([]any{}, args...), page.Limit, page.Offset)
	if err := r.db.SelectContext(ctx, &models, listQuery, listArgs...); err != nil {
		return nil, 0, fmt.Errorf("select docs: %w", err)
	}

	return toEntities(models), total, nil
}

// ListCursor walks the (created_at, id) keyset descending. No filters — the
// keyset is only stable over an unfiltered ordering.
func (r *Repository) ListCursor(ctx context.Context, page paginate.Cursor) ([]entity.Doc, error) {
	query := `SELECT ` + columns + ` FROM docs WHERE deleted_at IS NULL`
	args := []any{}

	if page.After != nil {
		// Strict tuple comparison so rows sharing a timestamp are not skipped.
		query += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, page.After.CreatedAt, page.After.CreatedAt, page.After.ID)
	}

	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, page.Limit)

	var models []Model
	if err := r.db.SelectContext(ctx, &models, r.db.Rebind(query), args...); err != nil {
		return nil, fmt.Errorf("select docs by cursor: %w", err)
	}
	return toEntities(models), nil
}

func (r *Repository) SoftDelete(ctx context.Context, id string) error {
	now := time.Now().UTC()

	query := r.db.Rebind(`UPDATE docs SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`)
	res, err := r.db.ExecContext(ctx, query, now, now, id)
	if err != nil {
		return fmt.Errorf("soft delete doc: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("soft delete doc rows: %w", err)
	}
	if affected == 0 {
		return entity.ErrNotFound
	}
	return nil
}

func toEntities(models []Model) []entity.Doc {
	docs := make([]entity.Doc, 0, len(models))
	for _, m := range models {
		docs = append(docs, m.ToEntity())
	}
	return docs
}

// isUniqueViolation covers both dialects without importing driver-specific
// error types: sqlite reports "UNIQUE constraint failed", postgres SQLSTATE 23505.
func isUniqueViolation(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "23505")
}
