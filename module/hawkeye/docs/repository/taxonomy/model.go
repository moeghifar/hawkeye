package taxonomy

import (
	"time"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

// Model is the taxonomies row. Keeping the mapping here leaves entity
// dependency-free.
type Model struct {
	ID       string  `bun:"id"`
	Type     string  `bun:"type"`
	Name     string  `bun:"name"`
	Slug     string  `bun:"slug"`
	Path     string  `bun:"path"`
	ParentID *string `bun:"parent_id"`

	Visibility string `bun:"visibility"`

	CreatedAt time.Time  `bun:"created_at"`
	UpdatedAt time.Time  `bun:"updated_at"`
	DeletedAt *time.Time `bun:"deleted_at"`
}

func (m Model) ToEntity() entity.Taxonomy {
	return entity.Taxonomy{
		ID:         m.ID,
		Type:       entity.TaxonomyType(m.Type),
		Name:       m.Name,
		Slug:       m.Slug,
		Path:       m.Path,
		ParentID:   m.ParentID,
		Visibility: entity.Visibility(m.Visibility),
		CreatedAt:  m.CreatedAt,
		UpdatedAt:  m.UpdatedAt,
		DeletedAt:  m.DeletedAt,
	}
}

func FromEntity(in entity.Taxonomy) Model {
	return Model{
		ID:         in.ID,
		Type:       string(in.Type),
		Name:       in.Name,
		Slug:       in.Slug,
		Path:       in.Path,
		ParentID:   in.ParentID,
		Visibility: string(in.Visibility),
		CreatedAt:  in.CreatedAt,
		UpdatedAt:  in.UpdatedAt,
		DeletedAt:  in.DeletedAt,
	}
}

// docTaxonomyModel carries an entry alongside the document it is attached to, so
// one query can resolve a whole page of documents.
type docTaxonomyModel struct {
	Model
	DocumentID string `bun:"document_id"`
}
