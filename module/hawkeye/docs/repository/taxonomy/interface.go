package taxonomy

import (
	"context"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

// ListFilter narrows a taxonomy listing. An empty Visibility returns every
// entry — callers that should not see hidden ones pass PUBLIC.
type ListFilter struct {
	Type       string
	Visibility string
	Name       string
	// Under limits the listing to the subtree below this path, the path itself
	// included. It is a prefix match, which is what the stored path is for.
	Under string
}

// DocTaxonomies is one document's classification: many tags, at most one
// category.
type DocTaxonomies struct {
	Tags     []entity.Taxonomy
	Category *entity.Taxonomy
}

type TaxonomyRepository interface {
	Create(ctx context.Context, in entity.Taxonomy) error
	GetByID(ctx context.Context, id string) (entity.Taxonomy, error)
	List(ctx context.Context, filter ListFilter) ([]entity.Taxonomy, error)
	// ByPaths resolves paths within one type. Paths with no live entry are
	// simply absent from the result, which is how unknown ones are detected.
	ByPaths(ctx context.Context, taxonomyType string, paths []string) ([]entity.Taxonomy, error)
	Update(ctx context.Context, in entity.Taxonomy) error
	// RepathDescendants rewrites the stored paths below a renamed entry. The
	// path is derived from parent_id, so it has to be maintained when a link in
	// the chain changes.
	RepathDescendants(ctx context.Context, oldPath, newPath string) error
	HasChildren(ctx context.Context, id string) (bool, error)
	SoftDelete(ctx context.Context, id string) error

	// Document edges.
	Attach(ctx context.Context, docsID string, entries []entity.Taxonomy) error
	DetachType(ctx context.Context, docsID, taxonomyType string) error
	// ForDocs returns the classification of several documents at once, keyed by
	// document id, so listing a page costs one extra query rather than one per
	// row.
	ForDocs(ctx context.Context, docsIDs []string) (map[string]DocTaxonomies, error)
}
