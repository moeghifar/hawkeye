package parse

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
	"github.com/uptrace/bun"
)

const columns = `id, document_id, page, raw_img, raw_txt, raw_md,
	needs_ocr, ocr_reasons,
	text_length, text_coverage, has_substantial_images, image_block_count,
	image_coverage, largest_image_coverage, full_page_image, is_garbled, page_area,
	char_count, img_bytes, parse_dpi, duration_ms,
	parse_started_at, parse_finished_at,
	img_width, img_height, img_mime,
	created_at, updated_at, deleted_at`

type Repository struct {
	db *bun.DB
}

func Init(deps *infra.Dependencies) *Repository {
	return &Repository{db: deps.Postgres.Main()}
}

// Save updates the live row for this (document, page) or inserts it. Update
// first, insert if nothing matched: portable across both drivers, and no
// dialect-specific upsert syntax to keep in sync.
//
// The image columns are not in the UPDATE. They belong to SaveImage, which
// runs on a different pool and normally lands after this: writing them here
// would blank a render every time a page was re-parsed.
func (r *Repository) Save(ctx context.Context, in entity.Parse) error {
	model := FromEntity(in)

	update := `
		UPDATE hawkeye_pages
		SET raw_txt = ?, raw_md = ?, needs_ocr = ?, ocr_reasons = ?,
		    text_length = ?, text_coverage = ?, has_substantial_images = ?,
		    image_block_count = ?, image_coverage = ?, largest_image_coverage = ?,
		    full_page_image = ?, is_garbled = ?, page_area = ?,
		    char_count = ?, parse_dpi = ?, duration_ms = ?,
		    parse_started_at = ?, parse_finished_at = ?, updated_at = ?
		WHERE document_id = ? AND page = ? AND deleted_at IS NULL`

	res, err := r.db.NewRaw(update, model.RawTxt, model.RawMd, model.NeedsOCR, model.OCRReasons, model.TextLength, model.TextCoverage, model.HasSubstantialImages, model.ImageBlockCount, model.ImageCoverage, model.LargestImageCoverage, model.FullPageImage, model.IsGarbled, model.PageArea, model.CharCount, model.ParseDPI, model.DurationMS, model.ParseStartedAt, model.ParseFinishedAt, model.UpdatedAt, model.DocumentID, model.Page).Exec(ctx)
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

	// 29 placeholders, one per name in `columns`, in the same order.
	insert := `INSERT INTO hawkeye_pages (` + columns + `)
		VALUES (` + strings.TrimSuffix(strings.Repeat("?, ", 29), ", ") + `)`
	if _, err := r.db.NewRaw(insert, model.ID, model.DocumentID, model.Page, model.RawImg, model.RawTxt, model.RawMd, model.NeedsOCR, model.OCRReasons, model.TextLength, model.TextCoverage, model.HasSubstantialImages, model.ImageBlockCount, model.ImageCoverage, model.LargestImageCoverage, model.FullPageImage, model.IsGarbled, model.PageArea, model.CharCount, model.ImgBytes, model.ParseDPI, model.DurationMS, model.ParseStartedAt, model.ParseFinishedAt, model.ImgWidth, model.ImgHeight, model.ImgMime, model.CreatedAt, model.UpdatedAt, model.DeletedAt).Exec(ctx); err != nil {
		return fmt.Errorf("insert parse: %w", err)
	}
	return nil
}

// SaveImage writes only the image columns of a page that is already stored.
// The render arrives after the text — a different pool produces it — and a
// full Save from that pool would carry a stale copy of everything else, so the
// two writers touch disjoint columns instead.
//
// A page that is not there is not an error: the row is the parse pool's to
// create, and a render for a page that was never stored has nothing to attach
// to.
func (r *Repository) SaveImage(ctx context.Context, in entity.PageImage) error {
	update := `
		UPDATE hawkeye_pages
		SET raw_img = ?, img_bytes = ?, img_width = ?, img_height = ?, img_mime = ?,
		    updated_at = ?
		WHERE document_id = ? AND page = ? AND deleted_at IS NULL`

	if _, err := r.db.NewRaw(update, in.RawImg, in.ImgBytes, in.ImgWidth, in.ImgHeight, in.ImgMime,
		time.Now().UTC(), in.DocumentID, in.Page).Exec(ctx); err != nil {
		return fmt.Errorf("update parse image: %w", err)
	}
	return nil
}

