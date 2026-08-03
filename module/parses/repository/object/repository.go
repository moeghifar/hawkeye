// Package object is the page-image side of persistence, kept in the repository
// layer so services never reach into infra directly.
package object

import (
	"context"
	"fmt"
	"io"

	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/infra/storage"
)

type ObjectRepository interface {
	Put(ctx context.Context, key string, r io.Reader) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
}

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
