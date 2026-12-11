package taxonomy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	"github.com/uptrace/bun"
)

const columns = `id, type, name, slug, path, parent_id, visibility,
	created_at, updated_at, deleted_at`

type Repository struct {
	db *bun.DB
}

func Init(deps *infra.Dependencies) *Repository {
	return &Repository{db: deps.Postgres.Main()}
}

func (r *Repository) Create(ctx context.Context, in entity.Taxonomy) error {
	model := FromEntity(in)

	query := `INSERT INTO hawkeye_taxonomies (` + columns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	_, err := r.db.NewRaw(query, model.ID, model.Type, model.Name, model.Slug, model.Path, model.ParentID, model.Visibility, model.CreatedAt, model.UpdatedAt, model.DeletedAt).Exec(ctx)
	if err != nil {
		if isUniqueViolation(err) {
			return entity.ErrTaxonomyDuplicate
		}
		return fmt.Errorf("insert taxonomy: %w", err)
	}
	return nil
}

func (r *Repository) GetByID(ctx context.Context, id string) (entity.Taxonomy, error) {
	var model Model

	query := `SELECT ` + columns + ` FROM hawkeye_taxonomies WHERE id = ? AND deleted_at IS NULL`
	if err := r.db.NewRaw(query, id).Scan(ctx, &model); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return entity.Taxonomy{}, entity.ErrTaxonomyNotFound
		}
		return entity.Taxonomy{}, fmt.Errorf("select taxonomy by id: %w", err)
	}
	return model.ToEntity(), nil
}

func (r *Repository) List(ctx context.Context, filter ListFilter) ([]entity.Taxonomy, error) {
	where := []string{"deleted_at IS NULL"}
	args := []any{}

	if filter.Type != "" {
		where = append(where, "type = ?")
		args = append(args, filter.Type)
	}
	if filter.Visibility != "" {
		where = append(where, "visibility = ?")
		args = append(args, filter.Visibility)
	}
	if filter.Name != "" {
		where = append(where, "name LIKE ?")
		args = append(args, "%"+filter.Name+"%")
	}
	if filter.Under != "" {
		// The node itself and everything beneath it. The trailing slash keeps
		// "kepegawaian" from matching "kepegawaian-lama".
		where = append(where, "(path = ? OR path LIKE ?)")
		args = append(args, filter.Under, filter.Under+"/%")
	}

	query := `SELECT ` + columns + ` FROM hawkeye_taxonomies WHERE ` +
		strings.Join(where, " AND ") + ` ORDER BY path ASC`

	var models []Model
	if err := r.db.NewRaw(query, args...).Scan(ctx, &models); err != nil {
		return nil, fmt.Errorf("select taxonomies: %w", err)
	}
	return toEntities(models), nil
}

func (r *Repository) ByPaths(ctx context.Context, taxonomyType string, paths []string) ([]entity.Taxonomy, error) {
	if len(paths) == 0 {
		return nil, nil
	}

	// bun.In expands the slice into the IN list; without it the driver would be
	// handed one argument that happens to be a slice.
	query := `SELECT ` + columns + ` FROM hawkeye_taxonomies
		WHERE deleted_at IS NULL AND type = ? AND path IN (?)`
	args := []any{taxonomyType, bun.In(paths)}

	var models []Model
	if err := r.db.NewRaw(query, args...).Scan(ctx, &models); err != nil {
		return nil, fmt.Errorf("select taxonomies by path: %w", err)
	}
	return toEntities(models), nil
}

func (r *Repository) Update(ctx context.Context, in entity.Taxonomy) error {
	query := `UPDATE hawkeye_taxonomies
		SET name = ?, slug = ?, path = ?, visibility = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`

	res, err := r.db.NewRaw(query, in.Name, in.Slug, in.Path, string(in.Visibility), in.UpdatedAt, in.ID).Exec(ctx)
	if err != nil {
		if isUniqueViolation(err) {
			return entity.ErrTaxonomyDuplicate
		}
		return fmt.Errorf("update taxonomy: %w", err)
	}
	return checkAffected(res, entity.ErrTaxonomyNotFound, "update taxonomy")
}

// RepathDescendants rewrites stored paths after a rename. parent_id is the
// truth; path is derived from it, so it must follow.
func (r *Repository) RepathDescendants(ctx context.Context, oldPath, newPath string) error {
	// Only the leading old path is replaced, so a slug repeated deeper in the
	// chain is left alone.
	query := `UPDATE hawkeye_taxonomies
		SET path = ? || SUBSTR(path, ?), updated_at = ?
		WHERE deleted_at IS NULL AND path LIKE ?`

	_, err := r.db.NewRaw(query, newPath, len(oldPath)+1, time.Now().UTC(), oldPath+"/%").Exec(ctx)
	if err != nil {
		return fmt.Errorf("repath descendants: %w", err)
	}
	return nil
}

