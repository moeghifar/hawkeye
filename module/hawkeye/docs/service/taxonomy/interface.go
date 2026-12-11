package taxonomy

import (
	"context"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	taxrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/taxonomy"
)

// CreateInput is a new taxonomy entry. Slug defaults to the name, Parent is the
// path of the entry above it — empty means a root — and Visibility defaults to
// PUBLIC.
type CreateInput struct {
	Type       string
	Name       string
	Slug       string
	Parent     string
	Visibility string
}

// UpdateInput changes an entry in place. Empty fields are left as they are, so a
// caller can flip visibility without restating the name. Reparenting is not
// offered: moving a subtree is a different operation from renaming a node, and
// nothing needs it yet.
type UpdateInput struct {
	Name       string
	Slug       string
	Visibility string
}

type TaxonomyService interface {
	Create(ctx context.Context, in CreateInput) (entity.Taxonomy, error)
	GetByID(ctx context.Context, id string) (entity.Taxonomy, error)
	List(ctx context.Context, filter taxrepo.ListFilter) ([]entity.Taxonomy, error)
	Update(ctx context.Context, id string, in UpdateInput) (entity.Taxonomy, error)
	Delete(ctx context.Context, id string) error

	// Resolve turns paths of one type into entries, failing if any is unknown.
	// It is what keeps the taxonomy table the only vocabulary.
	Resolve(ctx context.Context, taxonomyType entity.TaxonomyType, paths []string) ([]entity.Taxonomy, error)
}
