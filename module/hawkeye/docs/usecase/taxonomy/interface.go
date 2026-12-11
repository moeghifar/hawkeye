package taxonomy

import (
	"context"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	taxrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/taxonomy"
	taxsvc "github.com/moeghifar/hawkeye/module/hawkeye/docs/service/taxonomy"
)

// TaxonomyUsecase is the published contract of the classification vocabulary.
type TaxonomyUsecase interface {
	Create(ctx context.Context, in taxsvc.CreateInput) (entity.Taxonomy, error)
	GetByID(ctx context.Context, id string) (entity.Taxonomy, error)
	List(ctx context.Context, filter taxrepo.ListFilter) ([]entity.Taxonomy, error)
	Update(ctx context.Context, id string, in taxsvc.UpdateInput) (entity.Taxonomy, error)
	Delete(ctx context.Context, id string) error
}
