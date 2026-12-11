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

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	docrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/doc"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/object"
	taxrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/taxonomy"
	taxsvc "github.com/moeghifar/hawkeye/module/hawkeye/docs/service/taxonomy"
	"github.com/google/uuid"
)

// Options are the upload rules this service enforces.
type Options struct {
	AllowedExt []string
	// DefaultDir is the storage directory used when an upload does not name one.
	DefaultDir string
}

type service struct {
	docs       docrepo.DocRepository
	objects    object.ObjectRepository
	taxonomies taxsvc.TaxonomyService
	taxEdges   taxrepo.TaxonomyRepository
	allowed    map[string]bool
	defaultDir string
}

func Init(
	docs docrepo.DocRepository,
	objects object.ObjectRepository,
	taxonomies taxsvc.TaxonomyService,
	taxEdges taxrepo.TaxonomyRepository,
	opts Options,
) *service {
	allowed := make(map[string]bool, len(opts.AllowedExt))
	for _, ext := range opts.AllowedExt {
		allowed[normalizeExt(ext)] = true
	}

	// A bad default is a deploy mistake, not a request error, so it fails loudly
	// at wiring time rather than on the first upload.
	defaultDir, err := sanitizeDir(opts.DefaultDir)
	if err != nil {
		panic("hawkeye docs: " + err.Error())
	}

	return &service{
		docs:       docs,
		objects:    objects,
		taxonomies: taxonomies,
		taxEdges:   taxEdges,
		allowed:    allowed,
		defaultDir: defaultDir,
	}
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

	// Resolved before anything is written: an unknown tag or category must not
	// leave a stored object behind.
	tags, err := s.resolveUploadTags(ctx, in.Tags)
	if err != nil {
		return entity.Doc{}, err
	}

	category, err := s.resolveUploadCategory(ctx, in.Category)
	if err != nil {
		return entity.Doc{}, err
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

	objectKey := objectKey(s.defaultDir, id.String(), ext)
	if err := s.store(ctx, in, objectKey); err != nil {
		return entity.Doc{}, err
	}

	now := time.Now().UTC()
	doc := entity.Doc{
		ID:         id.String(),
		Filename:   filepath.Base(in.Filename),
		Name:       name,
		Ext:        ext,
		MimeType:   in.MimeType,
		Hashed:     hash,
		ObjectKey:  objectKey,
		SizeBytes:  in.Size,
		Tags:       tags,
		Category:   category,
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

	classification := tags
	if category != nil {
		classification = append(append([]entity.Taxonomy{}, tags...), *category)
	}
	if err := s.attach(ctx, doc.ID, classification); err != nil {
		return entity.Doc{}, err
	}

	return doc, nil
}

// SetTags replaces a document's tags with exactly the named set. The category
// is untouched: they are different kinds of classification, changed separately.
func (s *service) SetTags(ctx context.Context, id string, paths []string) (entity.Doc, error) {
	doc, err := s.GetByID(ctx, id)
	if err != nil {
		return entity.Doc{}, err
	}

	tags, err := s.taxonomies.Resolve(ctx, entity.TaxonomyTypeTag, paths)
	if err != nil {
		return entity.Doc{}, err
	}

	if err := s.taxEdges.DetachType(ctx, id, string(entity.TaxonomyTypeTag)); err != nil {
		return entity.Doc{}, fmt.Errorf("taxonomies.DetachType: %w", err)
	}
	if err := s.attach(ctx, id, tags); err != nil {
		return entity.Doc{}, err
	}

	doc.Tags = tags
	return doc, nil
}

// SetCategory files a document, or unfiles it when the path is empty. It is a
// replace rather than an add: a document is in at most one category, which the
// schema enforces and this keeps true without relying on the caller to detach
// first.
func (s *service) SetCategory(ctx context.Context, id, path string) (entity.Doc, error) {
	doc, err := s.GetByID(ctx, id)
	if err != nil {
		return entity.Doc{}, err
	}

	var category []entity.Taxonomy
	if taxsvc.NormalizePath(path) != "" {
		category, err = s.taxonomies.Resolve(ctx, entity.TaxonomyTypeCategory, []string{path})
		if err != nil {
			return entity.Doc{}, err
		}
	}

	if err := s.taxEdges.DetachType(ctx, id, string(entity.TaxonomyTypeCategory)); err != nil {
		return entity.Doc{}, fmt.Errorf("taxonomies.DetachType: %w", err)
	}
	if err := s.attach(ctx, id, category); err != nil {
		return entity.Doc{}, err
	}

	doc.Category = nil
	if len(category) > 0 {
		doc.Category = &category[0]
	}
	return doc, nil
}

// resolveUploadTags applies the default tag to an upload that named none, so a
// document is never left unlabelled just because the caller did not think about
// tags. Naming tags explicitly means exactly those — the default is a fallback,
// not an addition — and clearing them through SetTags leaves them cleared.
//
// A missing default tag does not fail the upload. Someone deleting it is a
// change of mind about the vocabulary, not a reason to stop accepting
// documents.
func (s *service) resolveUploadTags(ctx context.Context, paths []string) ([]entity.Taxonomy, error) {
	if len(paths) > 0 {
		return s.taxonomies.Resolve(ctx, entity.TaxonomyTypeTag, paths)
	}

	tags, err := s.taxonomies.Resolve(ctx, entity.TaxonomyTypeTag, []string{taxsvc.DefaultTagPath})
	if err != nil {
		if errors.Is(err, entity.ErrTaxonomyNotFound) {
			slog.WarnContext(ctx, "default tag is missing; storing the document untagged",
				"tag", taxsvc.DefaultTagPath)
			return nil, nil
		}
		return nil, err
	}
	return tags, nil
}

// resolveUploadCategory files an upload when it names a category. Unlike tags
// there is no fallback: an unfiled document is a normal state, and inventing a
// home for it would be a guess.
func (s *service) resolveUploadCategory(ctx context.Context, path string) (*entity.Taxonomy, error) {
	if taxsvc.NormalizePath(path) == "" {
		return nil, nil
	}

	found, err := s.taxonomies.Resolve(ctx, entity.TaxonomyTypeCategory, []string{path})
	if err != nil {
		return nil, err
	}
	return &found[0], nil
}

func (s *service) attach(ctx context.Context, docID string, entries []entity.Taxonomy) error {
	if len(entries) == 0 {
		return nil
	}

	if err := s.taxEdges.Attach(ctx, docID, entries); err != nil {
		return fmt.Errorf("taxonomies.Attach: %w", err)
	}
	return nil
}

// hydrate fills in the classification of documents already read. It is a second
// query rather than a join so the doc listing keeps its keyset ordering intact.
func (s *service) hydrate(ctx context.Context, docs []entity.Doc) error {
	if len(docs) == 0 {
		return nil
	}

	ids := make([]string, 0, len(docs))
	for _, doc := range docs {
		ids = append(ids, doc.ID)
	}

	byDoc, err := s.taxEdges.ForDocs(ctx, ids)
	if err != nil {
		return fmt.Errorf("taxonomies.ForDocs: %w", err)
	}

	for i := range docs {
		found := byDoc[docs[i].ID]
		docs[i].Tags = found.Tags
		docs[i].Category = found.Category
	}
	return nil
}

func (s *service) GetByID(ctx context.Context, id string) (entity.Doc, error) {
	doc, err := s.docs.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return entity.Doc{}, err
		}
		return entity.Doc{}, fmt.Errorf("docs.GetByID: %w", err)
	}

	// hydrate writes into the slice, so read the document back out of it.
	one := []entity.Doc{doc}
	if err := s.hydrate(ctx, one); err != nil {
		return entity.Doc{}, err
	}
	return one[0], nil
}

func (s *service) ListOffset(ctx context.Context, filter docrepo.ListFilter, page paginate.Offset) (ListResult, error) {
	page.Normalize()

	docs, total, err := s.docs.ListOffset(ctx, filter, page)
	if err != nil {
		return ListResult{}, fmt.Errorf("docs.ListOffset: %w", err)
	}

	if err := s.hydrate(ctx, docs); err != nil {
		return ListResult{}, err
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

	if err := s.hydrate(ctx, docs); err != nil {
		return CursorResult{}, err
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
