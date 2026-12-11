package parse

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"time"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository/object"
	parserepo "github.com/moeghifar/hawkeye/module/hawkeye/parses/repository/parse"
	"github.com/google/uuid"
)

type service struct {
	parses  parserepo.ParseRepository
	objects object.ObjectRepository
}

func Init(parses parserepo.ParseRepository, objects object.ObjectRepository) *service {
	return &service{parses: parses, objects: objects}
}

// SavePage stores one page's text and verdict. The rendered image is not here:
// it is produced by the screenshot pool, arrives later, and lands through
// SavePageImage.
func (s *service) SavePage(ctx context.Context, in SavePageInput) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("generate id: %w", err)
	}

	now := time.Now().UTC()
	if err := s.parses.Save(ctx, entity.Parse{
		ID:                   id.String(),
		DocumentID:           in.DocumentID,
		Page:                 in.Page,
		RawTxt:               in.Text,
		RawMd:                in.Markdown,
		NeedsOCR:             in.NeedsOCR,
		OCRReasons:           encodeReasons(in.OCRReasons),
		TextLength:           in.TextLength,
		TextCoverage:         in.TextCoverage,
		HasSubstantialImages: in.HasSubstantialImages,
		ImageBlockCount:      in.ImageBlockCount,
		ImageCoverage:        in.ImageCoverage,
		LargestImageCoverage: in.LargestImageCoverage,
		FullPageImage:        in.FullPageImage,
		IsGarbled:            in.IsGarbled,
		PageArea:             in.PageArea,
		CharCount:            len(in.Text),
		ParseDPI:             in.ParseDPI,
		DurationMS:           in.DurationMS,
		ParseStartedAt:       optionalTime(in.StartedAt),
		ParseFinishedAt:      optionalTime(in.FinishedAt),
		CreatedAt:            now,
		UpdatedAt:            now,
	}); err != nil {
		return fmt.Errorf("save page: %w", err)
	}
	return nil
}

// SavePageImage stores one rendered page and points its row at the object.
// Storage first, so a row never points at an object that does not exist; the
// reverse leaves a stray object, which is recoverable.
func (s *service) SavePageImage(ctx context.Context, in SavePageImageInput) error {
	if len(in.PNG) == 0 {
		return nil
	}

	key := imageKey(in.DocDir, in.Page)
	png := compressPNG(in.PNG)
	if err := s.objects.Put(ctx, key, bytes.NewReader(png)); err != nil {
		return fmt.Errorf("save page image: %w", err)
	}

	if err := s.parses.SaveImage(ctx, entity.PageImage{
		DocumentID: in.DocumentID,
		Page:       in.Page,
		RawImg:     key,
		ImgBytes:   int64(len(png)),
		ImgWidth:   in.ImgWidth,
		ImgHeight:  in.ImgHeight,
		ImgMime:    in.ImgMime,
	}); err != nil {
		return fmt.Errorf("save page image row: %w", err)
	}
	return nil
}

func (s *service) ParsedPages(ctx context.Context, docID string) ([]int, error) {
	pages, err := s.parses.ParsedPages(ctx, docID)
	if err != nil {
		return nil, fmt.Errorf("parses.ParsedPages: %w", err)
	}
	return pages, nil
}

// PageStats counts what a document's stored pages amount to. Derived from the
// rows on every read, so it cannot drift the way a counter does.
func (s *service) PageStats(ctx context.Context, docID string) (entity.PageStats, error) {
	stats, err := s.parses.Stats(ctx, docID)
	if err != nil {
		return entity.PageStats{}, fmt.Errorf("parses.PageStats: %w", err)
	}
	return stats, nil
}

// encodeReasons stores liteparse's reasons as a JSON array. A marshal failure
// on a []string is not a real path, so an empty array is the honest fallback
// rather than failing a page that parsed correctly.
func encodeReasons(reasons []string) string {
	if len(reasons) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(reasons)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func (s *service) GetByID(ctx context.Context, id string) (entity.Parse, error) {
	return s.parses.GetByID(ctx, id)
}

func (s *service) GetByDocPage(ctx context.Context, docID string, page int) (entity.Parse, error) {
	return s.parses.GetByDocPage(ctx, docID, page)
}

func (s *service) OpenImage(ctx context.Context, id string) (io.ReadCloser, error) {
	parse, err := s.parses.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if parse.RawImg == "" {
		return nil, entity.ErrNotFound
	}

	rc, err := s.objects.Get(ctx, parse.RawImg)
	if err != nil {
		// The row survives its object, so a missing file is "not found" here
		// rather than a server error.
		return nil, entity.ErrNotFound
	}
	return rc, nil
}

func (s *service) ListOffset(ctx context.Context, docID string, page paginate.Offset) (ListResult, error) {
	page.Normalize()

	parses, total, err := s.parses.ListOffset(ctx, docID, page)
	if err != nil {
		return ListResult{}, fmt.Errorf("parses.ListOffset: %w", err)
	}
	return ListResult{Parses: parses, Total: total}, nil
}

func (s *service) ListCursor(ctx context.Context, docID string, page paginate.Cursor) (CursorResult, error) {
	page.Normalize()

	// Over-fetch by one to learn whether a further page exists.
	probe := page
	probe.Limit = page.Limit + 1

	parses, err := s.parses.ListCursor(ctx, docID, probe)
	if err != nil {
		return CursorResult{}, fmt.Errorf("parses.ListCursor: %w", err)
	}

	var next string
	if len(parses) > page.Limit {
		parses = parses[:page.Limit]
		last := parses[len(parses)-1]
		next = paginate.Encode(paginate.Position{CreatedAt: last.CreatedAt, ID: last.ID})
	}

	return CursorResult{Parses: parses, NextCursor: next}, nil
}

// imageKey puts a page image beside the document it came from, so everything
// belonging to one document shares a single storage prefix.
func imageKey(docDir string, page int) string {
	return path.Join(docDir, fmt.Sprintf("page-%d.png", page))
}

// optionalTime keeps a zero time out of the database: a column that is either
// a real instant or NULL cannot be mistaken for one that means year zero.
func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	utc := t.UTC()
	return &utc
}
