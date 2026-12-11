// storage.go is the object store every module writes bytes to. Documents and
// page renders live here; Postgres only carries the key.
//
// Two backends behind one interface: a local directory for a laptop, and an
// S3-compatible bucket for everything else — one implementation covers GarageFS,
// MinIO, AWS S3, Alibaba OSS and GCS, which differ only in endpoint, region and
// whether the bucket goes in the host or the path.
package infra

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/moeghifar/hawkeye/config"
)

// storageCheckTimeout bounds the start-up reachability probe: a store that has
// not answered by then is not one the process should boot against.
const storageCheckTimeout = 10 * time.Second

// errNotExist is what every backend returns for a missing object, so callers
// can tell "gone" from "broken" without knowing which backend is configured.
// The local backend gets it for free from the os package.
var errNotExist = os.ErrNotExist

// Storage abstracts the object backend. Keys are forward-slash separated and
// relative; the implementation decides how they map onto its own namespace.
type Storage interface {
	Put(ctx context.Context, key string, reader io.Reader) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
	// Check reports whether the configured target is actually reachable and
	// writable-to. Constructing a client proves nothing — credentials, region,
	// addressing style and bucket name are all only tested by a real call — so
	// this is what the boot log's claim of a working store rests on.
	Check(ctx context.Context) error
}

// setupStorage picks the backend from SASN_STORAGE_TYPE and proves it answers
// before anything claims to be connected.
func setupStorage(ctx context.Context, c config.Storage) (Storage, error) {
	switch strings.ToLower(c.Type) {
	case "local":
		store, err := NewLocalStorage(c.LocalPath)
		if err != nil {
			return nil, err
		}
		if err := store.Check(ctx); err != nil {
			return nil, err
		}
		slog.InfoContext(ctx, "object storage connected", "type", "local", "path", c.LocalPath)
		return store, nil
	case "s3":
		store, err := NewS3Storage(ctx, S3Options{
			Bucket:       c.S3.Bucket,
			Endpoint:     c.S3.Endpoint,
			Region:       c.S3.Region,
			AccessKey:    c.S3.AccessKey,
			SecretKey:    c.S3.SecretKey,
			UsePathStyle: c.S3.PathStyle,
		})
		if err != nil {
			return nil, err
		}

		// One list before anything claims to be connected. Credentials, region,
		// addressing style and bucket name are only ever tested by a real call,
		// and a wrong one of those used to surface as a failed upload hours
		// later instead of a refused boot.
		if err := store.Check(ctx); err != nil {
			slog.ErrorContext(ctx, "object storage unreachable",
				"type", "s3", "bucket", c.S3.Bucket, "endpoint", c.S3.Endpoint,
				"region", c.S3.Region, "path_style", c.S3.PathStyle, "error", err)
			return nil, err
		}

		slog.InfoContext(ctx, "object storage connected",
			"type", "s3", "bucket", c.S3.Bucket, "endpoint", c.S3.Endpoint,
			"region", c.S3.Region, "path_style", c.S3.PathStyle)
		return store, nil
	default:
		return nil, fmt.Errorf("unsupported SASN_STORAGE_TYPE %q (want local or s3)", c.Type)
	}
}

// ─── local filesystem ────────────────────────────────────────────────────────

// LocalStorage stores objects as files under baseDir.
type LocalStorage struct {
	baseDir string
}

// NewLocalStorage creates the base directory if it does not exist, so a fresh
// install works without manual setup. A path that cannot be created is a
// startup error, not something to discover on the first upload.
func NewLocalStorage(baseDir string) (*LocalStorage, error) {
	if baseDir == "" {
		return nil, fmt.Errorf("storage.NewLocalStorage: base dir is empty")
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("storage.NewLocalStorage: %w", err)
	}
	return &LocalStorage{baseDir: baseDir}, nil
}

func (s *LocalStorage) Put(_ context.Context, key string, reader io.Reader) error {
	path, err := s.resolve(key)
	if err != nil {
		return fmt.Errorf("storage.Put: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("storage.Put: %w", err)
	}

	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("storage.Put: %w", err)
	}
	defer f.Close()

	if _, err := io.Copy(f, reader); err != nil {
		return fmt.Errorf("storage.Put: %w", err)
	}
	return nil
}

func (s *LocalStorage) Get(_ context.Context, key string) (io.ReadCloser, error) {
	path, err := s.resolve(key)
	if err != nil {
		return nil, fmt.Errorf("storage.Get: %w", err)
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("storage.Get: %w", err)
	}
	return f, nil
}

func (s *LocalStorage) Delete(_ context.Context, key string) error {
	path, err := s.resolve(key)
	if err != nil {
		return fmt.Errorf("storage.Delete: %w", err)
	}

	if err := os.Remove(path); err != nil {
		return fmt.Errorf("storage.Delete: %w", err)
	}
	return nil
}

// resolve maps a key onto a path inside baseDir, refusing anything that would
// escape it. Keys are generated internally today, but this is the one place a
// traversal could reach the filesystem, so it is checked here rather than
// trusted from every caller.
func (s *LocalStorage) resolve(key string) (string, error) {
	if key == "" {
		return "", fmt.Errorf("empty key")
	}

	base, err := filepath.Abs(s.baseDir)
	if err != nil {
		return "", err
	}

	path := filepath.Join(base, filepath.FromSlash(key))
	if path != base && !strings.HasPrefix(path, base+string(os.PathSeparator)) {
		return "", fmt.Errorf("key %q escapes the storage root", key)
	}
	return path, nil
}

