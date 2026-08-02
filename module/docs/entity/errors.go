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
)
