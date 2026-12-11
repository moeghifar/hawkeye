package doc

import (
	"fmt"
	"path"
	"strings"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

// Object keys are laid out so everything belonging to one document shares a
// prefix:
//
//	<dir>/docs-<doc-id>/original.<ext>   the uploaded file
//	<dir>/docs-<doc-id>/page-1.png       its rendered pages, written by parses
//
// <dir> separates environments sharing a bucket (dev, training, prod) and is
// part of the stored key, because a caller may choose it per upload. The page
// keys are derived from the document's key, so parses never needs to know the
// directory at all.
const (
	docDirPrefix = "docs-"
	originalName = "original"
)

// objectKey is where an uploaded document's bytes live.
func objectKey(dir, docID, ext string) string {
	return path.Join(dir, docDirPrefix+docID, originalName+"."+ext)
}

// sanitizeDir validates a caller-supplied directory. It must be a relative,
// forward-slash path of ordinary name segments: anything that could climb out
// of the bucket prefix, or that would produce a key with an empty segment, is
// rejected rather than silently rewritten.
func sanitizeDir(raw string) (string, error) {
	dir := strings.Trim(strings.TrimSpace(raw), "/")
	if dir == "" {
		return "", nil
	}

	for _, segment := range strings.Split(dir, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("%w: %q", entity.ErrInvalidDir, raw)
		}
		if strings.ContainsAny(segment, `\ `) {
			return "", fmt.Errorf("%w: %q", entity.ErrInvalidDir, raw)
		}
	}
	return dir, nil
}
