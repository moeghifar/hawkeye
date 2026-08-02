package presenter

import (
	"time"

	"github.com/moeghifar/hawkeye/module/docs/entity"
)

// docResponse is the wire shape of a document. Kept separate from entity.Doc so
// the transport contract can evolve independently of the domain.
type docResponse struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Name     string `json:"name"`
	Ext      string `json:"ext"`
	Hashed   string `json:"hashed"`

	SizeBytes int64 `json:"size_bytes"`

	ParseState           string  `json:"parse_state"`
	TotalPage            int     `json:"total_page"`
	PageParsed           int     `json:"page_parsed"`
	PageParsedPercentage float64 `json:"page_parsed_percentage"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toDocResponse(in entity.Doc) docResponse {
	return docResponse{
		ID:                   in.ID,
		Filename:             in.Filename,
		Name:                 in.Name,
		Ext:                  in.Ext,
		Hashed:               in.Hashed,
		SizeBytes:            in.SizeBytes,
		ParseState:           string(in.ParseState),
		TotalPage:            in.TotalPage,
		PageParsed:           in.PageParsed,
		PageParsedPercentage: in.PageParsedPercentage,
		CreatedAt:            in.CreatedAt,
		UpdatedAt:            in.UpdatedAt,
	}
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

type errorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}
