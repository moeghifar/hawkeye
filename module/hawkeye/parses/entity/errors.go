package entity

import "errors"

var (
	// ErrNotFound means no live parse row matched.
	ErrNotFound = errors.New("parse not found")
	// ErrDocNotFound means the document a parse was requested for is unknown.
	ErrDocNotFound = errors.New("document not found")
)
