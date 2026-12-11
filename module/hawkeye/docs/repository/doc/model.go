package doc

import (
	"time"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

// Model is the docs row. Keeping the mapping here leaves entity dependency-free.
type Model struct {
	ID       string `bun:"id"`
	Filename string `bun:"filename"`
	Name     string `bun:"name"`
	Ext      string `bun:"ext"`
	MimeType string `bun:"mime_type"`
	Hashed   string `bun:"hashed"`

	ObjectKey string `bun:"object_key"`
	SizeBytes int64  `bun:"size_bytes"`

	ParseState   string `bun:"parse_state"`
	ParseAttempt int    `bun:"parse_attempt"`
	ParseError   string `bun:"parse_error"`

	TotalPage            int     `bun:"total_page"`
	PageParsed           int     `bun:"page_parsed"`
	PageParsedPercentage float64 `bun:"page_parsed_percentage"`
	OCRPageCount         int     `bun:"ocr_page_count"`

	ParseStartedAt  *time.Time `bun:"parse_started_at"`
	ParseFinishedAt *time.Time `bun:"parse_finished_at"`

	CreatedAt time.Time  `bun:"created_at"`
	UpdatedAt time.Time  `bun:"updated_at"`
	DeletedAt *time.Time `bun:"deleted_at"`
}

func (m Model) ToEntity() entity.Doc {
	return entity.Doc{
		ID:                   m.ID,
		Filename:             m.Filename,
		Name:                 m.Name,
		Ext:                  m.Ext,
		MimeType:             m.MimeType,
		Hashed:               m.Hashed,
		ObjectKey:            m.ObjectKey,
		SizeBytes:            m.SizeBytes,
		ParseState:           entity.ParseState(m.ParseState),
		ParseAttempt:         m.ParseAttempt,
		ParseError:           m.ParseError,
		TotalPage:            m.TotalPage,
		PageParsed:           m.PageParsed,
		PageParsedPercentage: m.PageParsedPercentage,
		OCRPageCount:         m.OCRPageCount,
		ParseStartedAt:       m.ParseStartedAt,
		ParseFinishedAt:      m.ParseFinishedAt,
		CreatedAt:            m.CreatedAt,
		UpdatedAt:            m.UpdatedAt,
		DeletedAt:            m.DeletedAt,
	}
}

func FromEntity(in entity.Doc) Model {
	return Model{
		ID:                   in.ID,
		Filename:             in.Filename,
		Name:                 in.Name,
		Ext:                  in.Ext,
		MimeType:             in.MimeType,
		Hashed:               in.Hashed,
		ObjectKey:            in.ObjectKey,
		SizeBytes:            in.SizeBytes,
		ParseState:           string(in.ParseState),
		ParseAttempt:         in.ParseAttempt,
		ParseError:           in.ParseError,
		TotalPage:            in.TotalPage,
		PageParsed:           in.PageParsed,
		PageParsedPercentage: in.PageParsedPercentage,
		OCRPageCount:         in.OCRPageCount,
		ParseStartedAt:       in.ParseStartedAt,
		ParseFinishedAt:      in.ParseFinishedAt,
		CreatedAt:            in.CreatedAt,
		UpdatedAt:            in.UpdatedAt,
		DeletedAt:            in.DeletedAt,
	}
}
