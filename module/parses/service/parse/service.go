package parse

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/parses/entity"
	"github.com/moeghifar/hawkeye/module/parses/repository/object"
	parserepo "github.com/moeghifar/hawkeye/module/parses/repository/parse"
)

type service struct {
	parses  parserepo.ParseRepository
	objects object.ObjectRepository
}

func Init(parses parserepo.ParseRepository, objects object.ObjectRepository) *service {
	return &service{parses: parses, objects: objects}
}

// SavePage stores the page image, then the row. Storage first, so a row never
// points at an object that does not exist; the reverse leaves a stray object,
// which is recoverable.
func (s *service) SavePage(ctx context.Context, in SavePageInput) error {
	key := ""
	if len(in.PNG) > 0 {
		key = imageKey(in.DocsID, in.Page)
		png := compressPNG(in.PNG)
		if err := s.objects.Put(ctx, key, bytes.NewReader(png)); err != nil {
			return fmt.Errorf("save page image: %w", err)
		}
	}

	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("generate id: %w", err)
	}

	now := time.Now().UTC()
	if err := s.parses.Save(ctx, entity.Parse{
		ID:        id.String(),
		DocsID:    in.DocsID,
		Page:      in.Page,
		RawImg:    key,
		RawTxt:    in.Text,
		Status:    entity.StatusFinished,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		return fmt.Errorf("save page: %w", err)
	}
	return nil
}

func (s *service) GetByID(ctx context.Context, id string) (entity.Parse, error) {
	return s.parses.GetByID(ctx, id)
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

func imageKey(docID string, page int) string {
	return fmt.Sprintf("parses/%s/%d.png", docID, page)
}
