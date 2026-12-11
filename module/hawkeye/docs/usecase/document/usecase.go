package document

import (
	"context"
	"errors"
	"fmt"

	"github.com/moeghifar/hawkeye/lib/paginate"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	docrepo "github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/doc"
	docsvc "github.com/moeghifar/hawkeye/module/hawkeye/docs/service/doc"
)

type useCase struct {
	doc docsvc.DocService
}

func Init(svc docsvc.DocService) *useCase {
	return &useCase{doc: svc}
}

func (uc *useCase) Upload(ctx context.Context, in docsvc.UploadInput) (entity.Doc, error) {
	doc, err := uc.doc.Upload(ctx, in)
	if err != nil {
		// Sentinels pass through untouched so presenters can map them to
		// status codes; only unexpected failures get wrapped.
		if isDomainError(err) {
			return doc, err
		}
		return entity.Doc{}, fmt.Errorf("doc.Upload: %w", err)
	}
	return doc, nil
}

func (uc *useCase) GetByID(ctx context.Context, id string) (entity.Doc, error) {
	doc, err := uc.doc.GetByID(ctx, id)
	if err != nil {
		if isDomainError(err) {
			return entity.Doc{}, err
		}
		return entity.Doc{}, fmt.Errorf("doc.GetByID: %w", err)
	}
	return doc, nil
}

func (uc *useCase) ListOffset(ctx context.Context, filter docrepo.ListFilter, page paginate.Offset) (docsvc.ListResult, error) {
	res, err := uc.doc.ListOffset(ctx, filter, page)
	if err != nil {
		return docsvc.ListResult{}, fmt.Errorf("doc.ListOffset: %w", err)
	}
	return res, nil
}

func (uc *useCase) ListCursor(ctx context.Context, page paginate.Cursor) (docsvc.CursorResult, error) {
	res, err := uc.doc.ListCursor(ctx, page)
	if err != nil {
		return docsvc.CursorResult{}, fmt.Errorf("doc.ListCursor: %w", err)
	}
	return res, nil
}

func (uc *useCase) Delete(ctx context.Context, id string) error {
	if err := uc.doc.Delete(ctx, id); err != nil {
		if isDomainError(err) {
			return err
		}
		return fmt.Errorf("doc.Delete: %w", err)
	}
	return nil
}

func isDomainError(err error) bool {
	switch {
	case errors.Is(err, entity.ErrNotFound),
		errors.Is(err, entity.ErrDuplicate),
		errors.Is(err, entity.ErrUnsupportedExt),
		errors.Is(err, entity.ErrEmptyFile),
		errors.Is(err, entity.ErrTaxonomyNotFound),
		errors.Is(err, entity.ErrTaxonomyDuplicate):
		return true
	default:
		return false
	}
}

func (uc *useCase) SetTags(ctx context.Context, id string, paths []string) (entity.Doc, error) {
	doc, err := uc.doc.SetTags(ctx, id, paths)
	if err != nil {
		if isDomainError(err) {
			return entity.Doc{}, err
		}
		return entity.Doc{}, fmt.Errorf("doc.SetTags: %w", err)
	}
	return doc, nil
}

func (uc *useCase) SetCategory(ctx context.Context, id, path string) (entity.Doc, error) {
	doc, err := uc.doc.SetCategory(ctx, id, path)
	if err != nil {
		if isDomainError(err) {
			return entity.Doc{}, err
		}
		return entity.Doc{}, fmt.Errorf("doc.SetCategory: %w", err)
	}
	return doc, nil
}
