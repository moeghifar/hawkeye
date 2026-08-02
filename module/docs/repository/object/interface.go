package object

import (
	"context"
	"io"
)

// ObjectRepository is the document-bytes side of persistence, kept in the
// repository layer so services never reach into infra directly.
type ObjectRepository interface {
	Put(ctx context.Context, key string, r io.Reader) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}
