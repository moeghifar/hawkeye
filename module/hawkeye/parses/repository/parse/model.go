package parse

import (
	"time"

	"github.com/moeghifar/hawkeye/module/hawkeye/parses/entity"
)

// Model is the parses row. It exists so the domain type carries no db tags.
type Model struct {
	ID         string `bun:"id"`
	DocumentID string `bun:"document_id"`
	Page       int    `bun:"page"`
	RawImg     string `bun:"raw_img"`
	RawTxt     string `bun:"raw_txt"`
	RawMd      string `bun:"raw_md"`

	NeedsOCR   bool   `bun:"needs_ocr"`
	OCRReasons string `bun:"ocr_reasons"`

	TextLength           int     `bun:"text_length"`
	TextCoverage         float64 `bun:"text_coverage"`
	HasSubstantialImages bool    `bun:"has_substantial_images"`
	ImageBlockCount      int     `bun:"image_block_count"`
	ImageCoverage        float64 `bun:"image_coverage"`
	LargestImageCoverage float64 `bun:"largest_image_coverage"`
	FullPageImage        bool    `bun:"full_page_image"`
	IsGarbled            bool    `bun:"is_garbled"`
	PageArea             float64 `bun:"page_area"`

	CharCount  int   `bun:"char_count"`
	ImgBytes   int64 `bun:"img_bytes"`
	ParseDPI   int   `bun:"parse_dpi"`
	DurationMS int64 `bun:"duration_ms"`

	ParseStartedAt  *time.Time `bun:"parse_started_at"`
	ParseFinishedAt *time.Time `bun:"parse_finished_at"`

	ImgWidth  int    `bun:"img_width"`
	ImgHeight int    `bun:"img_height"`
	ImgMime   string `bun:"img_mime"`

	CreatedAt time.Time  `bun:"created_at"`
	UpdatedAt time.Time  `bun:"updated_at"`
	DeletedAt *time.Time `bun:"deleted_at"`
}

func (m Model) ToEntity() entity.Parse {
	return entity.Parse{
		ID:                   m.ID,
		DocumentID:           m.DocumentID,
		Page:                 m.Page,
		RawImg:               m.RawImg,
		RawTxt:               m.RawTxt,
		RawMd:                m.RawMd,
		NeedsOCR:             m.NeedsOCR,
		OCRReasons:           m.OCRReasons,
		TextLength:           m.TextLength,
		TextCoverage:         m.TextCoverage,
		HasSubstantialImages: m.HasSubstantialImages,
		ImageBlockCount:      m.ImageBlockCount,
		ImageCoverage:        m.ImageCoverage,
		LargestImageCoverage: m.LargestImageCoverage,
		FullPageImage:        m.FullPageImage,
		IsGarbled:            m.IsGarbled,
		PageArea:             m.PageArea,
		CharCount:            m.CharCount,
		ImgBytes:             m.ImgBytes,
		ParseDPI:             m.ParseDPI,
		DurationMS:           m.DurationMS,
		ParseStartedAt:       m.ParseStartedAt,
		ParseFinishedAt:      m.ParseFinishedAt,
		ImgWidth:             m.ImgWidth,
		ImgHeight:            m.ImgHeight,
		ImgMime:              m.ImgMime,
		CreatedAt:            m.CreatedAt,
		UpdatedAt:            m.UpdatedAt,
		DeletedAt:            m.DeletedAt,
	}
}

func FromEntity(in entity.Parse) Model {
	return Model{
		ID:                   in.ID,
		DocumentID:           in.DocumentID,
		Page:                 in.Page,
		RawImg:               in.RawImg,
		RawTxt:               in.RawTxt,
		RawMd:                in.RawMd,
		NeedsOCR:             in.NeedsOCR,
		OCRReasons:           in.OCRReasons,
		TextLength:           in.TextLength,
		TextCoverage:         in.TextCoverage,
		HasSubstantialImages: in.HasSubstantialImages,
		ImageBlockCount:      in.ImageBlockCount,
		ImageCoverage:        in.ImageCoverage,
		LargestImageCoverage: in.LargestImageCoverage,
		FullPageImage:        in.FullPageImage,
		IsGarbled:            in.IsGarbled,
		PageArea:             in.PageArea,
		CharCount:            in.CharCount,
		ImgBytes:             in.ImgBytes,
		ParseDPI:             in.ParseDPI,
		DurationMS:           in.DurationMS,
		ParseStartedAt:       in.ParseStartedAt,
		ParseFinishedAt:      in.ParseFinishedAt,
		ImgWidth:             in.ImgWidth,
		ImgHeight:            in.ImgHeight,
		ImgMime:              in.ImgMime,
		CreatedAt:            in.CreatedAt,
		UpdatedAt:            in.UpdatedAt,
		DeletedAt:            in.DeletedAt,
	}
}

func toEntities(models []Model) []entity.Parse {
	out := make([]entity.Parse, 0, len(models))
	for _, m := range models {
		out = append(out, m.ToEntity())
	}
	return out
}
