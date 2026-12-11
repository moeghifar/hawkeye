package taxonomy

import (
	"context"
	"errors"
	"fmt"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	taxrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/taxonomy"
	taxsvc "github.com/moeghifar/hawkeye/module/hawkeye/docs/service/taxonomy"
)

type useCase struct {
	taxonomy taxsvc.TaxonomyService
}

func Init(svc taxsvc.TaxonomyService) *useCase {
	return &useCase{taxonomy: svc}
}

func (uc *useCase) Create(ctx context.Context, in taxsvc.CreateInput) (entity.Taxonomy, error) {
	entry, err := uc.taxonomy.Create(ctx, in)
	if err != nil {
		if isDomainError(err) {
			return entity.Taxonomy{}, err
		}
		return entity.Taxonomy{}, fmt.Errorf("taxonomy.Create: %w", err)
	}
	return entry, nil
}

func (uc *useCase) GetByID(ctx context.Context, id string) (entity.Taxonomy, error) {
	entry, err := uc.taxonomy.GetByID(ctx, id)
	if err != nil {
		if isDomainError(err) {
			return entity.Taxonomy{}, err
		}
		return entity.Taxonomy{}, fmt.Errorf("taxonomy.GetByID: %w", err)
	}
	return entry, nil
}

func (uc *useCase) List(ctx context.Context, filter taxrepo.ListFilter) ([]entity.Taxonomy, error) {
	entries, err := uc.taxonomy.List(ctx, filter)
	if err != nil {
		if isDomainError(err) {
			return nil, err
		}
		return nil, fmt.Errorf("taxonomy.List: %w", err)
	}
	return entries, nil
}

func (uc *useCase) Update(ctx context.Context, id string, in taxsvc.UpdateInput) (entity.Taxonomy, error) {
	entry, err := uc.taxonomy.Update(ctx, id, in)
	if err != nil {
		if isDomainError(err) {
			return entity.Taxonomy{}, err
		}
		return entity.Taxonomy{}, fmt.Errorf("taxonomy.Update: %w", err)
	}
	return entry, nil
}

func (uc *useCase) Delete(ctx context.Context, id string) error {
	if err := uc.taxonomy.Delete(ctx, id); err != nil {
		if isDomainError(err) {
			return err
		}
		return fmt.Errorf("taxonomy.Delete: %w", err)
	}
	return nil
}

func isDomainError(err error) bool {
	switch {
	case errors.Is(err, entity.ErrTaxonomyNotFound),
		errors.Is(err, entity.ErrTaxonomyDuplicate),
		errors.Is(err, entity.ErrTaxonomyHasChildren),
		errors.Is(err, entity.ErrInvalidTaxonomyType),
		errors.Is(err, entity.ErrInvalidVisibility),
		errors.Is(err, entity.ErrInvalidSlug):
		return true
	default:
		return false
	}
}
