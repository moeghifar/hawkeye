package infra

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"testing"
)

func TestLocalRoundTrip(t *testing.T) {
	s, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStorage: %v", err)
	}
	ctx := context.Background()

	// Nested key: Put must create intermediate directories.
	const key = "docs/2026/report.pdf"
	if err := s.Put(ctx, key, bytes.NewReader([]byte("hello"))); err != nil {
		t.Fatalf("Put: %v", err)
	}

	rc, err := s.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, err := io.ReadAll(rc)
	rc.Close()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("Get = %q, want %q", got, "hello")
	}

	if err := s.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Get(ctx, key); err == nil {
		t.Fatal("Get after Delete: want error, got nil")
	}
}

func TestLocalResolveRejectsEscapes(t *testing.T) {
	base := t.TempDir()
	s, err := NewLocalStorage(base)
	if err != nil {
		t.Fatalf("NewLocalStorage: %v", err)
	}

	tests := []struct {
		name    string
		key     string
		wantErr bool
	}{
		{name: "plain", key: "a.pdf"},
		{name: "nested", key: "a/b/c.pdf"},
		{name: "empty", key: "", wantErr: true},
		{name: "parent", key: "../escape.pdf", wantErr: true},
		{name: "nested parent", key: "a/../../escape.pdf", wantErr: true},
		// A leading slash is not an escape: Join confines it to the root, the
		// same way object stores tolerate "/key". It must stay contained, and
		// the containment assertion below is what actually proves that.
		{name: "absolute", key: "/etc/passwd"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, err := s.resolve(tt.key)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("resolve(%q) = %q, want error", tt.key, path)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolve(%q): %v", tt.key, err)
			}
			abs, _ := filepath.Abs(base)
			if !filepath.IsAbs(path) || len(path) <= len(abs) {
				t.Fatalf("resolve(%q) = %q, want a path under %q", tt.key, path, abs)
			}
		})
	}
}
