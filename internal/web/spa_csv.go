package web

import (
	"net/http"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/posts"
)

// The initial sheet uses the worker's page shape. A nil cell is absent
// from its record. Pending cells were outside the preview's byte budget.
type spaCSVSheet struct {
	Total       int           `json:"total"`
	Matched     int           `json:"matched"`
	Columns     int           `json:"columns"`
	HasHeader   bool          `json:"hasHeader"`
	ColumnStart int           `json:"columnStart"`
	RowStart    int           `json:"rowStart"`
	Headers     []*spaCSVCell `json:"headers"`
	Rows        []spaCSVRow   `json:"rows"`
}

type spaCSVRow struct {
	Record int           `json:"record"`
	Cells  []*spaCSVCell `json:"cells"`
}

type spaCSVCell struct {
	Text    string `json:"text"`
	More    bool   `json:"more"`
	Pending bool   `json:"pending,omitempty"`
}

func (h *Handler) spaCSVPreview(r *http.Request, p posts.Post) (*spaCSVSheet, error) {
	ctx := r.Context()
	u, ok := authn.User(ctx)
	if !ok {
		return nil, posts.ErrNotFound
	}
	d, reader, err := h.posts.OpenReadableFile(ctx, u.ID, p.ID, p.Version)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	// Source links and cursors must not change the underlying initial sheet.
	v, err := (fileView{Descriptor: d}).readCSVView(ctx, reader, nil)
	if err != nil {
		return nil, err
	}
	return spaSheet(v, d.CSV.MaxColumns), nil
}

func spaSheet(v csvView, columns int) *spaCSVSheet {
	sheet := &spaCSVSheet{
		Total: v.Total, Matched: v.Total, Columns: columns,
		HasHeader: v.HasHeader, RowStart: v.RowStart, ColumnStart: v.ColumnStart,
		Rows: make([]spaCSVRow, len(v.Records)),
	}
	if v.HasHeader {
		sheet.Headers = make([]*spaCSVCell, len(v.Columns))
		for i, c := range v.Columns {
			if !c.Missing {
				sheet.Headers[i] = &spaCSVCell{Text: c.Label, More: c.More && !c.Pending, Pending: c.Pending}
			}
		}
	}
	for i, record := range v.Records {
		cells := make([]*spaCSVCell, len(record.Cells))
		for j, c := range record.Cells {
			if !c.Missing {
				cells[j] = &spaCSVCell{Text: c.Text, More: c.More, Pending: c.Pending}
			}
		}
		sheet.Rows[i] = spaCSVRow{Record: record.Number, Cells: cells}
	}
	return sheet
}
