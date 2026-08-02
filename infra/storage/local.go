package storage

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Local stores objects as files under BaseDir.
type Local struct {
	baseDir string
}

// NewLocal creates the base directory if it does not exist, so a fresh install
// works without manual setup. A path that cannot be created is a startup error,
// not something to discover on the first upload.
func NewLocal(baseDir string) (*Local, error) {
	if baseDir == "" {
		return nil, fmt.Errorf("storage.NewLocal: base dir is empty")
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("storage.NewLocal: %w", err)
	}
	return &Local{baseDir: baseDir}, nil
}

func (s *Local) Put(_ context.Context, key string, reader io.Reader) error {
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

func (s *Local) Get(_ context.Context, key string) (io.ReadCloser, error) {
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

func (s *Local) Delete(_ context.Context, key string) error {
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
func (s *Local) resolve(key string) (string, error) {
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
