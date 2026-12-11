package presenter

import (
	"encoding/json"
	"time"

	docentity "github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
	parseuc "github.com/moeghifar/hawkeye/module/hawkeye/parses/usecase/parse"
)

// parseResponse is one page. The image is referenced, never inlined: a page
// render is 100s of KB and a list would be tens of megabytes.
type parseResponse struct {
	ID         string `json:"id"`
	DocumentID string `json:"docs_id"`
	Page       int    `json:"page"`
	RawTxt     string `json:"raw_txt"`
	// RawMd is the same page with its structure intact — headings, tables and
	// lists. Read this one; raw_txt is the flattened fallback.
	RawMd string `json:"raw_md"`

	// How this page was produced. NeedsOCR and OCRReasons come from
	// /is-complex, which runs for every document, so they are populated on
	// every page of every parse.
	NeedsOCR   bool            `json:"needs_ocr"`
	OCRReasons json.RawMessage `json:"ocr_reasons,omitempty"`
	CharCount  int             `json:"char_count"`
	ImgBytes   int64           `json:"img_bytes"`
	ParseDPI   int             `json:"parse_dpi"`
	DurationMS int64           `json:"duration_ms"`
	// The batch's wall clock. Every page of one batch shares it, which is what
	// makes pages-per-minute computable over a run.
	ParseStartedAt  *time.Time `json:"parse_started_at,omitempty"`
	ParseFinishedAt *time.Time `json:"parse_finished_at,omitempty"`

	// Complexity is the rest of the triage verdict — what makes a bad
	// extraction diagnosable rather than merely visible.
	Complexity complexityResponse `json:"complexity"`

	ImageURL    string `json:"image_url,omitempty"`
	ImageWidth  int    `json:"image_width,omitempty"`
	ImageHeight int    `json:"image_height,omitempty"`
	ImageMime   string `json:"image_mime,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// complexityResponse is liteparse's per-page measurement set, verbatim. Reading
// it: text_coverage near zero with full_page_image true is a scan; is_garbled
// true is a broken font encoding, which produces confident nonsense rather than
// no text at all. The two need opposite fixes.
type complexityResponse struct {
	TextLength           int     `json:"text_length"`
	TextCoverage         float64 `json:"text_coverage"`
	HasSubstantialImages bool    `json:"has_substantial_images"`
	ImageBlockCount      int     `json:"image_block_count"`
	ImageCoverage        float64 `json:"image_coverage"`
	LargestImageCoverage float64 `json:"largest_image_coverage"`
	FullPageImage        bool    `json:"full_page_image"`
	IsGarbled            bool    `json:"is_garbled"`
	PageArea             float64 `json:"page_area"`
}

func toParseResponse(in entity.Parse) parseResponse {
	res := parseResponse{
		ID:              in.ID,
		DocumentID:      in.DocumentID,
		Page:            in.Page,
		RawTxt:          in.RawTxt,
		RawMd:           in.RawMd,
		NeedsOCR:        in.NeedsOCR,
		OCRReasons:      json.RawMessage(in.OCRReasons),
		CharCount:       in.CharCount,
		ImgBytes:        in.ImgBytes,
		ParseDPI:        in.ParseDPI,
		DurationMS:      in.DurationMS,
		ParseStartedAt:  in.ParseStartedAt,
		ParseFinishedAt: in.ParseFinishedAt,
		Complexity: complexityResponse{
			TextLength:           in.TextLength,
			TextCoverage:         in.TextCoverage,
			HasSubstantialImages: in.HasSubstantialImages,
			ImageBlockCount:      in.ImageBlockCount,
			ImageCoverage:        in.ImageCoverage,
			LargestImageCoverage: in.LargestImageCoverage,
			FullPageImage:        in.FullPageImage,
			IsGarbled:            in.IsGarbled,
			PageArea:             in.PageArea,
		},
		CreatedAt: in.CreatedAt,
		UpdatedAt: in.UpdatedAt,
	}
	if in.RawImg != "" {
		// Addressed by row id rather than page number: the id cannot change
		// under a re-parse, so a URL handed out earlier stays valid.
		res.ImageURL = "/doc/" + in.DocumentID + "/page/id/" + in.ID + "/image"
		res.ImageWidth = in.ImgWidth
		res.ImageHeight = in.ImgHeight
		res.ImageMime = in.ImgMime
	}
	return res
}

func toParseResponses(in []entity.Parse) []parseResponse {
	out := make([]parseResponse, 0, len(in))
	for _, p := range in {
		out = append(out, toParseResponse(p))
	}
	return out
}

// startBatchRequest is the body of POST /parse. One field, named for what it
// holds: the documents to queue.
type startBatchRequest struct {
	DocID []string `json:"doc_id"`
}

// startResponse reports what happened to each requested document.
type startResponse struct {
	DocID      string `json:"doc_id"`
	Accepted   bool   `json:"accepted"`
	ParseState string `json:"parse_state,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func toStartResponses(in []parseuc.StartResult) ([]startResponse, int) {
	out := make([]startResponse, 0, len(in))
	accepted := 0

	for _, r := range in {
		res := startResponse{DocID: r.DocID, Accepted: r.Accepted, Reason: r.Reason}
		if r.Accepted {
			accepted++
			res.ParseState = string(docentity.ParseStateQueued)
		}
		out = append(out, res)
	}
	return out, accepted
}

