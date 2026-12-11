package entity

import "errors"

var (
	// ErrNotFound means no live doc matched.
	ErrNotFound = errors.New("doc not found")
	// ErrDuplicate means an identical document already exists.
	ErrDuplicate = errors.New("doc already exists")
	// ErrUnsupportedExt means the upload's extension is not allowed.
	ErrUnsupportedExt = errors.New("unsupported document extension")
	// ErrEmptyFile means the upload carried no bytes.
	ErrEmptyFile = errors.New("uploaded file is empty")
	// ErrInvalidDir means the configured storage directory is not a safe,
	// relative object-key prefix. It is a wiring-time failure — an upload
	// cannot name a directory — and it is about object storage, not about the
	// category taxonomy.
	ErrInvalidDir = errors.New("invalid storage directory")
)

var (
	// ErrTaxonomyNotFound means no live taxonomy entry matched.
	ErrTaxonomyNotFound = errors.New("taxonomy not found")
	// ErrTaxonomyDuplicate means a live entry of that type already holds the path.
	ErrTaxonomyDuplicate = errors.New("taxonomy already exists")
	// ErrInvalidTaxonomyType means the type was neither tag nor category.
	ErrInvalidTaxonomyType = errors.New("invalid taxonomy type")
	// ErrInvalidVisibility means the visibility was neither PUBLIC nor HIDDEN.
	ErrInvalidVisibility = errors.New("invalid visibility")
	// ErrInvalidSlug means a slug was empty or was not a single path segment.
	ErrInvalidSlug = errors.New("invalid slug")
	// ErrTaxonomyHasChildren means an entry cannot be removed while entries
	// below it still reference it.
	ErrTaxonomyHasChildren = errors.New("taxonomy has children")
)
