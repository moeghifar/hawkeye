package storage

import (
	"context"
	"io"
)

// Storage abstracts the object backend. One implementation per backend kind:
// local filesystem today, S3-compatible (GarageFS, MinIO, AWS S3, Alibaba OSS,
// GCS) next — they all speak the same three verbs.
//
// Keys are forward-slash separated and relative; the implementation decides how
// they map onto its own namespace.
type Storage interface {
	Put(ctx context.Context, key string, reader io.Reader) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}
