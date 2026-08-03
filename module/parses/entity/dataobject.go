package entity

import "time"

// Status tracks a single page's progress.
type Status string

const (
	StatusParsing  Status = "PARSING"
	StatusFinished Status = "FINISHED"
)

// Parse is one page of a document.
type Parse struct {
	ID     string
	DocsID string
	Page   int

	// RawImg is the object storage key of the rendered page image, not the
	// bytes: a page render is 100s of KB and rows are listed and paginated.
	RawImg string
	RawTxt string

	Status Status

	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt *time.Time
}
