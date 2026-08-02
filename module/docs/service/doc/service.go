package doc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/docs/entity"
	docrepo "github.com/moeghifar/hawkeye/module/docs/repository/doc"
	"github.com/moeghifar/hawkeye/module/docs/repository/object"
)

// Options are the upload rules this service enforces.
type Options struct {
	AllowedExt []string
}

type service struct {
	docs    docrepo.DocRepository
	objects object.ObjectRepository
	allowed map[string]bool
}

func Init(docs docrepo.DocRepository, objects object.ObjectRepository, opts Options) *service {
	allowed := make(map[string]bool, len(opts.AllowedExt))
	for _, ext := range opts.AllowedExt {
		allowed[normalizeExt(ext)] = true
	}

	return &service{docs: docs, objects: objects, allowed: allowed}
}

// Upload validates, deduplicates, stores the bytes, then records the doc.
func (s *service) Upload(ctx context.Context, in UploadInput) (entity.Doc, error) {
	if in.Size <= 0 {
		return entity.Doc{}, entity.ErrEmptyFile
	}

	ext := normalizeExt(filepath.Ext(in.Filename))
	if !s.allowed[ext] {
		return entity.Doc{}, fmt.Errorf("%w: %q", entity.ErrUnsupportedExt, ext)
	}

	hash, err := s.hash(in)
	if err != nil {
		return entity.Doc{}, err
	}

	// Cheap pre-check; the partial unique index is what actually guarantees it.
	if existing, err := s.docs.GetByHash(ctx, hash); err == nil {
		return existing, entity.ErrDuplicate
	} else if !errors.Is(err, entity.ErrNotFound) {
		return entity.Doc{}, fmt.Errorf("docs.GetByHash: %w", err)
	}

	id, err := uuid.NewV7()
	if err != nil {
		return entity.Doc{}, fmt.Errorf("generate id: %w", err)
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(in.Filename), filepath.Ext(in.Filename))
	}

	objectKey := fmt.Sprintf("docs/%s.%s", id.String(), ext)
	if err := s.store(ctx, in, objectKey); err != nil {
		return entity.Doc{}, err
	}

	now := time.Now().UTC()
	doc := entity.Doc{
		ID:         id.String(),
		Filename:   filepath.Base(in.Filename),
		Name:       name,
		Ext:        ext,
		Hashed:     hash,
		ObjectKey:  objectKey,
		SizeBytes:  in.Size,
		ParseState: entity.ParseStateIdle,
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	if err := s.docs.Create(ctx, doc); err != nil {
		// Lost a race, or the write failed — don't leave the bytes orphaned.
		if delErr := s.objects.Delete(ctx, objectKey); delErr != nil {
			slog.ErrorContext(ctx, "orphaned object after failed insert",
				"object_key", objectKey, "error", delErr)
		}

		if errors.Is(err, entity.ErrDuplicate) {
			existing, getErr := s.docs.GetByHash(ctx, hash)
			if getErr != nil {
				return entity.Doc{}, entity.ErrDuplicate
			}
			return existing, entity.ErrDuplicate
		}
		return entity.Doc{}, fmt.Errorf("docs.Create: %w", err)
	}

	return doc, nil
}

func (s *service) GetByID(ctx context.Context, id string) (entity.Doc, error) {
	doc, err := s.docs.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return entity.Doc{}, err
		}
		return entity.Doc{}, fmt.Errorf("docs.GetByID: %w", err)
	}
	return doc, nil
}

func (s *service) ListOffset(ctx context.Context, filter docrepo.ListFilter, page paginate.Offset) (ListResult, error) {
	page.Normalize()

	docs, total, err := s.docs.ListOffset(ctx, filter, page)
	if err != nil {
		return ListResult{}, fmt.Errorf("docs.ListOffset: %w", err)
	}
	return ListResult{Docs: docs, Total: total}, nil
}

func (s *service) ListCursor(ctx context.Context, page paginate.Cursor) (CursorResult, error) {
	page.Normalize()

	// Over-fetch by one to learn whether a further page exists.
	probe := page
	probe.Limit = page.Limit + 1

	docs, err := s.docs.ListCursor(ctx, probe)
	if err != nil {
		return CursorResult{}, fmt.Errorf("docs.ListCursor: %w", err)
	}

	var next string
	if len(docs) > page.Limit {
		docs = docs[:page.Limit]
		last := docs[len(docs)-1]
		next = paginate.Encode(paginate.Position{CreatedAt: last.CreatedAt, ID: last.ID})
	}

	return CursorResult{Docs: docs, NextCursor: next}, nil
}

// Delete soft-deletes the record and removes the stored bytes.
func (s *service) Delete(ctx context.Context, id string) error {
	doc, err := s.docs.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return err
		}
		return fmt.Errorf("docs.GetByID: %w", err)
	}

	if err := s.docs.SoftDelete(ctx, id); err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return err
		}
		return fmt.Errorf("docs.SoftDelete: %w", err)
	}

	// The row is already gone from every read path; a failure here only leaks
	// bytes, so log it rather than failing the request.
	if err := s.objects.Delete(ctx, doc.ObjectKey); err != nil {
		slog.ErrorContext(ctx, "failed to remove object for deleted doc",
			"doc_id", id, "object_key", doc.ObjectKey, "error", err)
	}

	return nil
}

func (s *service) hash(in UploadInput) (string, error) {
	rc, err := in.Open()
	if err != nil {
		return "", fmt.Errorf("open upload for hashing: %w", err)
	}
	defer rc.Close()

	sum := sha256.New()
	if _, err := io.Copy(sum, rc); err != nil {
		return "", fmt.Errorf("hash upload: %w", err)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func (s *service) store(ctx context.Context, in UploadInput, key string) error {
	rc, err := in.Open()
	if err != nil {
		return fmt.Errorf("open upload for storage: %w", err)
	}
	defer rc.Close()

	if err := s.objects.Put(ctx, key, rc); err != nil {
		return fmt.Errorf("objects.Put: %w", err)
	}
	return nil
}

func normalizeExt(ext string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
}