// ParsedPages returns the page numbers already stored for a document. Page
// numbers only — a resume check must never pull raw_txt.
func (r *Repository) ParsedPages(ctx context.Context, docID string) ([]int, error) {
	query := `SELECT page FROM hawkeye_pages WHERE document_id = ? AND deleted_at IS NULL`

	var pages []int
	if err := r.db.NewRaw(query, docID).Scan(ctx, &pages); err != nil {
		return nil, fmt.Errorf("select parsed pages: %w", err)
	}
	return pages, nil
}

// Stats counts what a document's stored pages amount to: how many exist, how
// many carry a render, and how many went through OCR.
//
// One aggregate over the (document_id, page) index rather than three queries or
// a row scan — the counts are read on every status poll, and ParsedPages, which
// returns every page number, is the wrong shape for a number.
//
// SUM(CASE …) rather than COUNT(…) FILTER: the filter clause is PostgreSQL's,
// and the raw SQL here stays portable like the rest of the file.
func (r *Repository) Stats(ctx context.Context, docID string) (entity.PageStats, error) {
	query := `
		SELECT
			COUNT(*) AS parsed,
			COALESCE(SUM(CASE WHEN raw_img <> '' THEN 1 ELSE 0 END), 0) AS screenshot,
			COALESCE(SUM(CASE WHEN needs_ocr THEN 1 ELSE 0 END), 0) AS ocr
		FROM hawkeye_pages
		WHERE document_id = ? AND deleted_at IS NULL`

	var row struct {
		Parsed     int `bun:"parsed"`
		Screenshot int `bun:"screenshot"`
		OCR        int `bun:"ocr"`
	}
	if err := r.db.NewRaw(query, docID).Scan(ctx, &row); err != nil {
		return entity.PageStats{}, fmt.Errorf("select page stats: %w", err)
	}
	return entity.PageStats{Parsed: row.Parsed, Screenshot: row.Screenshot, OCR: row.OCR}, nil
}

// GetByDocPage reads a page by its position in the document. The live unique
// index on (document_id, page) is what makes that an address as stable as the id.
func (r *Repository) GetByDocPage(ctx context.Context, docID string, page int) (entity.Parse, error) {
	var model Model

	query := `SELECT ` + columns + ` FROM hawkeye_pages
		WHERE document_id = ? AND page = ? AND deleted_at IS NULL`
	if err := r.db.NewRaw(query, docID, page).Scan(ctx, &model); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return entity.Parse{}, entity.ErrNotFound
		}
		return entity.Parse{}, fmt.Errorf("select parse by page: %w", err)
	}
	return model.ToEntity(), nil
}

func (r *Repository) GetByID(ctx context.Context, id string) (entity.Parse, error) {
	var model Model

	query := `SELECT ` + columns + ` FROM hawkeye_pages WHERE id = ? AND deleted_at IS NULL`
	if err := r.db.NewRaw(query, id).Scan(ctx, &model); err != nil {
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
	countQuery := `SELECT COUNT(*) FROM hawkeye_pages WHERE document_id = ? AND deleted_at IS NULL`
	if err := r.db.NewRaw(countQuery, docID).Scan(ctx, &total); err != nil {
		return nil, 0, fmt.Errorf("count parses: %w", err)
	}

	listQuery := `SELECT ` + columns + ` FROM hawkeye_pages
		WHERE document_id = ? AND deleted_at IS NULL
		ORDER BY page ASC LIMIT ? OFFSET ?`

	var models []Model
	if err := r.db.NewRaw(listQuery, docID, page.Limit, page.Offset).Scan(ctx, &models); err != nil {
		return nil, 0, fmt.Errorf("select parses: %w", err)
	}
	return toEntities(models), total, nil
}

// ListCursor walks (created_at, id) descending within one document. The
// document scope is fixed for the whole walk, so the keyset stays stable.
func (r *Repository) ListCursor(ctx context.Context, docID string, page paginate.Cursor) ([]entity.Parse, error) {
	query := `SELECT ` + columns + ` FROM hawkeye_pages WHERE document_id = ? AND deleted_at IS NULL`
	args := []any{docID}

	if page.After != nil {
		query += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, page.After.CreatedAt, page.After.CreatedAt, page.After.ID)
	}

	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, page.Limit)

	var models []Model
	if err := r.db.NewRaw(query, args...).Scan(ctx, &models); err != nil {
		return nil, fmt.Errorf("select parses by cursor: %w", err)
	}
	return toEntities(models), nil
}
