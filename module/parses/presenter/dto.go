package presenter

import (
	"time"

	docentity "github.com/moeghifar/hawkeye/module/docs/entity"
	"github.com/moeghifar/hawkeye/module/parses/entity"
	parseuc "github.com/moeghifar/hawkeye/module/parses/usecase/parse"
)

// parseResponse is one page. The image is referenced, never inlined: a page
// render is 100s of KB and a list would be tens of megabytes.
type parseResponse struct {
	ID     string `json:"id"`
	DocsID string `json:"docs_id"`
	Page   int    `json:"page"`
	RawTxt string `json:"raw_txt"`
	Status string `json:"status"`

	ImageURL string `json:"image_url,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toParseResponse(in entity.Parse) parseResponse {
	res := parseResponse{
		ID:        in.ID,
		DocsID:    in.DocsID,
		Page:      in.Page,
		RawTxt:    in.RawTxt,
		Status:    string(in.Status),
		CreatedAt: in.CreatedAt,
		UpdatedAt: in.UpdatedAt,
	}
	if in.RawImg != "" {
		res.ImageURL = "/parse/" + in.ID + "/image"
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
			res.ParseState = string(docentity.ParseStateParsing)
		}
		out = append(out, res)
	}
	return out, accepted
}

// statusResponse is the progress summary a UI polls. It comes straight off the
// docs row, so it costs one indexed read rather than counting pages.
type statusResponse struct {
	DocID                string    `json:"doc_id"`
	ParseState           string    `json:"parse_state,omitempty"`
	TotalPage            int       `json:"total_page"`
	PageParsed           int       `json:"page_parsed"`
	PageParsedPercentage float64   `json:"page_parsed_percentage"`
	UpdatedAt            time.Time `json:"updated_at,omitzero"`
	Error                string    `json:"error,omitempty"`
}

func toStatusResponse(in docentity.Doc) statusResponse {
	return statusResponse{
		DocID:                in.ID,
		ParseState:           string(in.ParseState),
		TotalPage:            in.TotalPage,
		PageParsed:           in.PageParsed,
		PageParsedPercentage: in.PageParsedPercentage,
		UpdatedAt:            in.UpdatedAt,
	}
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