func (r *Repository) HasChildren(ctx context.Context, id string) (bool, error) {
	var count int

	query := `SELECT COUNT(*) FROM hawkeye_taxonomies WHERE parent_id = ? AND deleted_at IS NULL`
	if err := r.db.NewRaw(query, id).Scan(ctx, &count); err != nil {
		return false, fmt.Errorf("count taxonomy children: %w", err)
	}
	return count > 0, nil
}

// SoftDelete retires an entry. The document edges are left in place: they point
// at the row by id, and a restored entry should come back with its documents.
func (r *Repository) SoftDelete(ctx context.Context, id string) error {
	now := time.Now().UTC()

	query := `UPDATE hawkeye_taxonomies SET deleted_at = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`

	res, err := r.db.NewRaw(query, now, now, id).Exec(ctx)
	if err != nil {
		return fmt.Errorf("soft delete taxonomy: %w", err)
	}
	return checkAffected(res, entity.ErrTaxonomyNotFound, "soft delete taxonomy")
}

// Attach adds edges, ignoring ones that already exist so re-classifying is
// idempotent rather than an error. The type is denormalised onto the edge: it is
// what the "one category per document" index keys on.
func (r *Repository) Attach(ctx context.Context, docsID string, entries []entity.Taxonomy) error {
	if len(entries) == 0 {
		return nil
	}

	now := time.Now().UTC()
	values := make([]string, 0, len(entries))
	args := make([]any, 0, len(entries)*4)
	for _, entry := range entries {
		values = append(values, "(?, ?, ?, ?)")
		args = append(args, docsID, entry.ID, string(entry.Type), now)
	}

	// The conflict target is the primary key, deliberately: an untargeted
	// ON CONFLICT DO NOTHING would also swallow the "one category per document"
	// index, silently leaving the document in the category it was already in.
	// Re-attaching the same edge is a no-op; a second category is an error.
	query := `INSERT INTO hawkeye_document_taxonomies (document_id, taxonomy_id, type, created_at)
		VALUES ` + strings.Join(values, ", ") +
		` ON CONFLICT (document_id, taxonomy_id) DO NOTHING`

	if _, err := r.db.NewRaw(query, args...).Exec(ctx); err != nil {
		if isUniqueViolation(err) {
			// The partial index refusing a second category for this document.
			return entity.ErrTaxonomyDuplicate
		}
		return fmt.Errorf("insert document taxonomies: %w", err)
	}
	return nil
}

func (r *Repository) DetachType(ctx context.Context, docsID, taxonomyType string) error {
	query := `DELETE FROM hawkeye_document_taxonomies WHERE document_id = ? AND type = ?`
	if _, err := r.db.NewRaw(query, docsID, taxonomyType).Exec(ctx); err != nil {
		return fmt.Errorf("delete document taxonomies: %w", err)
	}
	return nil
}

func (r *Repository) ForDocs(ctx context.Context, docsIDs []string) (map[string]DocTaxonomies, error) {
	if len(docsIDs) == 0 {
		return map[string]DocTaxonomies{}, nil
	}

	query := `
		SELECT dt.document_id, t.id, t.type, t.name, t.slug, t.path, t.parent_id,
		       t.visibility, t.created_at, t.updated_at, t.deleted_at
		FROM hawkeye_document_taxonomies dt
		JOIN hawkeye_taxonomies t ON t.id = dt.taxonomy_id AND t.deleted_at IS NULL
		WHERE dt.document_id IN (?)
		ORDER BY t.path ASC`
	args := []any{bun.In(docsIDs)}

	var rows []docTaxonomyModel
	if err := r.db.NewRaw(query, args...).Scan(ctx, &rows); err != nil {
		return nil, fmt.Errorf("select document taxonomies: %w", err)
	}

	out := make(map[string]DocTaxonomies, len(docsIDs))
	for _, row := range rows {
		found := out[row.DocumentID]
		item := row.Model.ToEntity()

		if item.Type == entity.TaxonomyTypeCategory {
			category := item
			found.Category = &category
		} else {
			found.Tags = append(found.Tags, item)
		}
		out[row.DocumentID] = found
	}
	return out, nil
}

func toEntities(models []Model) []entity.Taxonomy {
	out := make([]entity.Taxonomy, 0, len(models))
	for _, m := range models {
		out = append(out, m.ToEntity())
	}
	return out
}

func checkAffected(res sql.Result, missing error, what string) error {
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s rows: %w", what, err)
	}
	if affected == 0 {
		return missing
	}
	return nil
}

// isUniqueViolation covers both dialects without importing driver-specific
// error types: sqlite reports "UNIQUE constraint failed", postgres SQLSTATE 23505.
func isUniqueViolation(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "23505")
}
