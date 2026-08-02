package object

import (
	"context"
	"fmt"
	"io"

	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/infra/storage"
)

type Repository struct {
	storage storage.Storage
}

func Init(deps *infra.Dependencies) *Repository {
	return &Repository{storage: deps.Storage}
}

func (r *Repository) Put(ctx context.Context, key string, body io.Reader) error {
	if err := r.storage.Put(ctx, key, body); err != nil {
		return fmt.Errorf("storage.Put: %w", err)
	}
	return nil
}

func (r *Repository) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	rc, err := r.storage.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("storage.Get: %w", err)
	}
	return rc, nil
}

func (r *Repository) Delete(ctx context.Context, key string) error {
	if err := r.storage.Delete(ctx, key); err != nil {
		return fmt.Errorf("storage.Delete: %w", err)
	}
	return nil
}
