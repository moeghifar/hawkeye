package entity

import "time"

// Parse is one page of a document, with the provenance of how it was extracted.
//
// There is no per-page status: a row exists only once its page has been parsed,
// so a status column could never say anything but "finished". The document's
// ParseState carries the lifecycle.
type Parse struct {
	ID         string
	DocumentID string
	Page       int

	// RawImg is the object storage key of the rendered page image, not the
	// bytes: a page render is 100s of KB and rows are listed and paginated.
	RawImg string
	RawTxt string
	// RawMd is the same page as markdown — headings, tables and lists survive
	// here where RawTxt flattens them. It is what anything reasoning over the
	// page should read; RawTxt stays the cheap thing to search and count.
	RawMd string

	// NeedsOCR and OCRReasons come from /is-complex, which runs for every
	// document. OCRReasons is liteparse's own explanation, stored as JSON.
	NeedsOCR   bool
	OCRReasons string

	// The rest of the /is-complex verdict. Only NeedsOCR changed how the page
	// was parsed; these explain the outcome afterwards. TextCoverage near zero
	// with FullPageImage is a scan OCR should have caught; IsGarbled is a
	// broken font encoding, which looks like a clean parse and is not one.
	// Without them the two are indistinguishable in the stored row.
	TextLength           int
	TextCoverage         float64
	HasSubstantialImages bool
	ImageBlockCount      int
	ImageCoverage        float64
	LargestImageCoverage float64
	FullPageImage        bool
	IsGarbled            bool
	PageArea             float64

	CharCount  int
	ImgBytes   int64
	ParseDPI   int
	DurationMS int64
	// ParseStartedAt and ParseFinishedAt are the wall clock of the batch that
	// produced this page. DurationMS is how long, these are when — which is
	// what makes throughput a query rather than a guess.
	ParseStartedAt  *time.Time
	ParseFinishedAt *time.Time

	// Geometry of the stored page image, in pixels at ParseDPI. Kept so a
	// bounding box read off the image later has something to be relative to.
	ImgWidth  int
	ImgHeight int
	ImgMime   string

	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt *time.Time
}

// PageStats is what a document's stored pages actually add up to, counted from
// the rows rather than accumulated as a counter.
//
// A counter incremented per batch says how many pages were written, which is
// not the same number: a page re-queued by a retried triage window is written
// twice, and a batch still in flight from a failed run writes again after a
// re-run has reseeded the count. Both push a "parsed" counter past the page
// count and the percentage past 100%. Counting rows cannot do that — the rows
// are keyed by (document, page), so the same page counts once however many
// times it was written.
type PageStats struct {
	// Parsed is pages with a stored row.
	Parsed int
	// Screenshot is pages whose render has landed. It trails Parsed: the
	// screenshot pool runs behind the parse pools and a document reaches
	// FINISHED without waiting for it.
	Screenshot int
	// OCR is pages that were routed through OCR, as the stored rows record it.
	// The document's own ocr_page_count is the triage plan, decided before any
	// page was parsed; this is the outcome.
	OCR int
}

// PageImage is the rendered half of a stored page: the object key and the
// geometry, addressed by (document, page). The screenshot pool produces it
// after the parse pool has stored the text, so it is a separate value rather
// than a partly-filled Parse — the fields it does not name belong to the
// other writer and must not be carried along stale.
type PageImage struct {
	DocumentID string
	Page       int

	RawImg    string
	ImgBytes  int64
	ImgWidth  int
	ImgHeight int
	ImgMime   string
}
