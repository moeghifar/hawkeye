// Package taxonomy owns the classification vocabulary: tags, categories, and
// the rule that a document may only wear an entry that exists here.
package taxonomy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	taxrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/taxonomy"
	"github.com/google/uuid"
)

// DefaultTagPath is the tag an upload gets when it names none. The row is seeded
// by the migration, so it exists from the first boot — the vocabulary being
// closed must not make tagging something a caller has to arrange first.
const DefaultTagPath = "default"

type service struct {
	taxonomies taxrepo.TaxonomyRepository
}

func Init(taxonomies taxrepo.TaxonomyRepository) *service {
	return &service{taxonomies: taxonomies}
}

func (s *service) Create(ctx context.Context, in CreateInput) (entity.Taxonomy, error) {
	taxonomyType, err := parseType(in.Type)
	if err != nil {
		return entity.Taxonomy{}, err
	}

	visibility, err := parseVisibility(in.Visibility, entity.VisibilityPublic)
	if err != nil {
		return entity.Taxonomy{}, err
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return entity.Taxonomy{}, fmt.Errorf("%w: name is empty", entity.ErrInvalidSlug)
	}

	slug, err := normalizeSlug(firstNonEmpty(in.Slug, name))
	if err != nil {
		return entity.Taxonomy{}, err
	}

	// The parent is addressed by path, like everything else a caller names, and
	// must be of the same type — a tag under a category is not a hierarchy,
	// it is a mistake.
	var parentID *string
	path := slug
	if parent := strings.Trim(strings.TrimSpace(in.Parent), "/"); parent != "" {
		found, err := s.Resolve(ctx, taxonomyType, []string{parent})
		if err != nil {
			return entity.Taxonomy{}, err
		}
		parentID = &found[0].ID
		path = found[0].Path + "/" + slug
	}

	id, err := uuid.NewV7()
	if err != nil {
		return entity.Taxonomy{}, fmt.Errorf("generate id: %w", err)
	}

	now := time.Now().UTC()
	entry := entity.Taxonomy{
		ID:         id.String(),
		Type:       taxonomyType,
		Name:       name,
		Slug:       slug,
		Path:       path,
		ParentID:   parentID,
		Visibility: visibility,
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	if err := s.taxonomies.Create(ctx, entry); err != nil {
		if errors.Is(err, entity.ErrTaxonomyDuplicate) {
			return entity.Taxonomy{}, err
		}
		return entity.Taxonomy{}, fmt.Errorf("taxonomies.Create: %w", err)
	}
	return entry, nil
}

func (s *service) GetByID(ctx context.Context, id string) (entity.Taxonomy, error) {
	entry, err := s.taxonomies.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, entity.ErrTaxonomyNotFound) {
			return entity.Taxonomy{}, err
		}
		return entity.Taxonomy{}, fmt.Errorf("taxonomies.GetByID: %w", err)
	}
	return entry, nil
}

func (s *service) List(ctx context.Context, filter taxrepo.ListFilter) ([]entity.Taxonomy, error) {
	if filter.Type != "" {
		if _, err := parseType(filter.Type); err != nil {
			return nil, err
		}
	}
	if filter.Visibility != "" {
		if _, err := parseVisibility(filter.Visibility, entity.VisibilityPublic); err != nil {
			return nil, err
		}
	}

	entries, err := s.taxonomies.List(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("taxonomies.List: %w", err)
	}
	return entries, nil
}

// Update renames an entry or changes its visibility. A new slug moves the node's
// path, and every path beneath it has to follow — the stored path is derived
// from the parent chain, and a stale one would silently drop a subtree out of
// its own listing.
func (s *service) Update(ctx context.Context, id string, in UpdateInput) (entity.Taxonomy, error) {
	current, err := s.GetByID(ctx, id)
	if err != nil {
		return entity.Taxonomy{}, err
	}
	oldPath := current.Path

	if name := strings.TrimSpace(in.Name); name != "" {
		current.Name = name
	}
	if in.Slug != "" {
		slug, err := normalizeSlug(in.Slug)
		if err != nil {
			return entity.Taxonomy{}, err
		}
		current.Slug = slug
		current.Path = replaceLastSegment(current.Path, slug)
	}
	if in.Visibility != "" {
		visibility, err := parseVisibility(in.Visibility, current.Visibility)
		if err != nil {
			return entity.Taxonomy{}, err
		}
		current.Visibility = visibility
	}
	current.UpdatedAt = time.Now().UTC()

	if err := s.taxonomies.Update(ctx, current); err != nil {
		if errors.Is(err, entity.ErrTaxonomyDuplicate) || errors.Is(err, entity.ErrTaxonomyNotFound) {
			return entity.Taxonomy{}, err
		}
		return entity.Taxonomy{}, fmt.Errorf("taxonomies.Update: %w", err)
	}

	if current.Path != oldPath {
		if err := s.taxonomies.RepathDescendants(ctx, oldPath, current.Path); err != nil {
			return entity.Taxonomy{}, fmt.Errorf("taxonomies.RepathDescendants: %w", err)
		}
	}
	return current, nil
}

