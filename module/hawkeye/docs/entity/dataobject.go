package entity

import "time"

// ParseState tracks where a document sits in the parsing lifecycle.
type ParseState string

const (
	ParseStateIdle ParseState = "IDLE"
	// ParseStateQueued is a document that has been asked for but not yet
	// picked up. It exists so the queue survives this process: an in-memory
	// channel loses its contents on a restart or a full queue, and a row in
	// QUEUED is what an idle triage runner falls back to reading.
	ParseStateQueued   ParseState = "QUEUED"
	ParseStateParsing  ParseState = "PARSING"
	ParseStateFinished ParseState = "FINISHED"
)

// Doc is an uploaded document.
type Doc struct {
	ID       string
	Filename string // original filename as uploaded, never changes
	Name     string // display name, updatable, used for listing and search
	Ext      string
	MimeType string // as declared by the client; ext is derived, neither is trusted alone
	Hashed   string // sha256 of the content, unique among live docs

	ObjectKey string // where the bytes live in object storage
	SizeBytes int64

	// Tags and Category are resolved from the taxonomy table on every read,
	// never copied onto the doc row — the vocabulary has one source of truth.
	// Category is nil for a document that has not been filed.
	Tags     []Taxonomy
	Category *Taxonomy

	ParseState   ParseState
	ParseAttempt int
	ParseError   string // terminal reason for the last failure, empty otherwise

	TotalPage            int
	PageParsed           int
	PageParsedPercentage float64
	// OCRPageCount is the triage verdict summed: how many pages needed OCR.
	// It is what explains a run's duration after the fact.
	OCRPageCount int

	ParseStartedAt  *time.Time
	ParseFinishedAt *time.Time

	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt *time.Time
}

// ParseDuration is the wall clock of the last completed run. Derived rather
// than stored, so it can never disagree with the timestamps.
func (d Doc) ParseDuration() time.Duration {
	if d.ParseStartedAt == nil || d.ParseFinishedAt == nil {
		return 0
	}
	return d.ParseFinishedAt.Sub(*d.ParseStartedAt)
}

// TaxonomyType discriminates the one vocabulary table. The two kinds differ in
// how they are used, not in what they are: a tag is a flat label a document may
// carry many of, a category is where a document is filed and it has at most
// one. That cardinality is enforced by a partial unique index, not here.
type TaxonomyType string

const (
	TaxonomyTypeTag      TaxonomyType = "tag"
	TaxonomyTypeCategory TaxonomyType = "category"
)

// Valid reports whether t is a type this service recognises.
func (t TaxonomyType) Valid() bool {
	return t == TaxonomyTypeTag || t == TaxonomyTypeCategory
}

// Visibility gates who is shown a taxonomy entry. It describes the entry, not
// the documents wearing it: a hidden entry never hides a document.
type Visibility string

const (
	VisibilityPublic Visibility = "PUBLIC"
	VisibilityHidden Visibility = "HIDDEN"
)

// Valid reports whether v is a visibility this service recognises.
func (v Visibility) Valid() bool {
	return v == VisibilityPublic || v == VisibilityHidden
}

// Taxonomy is one entry in the classification vocabulary. Documents reference
// these rows rather than copying them, so a rename reaches every document that
// carries the entry.
//
// Slug is a single path segment; Path is the chain of slugs from the root and is
// what callers address an entry by. Both are stored because Path answers subtree
// queries with a prefix match, which ParentID alone cannot do without recursion.
type Taxonomy struct {
	ID       string
	Type     TaxonomyType
	Name     string
	Slug     string
	Path     string
	ParentID *string

	Visibility Visibility

	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt *time.Time
}
