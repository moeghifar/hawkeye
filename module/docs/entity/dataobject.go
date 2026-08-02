package entity

import "time"

// ParseState tracks where a document sits in the parsing lifecycle.
type ParseState string

const (
	ParseStateIdle     ParseState = "IDLE"
	ParseStateParsing  ParseState = "PARSING"
	ParseStateFinished ParseState = "FINISHED"
)

// Doc is an uploaded document.
type Doc struct {
	ID       string
	Filename string // original filename as uploaded, never changes
	Name     string // display name, updatable, used for listing and search
	Ext      string
	Hashed   string // sha256 of the content, unique among live docs

	ObjectKey string // where the bytes live in object storage
	SizeBytes int64

	ParseState           ParseState
	TotalPage            int
	PageParsed           int
	PageParsedPercentage float64

	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt *time.Time
}