// Check confirms the base directory is still there and still writable — the
// disk can disappear between boot and the first upload just as a bucket can.
func (s *LocalStorage) Check(_ context.Context) error {
	info, err := os.Stat(s.baseDir)
	if err != nil {
		return fmt.Errorf("storage.Check: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("storage.Check: %s is not a directory", s.baseDir)
	}

	probe := filepath.Join(s.baseDir, ".hawkeye-write-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		return fmt.Errorf("storage.Check: %s is not writable: %w", s.baseDir, err)
	}
	return os.Remove(probe)
}

// ─── S3-compatible ───────────────────────────────────────────────────────────

// S3Options configures the S3-compatible backend.
type S3Options struct {
	Bucket string
	// Endpoint is a URL (http://host:3900) or a bare host:port. Empty means
	// real AWS, which is reached at s3.amazonaws.com over TLS.
	Endpoint string
	Region   string
	// AccessKey and SecretKey are optional: left empty, the IAM/environment
	// credential chain applies, which is what an AWS deployment wants.
	AccessKey string
	SecretKey string
	// UsePathStyle addresses buckets as endpoint/bucket/key rather than
	// bucket.endpoint/key. Required by Garage and MinIO, which have no
	// per-bucket DNS.
	UsePathStyle bool
}

// S3Storage stores objects in an S3-compatible bucket.
type S3Storage struct {
	client *minio.Client
	bucket string
}

// NewS3Storage builds the client. It does not verify the bucket exists — that
// is a deploy-time concern, and failing here would make hawkeye unable to boot
// while its storage is still being provisioned.
func NewS3Storage(_ context.Context, opt S3Options) (*S3Storage, error) {
	if opt.Bucket == "" {
		return nil, fmt.Errorf("storage.NewS3Storage: bucket is empty")
	}

	host, secure, err := parseS3Endpoint(opt.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("storage.NewS3Storage: %w", err)
	}

	// Static credentials when configured, otherwise the IAM chain — which is
	// how an instance role or an injected environment is picked up.
	creds := credentials.NewIAM("")
	if opt.AccessKey != "" || opt.SecretKey != "" {
		creds = credentials.NewStaticV4(opt.AccessKey, opt.SecretKey, "")
	}

	lookup := minio.BucketLookupAuto
	if opt.UsePathStyle {
		lookup = minio.BucketLookupPath
	}

	client, err := minio.New(host, &minio.Options{
		Creds:        creds,
		Secure:       secure,
		Region:       opt.Region,
		BucketLookup: lookup,
	})
	if err != nil {
		return nil, fmt.Errorf("storage.NewS3Storage: %w", err)
	}

	return &S3Storage{client: client, bucket: opt.Bucket}, nil
}

func (s *S3Storage) Put(ctx context.Context, key string, reader io.Reader) error {
	if key == "" {
		return fmt.Errorf("storage.Put: empty key")
	}

	// Size -1 streams the body in parts rather than buffering it to learn the
	// length — callers hand us an open file or a page render, not a []byte.
	if _, err := s.client.PutObject(ctx, s.bucket, key, reader, -1, minio.PutObjectOptions{}); err != nil {
		return fmt.Errorf("storage.Put: %w", err)
	}
	return nil
}

func (s *S3Storage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if key == "" {
		return nil, fmt.Errorf("storage.Get: empty key")
	}

	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("storage.Get: %w", err)
	}

	// GetObject is lazy — it does not talk to the server until the first read,
	// so a missing object would otherwise surface as a read error somewhere far
	// from here. Stat forces the round trip now.
	if _, err := obj.Stat(); err != nil {
		obj.Close()
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, fmt.Errorf("storage.Get: %w", errNotExist)
		}
		return nil, fmt.Errorf("storage.Get: %w", err)
	}
	return obj, nil
}

func (s *S3Storage) Delete(ctx context.Context, key string) error {
	if key == "" {
		return fmt.Errorf("storage.Delete: empty key")
	}

	if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("storage.Delete: %w", err)
	}
	return nil
}

// Check confirms the bucket answers for these credentials. It exercises
// credentials, region, addressing style and bucket name together — the four
// settings that are wrong often enough to be worth failing loudly about.
//
// It lists one object rather than calling BucketExists. A HEAD on the bucket
// needs a bucket-metadata permission (oss:GetBucketInfo on Alibaba OSS) that a
// properly scoped key is not granted, so BucketExists reports "Access Denied"
// for buckets the service can read and write perfectly well. Listing is the
// weakest call that still proves the whole configuration.
func (s *S3Storage) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, storageCheckTimeout)
	defer cancel()

	for obj := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{MaxKeys: 1}) {
		if obj.Err != nil {
			return fmt.Errorf("storage.Check: bucket %q: %w", s.bucket, obj.Err)
		}
		break
	}
	// An empty bucket yields no objects and no error, which is a pass: the
	// request itself was authorised and answered.
	return nil
}

// parseS3Endpoint accepts either a URL or a bare host:port, because both
// spellings show up in the wild: compose files write the URL, AWS docs write
// the host. minio-go wants the host alone plus a TLS flag.
func parseS3Endpoint(endpoint string) (host string, secure bool, err error) {
	if endpoint == "" {
		return "s3.amazonaws.com", true, nil
	}

	if !strings.Contains(endpoint, "://") {
		return endpoint, false, nil
	}

	u, err := url.Parse(endpoint)
	if err != nil {
		return "", false, fmt.Errorf("bad endpoint %q: %w", endpoint, err)
	}
	if u.Host == "" {
		return "", false, fmt.Errorf("bad endpoint %q: no host", endpoint)
	}
	return u.Host, u.Scheme == "https", nil
}
