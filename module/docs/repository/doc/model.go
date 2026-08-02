package doc

import (
	"time"

	"github.com/moeghifar/hawkeye/module/docs/entity"
)

// Model is the docs row. Keeping the mapping here leaves entity dependency-free.
type Model struct {
	ID       string `db:"id"`
	Filename string `db:"filename"`
	Name     string `db:"name"`
	Ext      string `db:"ext"`
	Hashed   string `db:"hashed"`

	ObjectKey string `db:"object_key"`
	SizeBytes int64  `db:"size_bytes"`

	ParseState           string  `db:"parse_state"`
	TotalPage            int     `db:"total_page"`
	PageParsed           int     `db:"page_parsed"`
	PageParsedPercentage float64 `db:"page_parsed_percentage"`

	CreatedAt time.Time  `db:"created_at"`
	UpdatedAt time.Time  `db:"updated_at"`
	DeletedAt *time.Time `db:"deleted_at"`
}

func (m Model) ToEntity() entity.Doc {
	return entity.Doc{
		ID:                   m.ID,
		Filename:             m.Filename,
		Name:                 m.Name,
		Ext:                  m.Ext,
		Hashed:               m.Hashed,
		ObjectKey:            m.ObjectKey,
		SizeBytes:            m.SizeBytes,
		ParseState:           entity.ParseState(m.ParseState),
		TotalPage:            m.TotalPage,
		PageParsed:           m.PageParsed,
		PageParsedPercentage: m.PageParsedPercentage,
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
		Hashed:               in.Hashed,
		ObjectKey:            in.ObjectKey,
		SizeBytes:            in.SizeBytes,
		ParseState:           string(in.ParseState),
		TotalPage:            in.TotalPage,
		PageParsed:           in.PageParsed,
		PageParsedPercentage: in.PageParsedPercentage,
		CreatedAt:            in.CreatedAt,
		UpdatedAt:            in.UpdatedAt,
		DeletedAt:            in.DeletedAt,
	}
}
