package parse

import (
	"time"

	"github.com/moeghifar/hawkeye/module/parses/entity"
)

// Model is the parses row. It exists so the domain type carries no db tags.
type Model struct {
	ID     string `db:"id"`
	DocsID string `db:"docs_id"`
	Page   int    `db:"page"`
	RawImg string `db:"raw_img"`
	RawTxt string `db:"raw_txt"`
	Status string `db:"status"`

	CreatedAt time.Time  `db:"created_at"`
	UpdatedAt time.Time  `db:"updated_at"`
	DeletedAt *time.Time `db:"deleted_at"`
}

func (m Model) ToEntity() entity.Parse {
	return entity.Parse{
		ID:        m.ID,
		DocsID:    m.DocsID,
		Page:      m.Page,
		RawImg:    m.RawImg,
		RawTxt:    m.RawTxt,
		Status:    entity.Status(m.Status),
		CreatedAt: m.CreatedAt,
		UpdatedAt: m.UpdatedAt,
		DeletedAt: m.DeletedAt,
	}
}

func FromEntity(in entity.Parse) Model {
	return Model{
		ID:        in.ID,
		DocsID:    in.DocsID,
		Page:      in.Page,
		RawImg:    in.RawImg,
		RawTxt:    in.RawTxt,
		Status:    string(in.Status),
		CreatedAt: in.CreatedAt,
		UpdatedAt: in.UpdatedAt,
		DeletedAt: in.DeletedAt,
	}
}

func toEntities(models []Model) []entity.Parse {
	out := make([]entity.Parse, 0, len(models))
	for _, m := range models {
		out = append(out, m.ToEntity())
	}
	return out
}