// Delete retires a leaf. An entry with children is refused rather than orphaning
// them: their parent_id would point at a deleted row and their paths would
// describe a tree that no longer exists.
func (s *service) Delete(ctx context.Context, id string) error {
	hasChildren, err := s.taxonomies.HasChildren(ctx, id)
	if err != nil {
		return fmt.Errorf("taxonomies.HasChildren: %w", err)
	}
	if hasChildren {
		return entity.ErrTaxonomyHasChildren
	}

	if err := s.taxonomies.SoftDelete(ctx, id); err != nil {
		if errors.Is(err, entity.ErrTaxonomyNotFound) {
			return err
		}
		return fmt.Errorf("taxonomies.SoftDelete: %w", err)
	}
	return nil
}

// Resolve maps paths to entries and rejects the whole set if any is unknown.
// Partial classification would silently drop a label the caller believed it
// applied.
func (s *service) Resolve(ctx context.Context, taxonomyType entity.TaxonomyType, paths []string) ([]entity.Taxonomy, error) {
	wanted := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		path := NormalizePath(raw)
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		wanted = append(wanted, path)
	}

	if len(wanted) == 0 {
		return nil, nil
	}

	found, err := s.taxonomies.ByPaths(ctx, string(taxonomyType), wanted)
	if err != nil {
		return nil, fmt.Errorf("taxonomies.ByPaths: %w", err)
	}

	if len(found) != len(wanted) {
		known := make(map[string]bool, len(found))
		for _, entry := range found {
			known[entry.Path] = true
		}

		missing := make([]string, 0, len(wanted)-len(found))
		for _, path := range wanted {
			if !known[path] {
				missing = append(missing, path)
			}
		}
		return nil, fmt.Errorf("%w: %s %s", entity.ErrTaxonomyNotFound, taxonomyType, strings.Join(missing, ", "))
	}
	return found, nil
}

// NormalizePath is the one spelling rule for a path a caller names: trimmed,
// lowercased and without surrounding slashes, so "Kepegawaian/Mutasi" and
// "/kepegawaian/mutasi/" address the same entry.
func NormalizePath(path string) string {
	return strings.Trim(strings.ToLower(strings.TrimSpace(path)), "/")
}

// normalizeSlug enforces that a slug is one segment. A slug containing a slash
// would produce a path that disagrees with the parent chain that built it.
func normalizeSlug(raw string) (string, error) {
	slug := strings.ToLower(strings.TrimSpace(raw))
	slug = strings.ReplaceAll(slug, " ", "-")

	if slug == "" || strings.Contains(slug, "/") || slug == "." || slug == ".." {
		return "", fmt.Errorf("%w: %q", entity.ErrInvalidSlug, raw)
	}
	return slug, nil
}

func replaceLastSegment(path, slug string) string {
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		return path[:idx+1] + slug
	}
	return slug
}

func parseType(raw string) (entity.TaxonomyType, error) {
	taxonomyType := entity.TaxonomyType(strings.ToLower(strings.TrimSpace(raw)))
	if !taxonomyType.Valid() {
		return "", fmt.Errorf("%w: %q", entity.ErrInvalidTaxonomyType, raw)
	}
	return taxonomyType, nil
}

func parseVisibility(raw string, fallback entity.Visibility) (entity.Visibility, error) {
	if strings.TrimSpace(raw) == "" {
		return fallback, nil
	}

	visibility := entity.Visibility(strings.ToUpper(strings.TrimSpace(raw)))
	if !visibility.Valid() {
		return "", fmt.Errorf("%w: %q", entity.ErrInvalidVisibility, raw)
	}
	return visibility, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
