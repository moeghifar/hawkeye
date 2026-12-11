package doc

import (
	"errors"
	"testing"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

func TestObjectKeyLayout(t *testing.T) {
	got := objectKey("dev", "0199f3aa-7a1c-7000-8000-000000000001", "pdf")
	want := "dev/docs-0199f3aa-7a1c-7000-8000-000000000001/original.pdf"
	if got != want {
		t.Fatalf("object key: got %q, want %q", got, want)
	}

	// An empty dir must not produce a leading slash, which S3 would treat as an
	// unnamed first segment.
	if got := objectKey("", "doc-1", "pdf"); got != "docs-doc-1/original.pdf" {
		t.Fatalf("empty dir: got %q", got)
	}
}

// TestSanitizeDirRejectsEscapes is the whole point of validating dir: it is
// caller-supplied and becomes part of an object key.
func TestSanitizeDirRejectsEscapes(t *testing.T) {
	ok := map[string]string{
		"dev":           "dev",
		"/training/":    "training",
		"  prod  ":      "prod",
		"tenant-a/2026": "tenant-a/2026",
		"":              "",
	}
	for in, want := range ok {
		got, err := sanitizeDir(in)
		if err != nil {
			t.Fatalf("sanitizeDir(%q): unexpected error %v", in, err)
		}
		if got != want {
			t.Fatalf("sanitizeDir(%q): got %q, want %q", in, got, want)
		}
	}

	for _, in := range []string{"..", "dev/../prod", "dev//prod", "dev/./x", `dev\prod`, "my dir"} {
		if _, err := sanitizeDir(in); !errors.Is(err, entity.ErrInvalidDir) {
			t.Fatalf("sanitizeDir(%q): got %v, want ErrInvalidDir", in, err)
		}
	}
}
