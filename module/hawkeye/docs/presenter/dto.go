package presenter

import (
	"time"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

// docResponse is the wire shape of a document. Kept separate from entity.Doc so
// the transport contract can evolve independently of the domain.
type docResponse struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Name     string `json:"name"`
	Ext      string `json:"ext"`
	MimeType string `json:"mime_type,omitempty"`
	Hashed   string `json:"hashed"`

	SizeBytes int64 `json:"size_bytes"`

	Tags     []taxonomyResponse `json:"tags"`
	Category *taxonomyResponse  `json:"category,omitempty"`

	ParseState           string  `json:"parse_state"`
	TotalPage            int     `json:"total_page"`
	PageParsed           int     `json:"page_parsed"`
	PageParsedPercentage float64 `json:"page_parsed_percentage"`
	OCRPageCount         int     `json:"ocr_page_count"`

	ParseAttempt    int        `json:"parse_attempt"`
	ParseError      string     `json:"parse_error,omitempty"`
	ParseStartedAt  *time.Time `json:"parse_started_at,omitempty"`
	ParseFinishedAt *time.Time `json:"parse_finished_at,omitempty"`
	ParseDurationMS int64      `json:"parse_duration_ms,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toDocResponse(in entity.Doc) docResponse {
	return docResponse{
		ID:                   in.ID,
		Filename:             in.Filename,
		Name:                 in.Name,
		Ext:                  in.Ext,
		MimeType:             in.MimeType,
		Hashed:               in.Hashed,
		SizeBytes:            in.SizeBytes,
		Tags:                 toTaxonomyResponses(in.Tags),
		Category:             toCategoryResponse(in.Category),
		ParseState:           string(in.ParseState),
		TotalPage:            in.TotalPage,
		PageParsed:           in.PageParsed,
		PageParsedPercentage: in.PageParsedPercentage,
		OCRPageCount:         in.OCRPageCount,
		ParseAttempt:         in.ParseAttempt,
		ParseError:           in.ParseError,
		ParseStartedAt:       in.ParseStartedAt,
		ParseFinishedAt:      in.ParseFinishedAt,
		ParseDurationMS:      in.ParseDuration().Milliseconds(),
		CreatedAt:            in.CreatedAt,
		UpdatedAt:            in.UpdatedAt,
	}
}

// docDetailResponse is a document plus what its stored pages actually add up
// to. Only the detail endpoint carries it: the counts are one aggregate per
// document, which a list would pay per row.
//
// The parsed numbers here replace the row's own — page_parsed on the row counts
// writes, so a re-queued page or a batch outliving a failed run pushes it past
// total_page. These are counted rows, and neither percentage can exceed 100.
type docDetailResponse struct {
	docResponse

	// PageScreenshot trails PageParsed by design: renders are produced by
	// their own pool after a page is stored, and a document reaches FINISHED
	// without waiting for them. 100% parsed with fewer screenshots is a
	// document still rendering.
	PageScreenshot           int     `json:"page_screenshot"`
	PageScreenshotPercentage float64 `json:"page_screenshot_percentage"`

	// OCRPageParsed is how many stored pages went through OCR. The
	// ocr_page_count above it is the triage plan, decided before any page was
	// parsed; a partially failed run is what makes the two differ.
	OCRPageParsed int `json:"ocr_page_parsed"`
}

func toDocDetailResponse(in entity.Doc, stats PageStats) docDetailResponse {
	res := docDetailResponse{
		docResponse:              toDocResponse(in),
		PageScreenshot:           stats.Screenshot,
		PageScreenshotPercentage: percentOf(stats.Screenshot, in.TotalPage),
		OCRPageParsed:            stats.OCR,
	}
	res.PageParsed = stats.Parsed
	res.PageParsedPercentage = percentOf(stats.Parsed, in.TotalPage)
	return res
}

// percentOf is a completeness percentage, capped at 100.
//
// The counts are of stored rows and the total is the triage walk's, so the two
// come from different moments: while triage is still walking, total_page is 0
// and pages are already being stored, and a total revised down leaves rows
// behind that no longer belong to it. Neither is worth reporting as 140%.
func percentOf(count, total int) float64 {
	if total <= 0 {
		return 0
	}
	return min(float64(count)*100.0/float64(total), 100)
}

// uploadResponse is a document plus, when `auto_parse` was asked for, what
// happened to the parse. The document is embedded rather than nested, so a
// caller that ignores `parse` reads exactly the same shape as every other
// document response.
type uploadResponse struct {
	docResponse
	Parse *parseOutcome `json:"parse,omitempty"`
}

// parseOutcome says whether the upload's parse was queued, and why not when it
// was not. Reasons come from the parses module verbatim — queue_full,
// already_parsing, not_found — plus the two this layer decides: not_idle for a
// document that is already parsed or parsing, and parse_unavailable when the
// host wired no starter.
type parseOutcome struct {
	Accepted bool   `json:"accepted"`
	Reason   string `json:"reason,omitempty"`
}

func toDocResponses(in []entity.Doc) []docResponse {
	out := make([]docResponse, 0, len(in))
	for _, d := range in {
		out = append(out, toDocResponse(d))
	}
	return out
}

// offsetMeta accompanies limit/offset listings.
type offsetMeta struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
	Total  int `json:"total"`
}

// cursorMeta accompanies keyset listings. NextCursor is empty on the last page.
type cursorMeta struct {
	Limit      int    `json:"limit"`
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
}

type listResponse struct {
	Data []docResponse `json:"data"`
	Meta any           `json:"meta"`
}

// taxonomyRequest is the write shape of a taxonomy entry. On create, `type` is
// required and visibility defaults to PUBLIC; on update, an omitted field is
// left unchanged and `type` and `parent` are ignored — moving a subtree is a
// different operation from renaming a node.
type taxonomyRequest struct {
	Type       string `json:"type"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	Parent     string `json:"parent"`
	Visibility string `json:"visibility"`
}

type taxonomyResponse struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Name       string    `json:"name"`
	Slug       string    `json:"slug"`
	Path       string    `json:"path"`
	ParentID   *string   `json:"parent_id,omitempty"`
	Visibility string    `json:"visibility"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func toTaxonomyResponse(in entity.Taxonomy) taxonomyResponse {
	return taxonomyResponse{
		ID:         in.ID,
		Type:       string(in.Type),
		Name:       in.Name,
		Slug:       in.Slug,
		Path:       in.Path,
		ParentID:   in.ParentID,
		Visibility: string(in.Visibility),
		CreatedAt:  in.CreatedAt,
		UpdatedAt:  in.UpdatedAt,
	}
}

func toTaxonomyResponses(in []entity.Taxonomy) []taxonomyResponse {
	out := make([]taxonomyResponse, 0, len(in))
	for _, t := range in {
		out = append(out, toTaxonomyResponse(t))
	}
	return out
}

type taxonomyListResponse struct {
	Data []taxonomyResponse `json:"data"`
}

// setTagsRequest replaces a document's tags with exactly this set.
type setTagsRequest struct {
	Tags []string `json:"tags"`
}

// setCategoryRequest files a document, or unfiles it when the path is empty.
type setCategoryRequest struct {
	Category string `json:"category"`
}

// toCategoryResponse keeps the nil-ness: an unfiled document reports no
// category at all rather than an empty object.
func toCategoryResponse(in *entity.Taxonomy) *taxonomyResponse {
	if in == nil {
		return nil
	}
	out := toTaxonomyResponse(*in)
	return &out
}