// statusResponse is the progress summary a UI polls. The lifecycle comes off
// the docs row; every count is derived from the stored pages, so no percentage
// here can exceed 100.
type statusResponse struct {
	DocID                string  `json:"doc_id"`
	ParseState           string  `json:"parse_state,omitempty"`
	TotalPage            int     `json:"total_page"`
	PageParsed           int     `json:"page_parsed"`
	PageParsedPercentage float64 `json:"page_parsed_percentage"`

	// PageScreenshot trails PageParsed on purpose: renders are produced by
	// their own pool after a page is stored, and a document reaches FINISHED
	// without waiting for them. 100% parsed with fewer than 100% screenshots
	// is a document still rendering, not a broken one.
	PageScreenshot           int     `json:"page_screenshot"`
	PageScreenshotPercentage float64 `json:"page_screenshot_percentage"`

	// OCRPageCount is what makes a slow parse explicable: OCR pages run ~1.7
	// min each, plain pages return in milliseconds. It is the triage plan,
	// decided before any page is parsed; OCRPageParsed is how many of those
	// pages actually have a stored row, which is what a partially failed run
	// makes differ.
	OCRPageCount  int `json:"ocr_page_count"`
	OCRPageParsed int `json:"ocr_page_parsed"`

	ParseAttempt int `json:"parse_attempt"`

	ParseStartedAt  *time.Time `json:"parse_started_at,omitempty"`
	ParseFinishedAt *time.Time `json:"parse_finished_at,omitempty"`
	DurationMS      int64      `json:"duration_ms,omitempty"`

	UpdatedAt time.Time `json:"updated_at,omitzero"`
	// Error is the reason the last run stopped. IDLE with an error is a
	// failure; IDLE without one was never parsed.
	Error string `json:"error,omitempty"`
}

func toStatusResponse(in docentity.Doc, stats entity.PageStats) statusResponse {
	return statusResponse{
		DocID:                    in.ID,
		ParseState:               string(in.ParseState),
		TotalPage:                in.TotalPage,
		PageParsed:               stats.Parsed,
		PageParsedPercentage:     percentOf(stats.Parsed, in.TotalPage),
		PageScreenshot:           stats.Screenshot,
		PageScreenshotPercentage: percentOf(stats.Screenshot, in.TotalPage),
		OCRPageCount:             in.OCRPageCount,
		OCRPageParsed:            stats.OCR,

		ParseAttempt:    in.ParseAttempt,
		ParseStartedAt:  in.ParseStartedAt,
		ParseFinishedAt: in.ParseFinishedAt,
		DurationMS:      in.ParseDuration().Milliseconds(),
		UpdatedAt:       in.UpdatedAt,
		Error:           in.ParseError,
	}
}

// percentOf is a completeness percentage, capped at 100.
//
// The counts are of stored rows and the total is the triage walk's, so the two
// come from different moments: while triage is still walking, total_page is 0
// and pages are already being stored, and a total that was revised down leaves
// rows behind that no longer belong to it. Neither is worth reporting as 140%.
func percentOf(count, total int) float64 {
	if total <= 0 {
		return 0
	}
	return min(float64(count)*100.0/float64(total), 100)
}

type listResponse struct {
	Data []parseResponse `json:"data"`
	Meta any             `json:"meta"`
}

type offsetMeta struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
	Total  int `json:"total"`
}

type cursorMeta struct {
	Limit      int    `json:"limit"`
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
}

type dataResponse[T any] struct {
	Data T   `json:"data"`
	Meta any `json:"meta,omitempty"`
}
