package doc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	"github.com/uptrace/bun"
)

const columns = `id, filename, name, ext, mime_type, hashed, object_key, size_bytes,
	parse_state, parse_attempt, parse_error,
	total_page, page_parsed, page_parsed_percentage, ocr_page_count,
	parse_started_at, parse_finished_at,
	created_at, updated_at, deleted_at`

type Repository struct {
	db *bun.DB
}

func Init(deps *infra.Dependencies) *Repository {
	return &Repository{db: deps.Postgres.Main()}
}

func (r *Repository) Create(ctx context.Context, in entity.Doc) error {
	model := FromEntity(in)

	query := `
		INSERT INTO hawkeye_documents (` + columns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	_, err := r.db.NewRaw(query, model.ID, model.Filename, model.Name, model.Ext, model.MimeType, model.Hashed, model.ObjectKey, model.SizeBytes, model.ParseState, model.ParseAttempt, model.ParseError, model.TotalPage, model.PageParsed, model.PageParsedPercentage, model.OCRPageCount, model.ParseStartedAt, model.ParseFinishedAt, model.CreatedAt, model.UpdatedAt, model.DeletedAt).Exec(ctx)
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

	query := `SELECT ` + columns + ` FROM hawkeye_documents WHERE id = ? AND deleted_at IS NULL`
	if err := r.db.NewRaw(query, id).Scan(ctx, &model); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return entity.Doc{}, entity.ErrNotFound
		}
		return entity.Doc{}, fmt.Errorf("select doc by id: %w", err)
	}
	return model.ToEntity(), nil
}

func (r *Repository) GetByHash(ctx context.Context, hash string) (entity.Doc, error) {
	var model Model

	query := `SELECT ` + columns + ` FROM hawkeye_documents WHERE hashed = ? AND deleted_at IS NULL`
	if err := r.db.NewRaw(query, hash).Scan(ctx, &model); err != nil {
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
	if filter.Tag != "" {
		// EXISTS rather than a JOIN: a document with several tags must still
		// appear once, and the keyset ordering must stay on docs alone.
		where = append(where, `EXISTS (
			SELECT 1 FROM hawkeye_document_taxonomies dt
			JOIN hawkeye_taxonomies t ON t.id = dt.taxonomy_id AND t.deleted_at IS NULL
			WHERE dt.document_id = hawkeye_documents.id AND t.type = 'tag' AND t.path = ?)`)
		args = append(args, filter.Tag)
	}
	if filter.Category != "" {
		// The subtree, not just the node: browsing a folder shows what is filed
		// in its subfolders too. The trailing slash keeps "kepegawaian" from
		// matching "kepegawaian-lama".
		where = append(where, `EXISTS (
			SELECT 1 FROM hawkeye_document_taxonomies dt
			JOIN hawkeye_taxonomies t ON t.id = dt.taxonomy_id AND t.deleted_at IS NULL
			WHERE dt.document_id = hawkeye_documents.id AND t.type = 'category'
			  AND (t.path = ? OR t.path LIKE ?))`)
		args = append(args, filter.Category, filter.Category+"/%")
	}
	if filter.ParseState != "" {
		where = append(where, "parse_state = ?")
		args = append(args, filter.ParseState)
	}

	clause := " WHERE " + strings.Join(where, " AND ")

	var total int
	countQuery := `SELECT COUNT(*) FROM hawkeye_documents` + clause
	if err := r.db.NewRaw(countQuery, args...).Scan(ctx, &total); err != nil {
		return nil, 0, fmt.Errorf("count docs: %w", err)
	}

	listQuery := `SELECT ` + columns + ` FROM hawkeye_documents` + clause +
		` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`

	var models []Model
	listArgs := append(append([]any{}, args...), page.Limit, page.Offset)
	if err := r.db.NewRaw(listQuery, listArgs...).Scan(ctx, &models); err != nil {
		return nil, 0, fmt.Errorf("select docs: %w", err)
	}

	return toEntities(models), total, nil
}

// ListCursor walks the (created_at, id) keyset descending. No filters — the
// keyset is only stable over an unfiltered ordering.
func (r *Repository) ListCursor(ctx context.Context, page paginate.Cursor) ([]entity.Doc, error) {
	query := `SELECT ` + columns + ` FROM hawkeye_documents WHERE deleted_at IS NULL`
	args := []any{}

	if page.After != nil {
		// Strict tuple comparison so rows sharing a timestamp are not skipped.
		query += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, page.After.CreatedAt, page.After.CreatedAt, page.After.ID)
	}

	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, page.Limit)

	var models []Model
	if err := r.db.NewRaw(query, args...).Scan(ctx, &models); err != nil {
		return nil, fmt.Errorf("select docs by cursor: %w", err)
	}
	return toEntities(models), nil
}

func (r *Repository) SoftDelete(ctx context.Context, id string) error {
	now := time.Now().UTC()

	query := `UPDATE hawkeye_documents SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`
	res, err := r.db.NewRaw(query, now, now, id).Exec(ctx)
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
