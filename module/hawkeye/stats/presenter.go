package stats

import (
	"github.com/gofiber/fiber/v3"
)

// Register mounts GET /stats.
func Register(router fiber.Router, repo *Repository) {
	router.Get("/stats", func(c fiber.Ctx) error {
		snapshot, err := repo.Snapshot(c.Context())
		if err != nil {
			return err
		}
		return c.JSON(toResponse(snapshot))
	})
}

type response struct {
	Documents  documentsResponse  `json:"documents"`
	Pages      pagesResponse      `json:"pages"`
	Taxonomies taxonomiesResponse `json:"taxonomies"`
}

type documentsResponse struct {
	Total int `json:"total"`
	// ByState always carries every state, including the empty ones.
	ByState map[string]int `json:"by_state"`
	// Failed is IDLE documents carrying a parse_error — the state alone cannot
	// tell a failure from a document nobody has parsed yet.
	Failed int `json:"failed"`
	// TotalPage is what a complete parse of the corpus would produce;
	// pages.total is what exists so far.
	TotalPage int `json:"total_page"`
}

type pagesResponse struct {
	Total          int     `json:"total"`
	OCRPages       int     `json:"ocr_pages"`
	AvgDurationMS  float64 `json:"avg_duration_ms"`
	PagesPerMinute float64 `json:"pages_per_minute"`
	TotalChars     int64   `json:"total_chars"`
}

type taxonomiesResponse struct {
	Tags       int `json:"tags"`
	Categories int `json:"categories"`
}

func toResponse(in Stats) response {
	return response{
		Documents: documentsResponse{
			Total:     in.Documents.Total,
			ByState:   in.Documents.ByState,
			Failed:    in.Documents.Failed,
			TotalPage: in.Documents.TotalPage,
		},
		Pages: pagesResponse{
			Total:          in.Pages.Total,
			OCRPages:       in.Pages.OCRPages,
			AvgDurationMS:  in.Pages.AvgDurationMS,
			PagesPerMinute: in.Pages.PagesPerMinute,
			TotalChars:     in.Pages.TotalChars,
		},
		Taxonomies: taxonomiesResponse{
			Tags:       in.Taxonomies.Tags,
			Categories: in.Taxonomies.Categories,
		},
	}
}
