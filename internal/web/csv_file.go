package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"

	"github.com/flexdinesh/arto/internal/posts"
)

const (
	csvSheetRows     = 32
	csvSheetColumns  = 12
	csvSheetBudget   = 48 << 10
	csvHeaderBudget  = 8 << 10
	csvInspectBudget = 4 << 10
	csvCellPreview   = 96
)

type csvView struct {
	Mode                                                      string
	HasHeader                                                 bool
	Total, RowStart, ColumnStart, ColumnEnd                   int
	Columns                                                   []csvColumn
	Records                                                   []csvRecord
	SheetURL, SourceURL, ToggleHeaderURL                      string
	PrevRows, NextRows, PrevColumns, NextColumns, ContinueURL string
	Inspector                                                 *csvInspector
}

type csvColumn struct {
	Letter, Label, InspectURL string
	Number                    int
	Missing, Pending, More    bool
}

type csvRecord struct {
	Number, Position int
	Cells            []csvCell
}

type csvCell struct {
	Text, InspectURL       string
	Column                 int
	Missing, Pending, More bool
}

type csvInspector struct {
	Record                   int
	Letter, Text, NextURL    string
	Missing, More, Continued bool
}

func (v csvView) FirstColumn() string { return csvLetter(v.ColumnStart + 1) }
func (v csvView) LastColumn() string  { return csvLetter(v.ColumnEnd) }

func csvLetter(column int) string {
	var letters [16]byte
	i := len(letters)
	for column > 0 {
		column--
		i--
		letters[i] = byte('A' + column%26)
		column /= 26
	}
	return string(letters[i:])
}

func (f fileView) csvQuery(mode string, header bool) url.Values {
	q := cloneFileQuery(f.Params)
	q.Set(f.prefix+"csv_view", mode)
	h := "0"
	if header {
		h = "1"
	}
	q.Set(f.prefix+"csv_header", h)
	return q
}

func (f fileView) csvURL(q url.Values, inspector bool) string {
	anchor := "#file-" + f.LineField
	if inspector {
		anchor += "-cell"
	}
	return f.Action + "?" + q.Encode() + anchor
}

func (f fileView) csvSheetQuery(v csvView, row, col int) url.Values {
	q := f.csvQuery("sheet", v.HasHeader)
	q.Set(f.prefix+"csv_row", strconv.Itoa(row))
	q.Set(f.prefix+"csv_column", strconv.Itoa(col))
	return q
}

func csvPosition(q url.Values, name string, fallback, limit int) (int, error) {
	if !q.Has(name) {
		return fallback, nil
	}
	n, err := strconv.Atoi(q.Get(name))
	if err != nil || n < 0 || n > limit {
		return 0, errFileCursor
	}
	return n, nil
}

func (f fileView) readCSVView(ctx context.Context, reader io.ReadSeeker, q url.Values) (csvView, error) {
	d := f.Descriptor
	idx := d.CSV
	if idx == nil {
		return csvView{}, posts.ErrFileStorage
	}
	v := csvView{Mode: "sheet", HasHeader: idx.HasHeader}
	switch q.Get(f.prefix + "csv_header") {
	case "0":
		v.HasHeader = false
	case "1":
		v.HasHeader = true
	}
	if f.source || q.Get(f.prefix+"csv_view") == "source" {
		v.Mode = "source"
	}
	v.SheetURL = f.csvURL(f.csvQuery("sheet", v.HasHeader), false)
	v.SourceURL = f.csvURL(f.csvQuery("source", v.HasHeader), false)
	v.ToggleHeaderURL = f.csvURL(f.csvQuery("sheet", !v.HasHeader), false)
	v.Total = idx.Records
	firstRecord := 1
	if v.HasHeader {
		v.Total--
		firstRecord++
	}
	if v.Mode == "source" {
		return v, nil
	}
	row, err := csvPosition(q, f.prefix+"csv_row", 0, max(0, v.Total-1))
	if err != nil {
		return v, err
	}
	col, err := csvPosition(q, f.prefix+"csv_column", 0, idx.MaxColumns-1)
	if err != nil {
		return v, err
	}
	v.RowStart, v.ColumnStart, v.ColumnEnd = row, col, min(col+csvSheetColumns, idx.MaxColumns)
	start, last := firstRecord+row, min(firstRecord+row+csvSheetRows-1, idx.Records)
	for column := col + 1; column <= v.ColumnEnd; column++ {
		v.Columns = append(v.Columns, csvColumn{Letter: csvLetter(column), Number: column})
	}
	inspectQuery := func(record, column int) url.Values {
		params := f.csvSheetQuery(v, row, col)
		if q.Has(f.prefix + "csv_continue") {
			params.Set(f.prefix+"csv_continue", q.Get(f.prefix+"csv_continue"))
		}
		params.Set(f.prefix+"csv_record", strconv.Itoa(record))
		params.Set(f.prefix+"csv_field", strconv.Itoa(column))
		return params
	}
	if v.HasHeader {
		next, headers, err := readCSVWindow(ctx, reader, d, idx.StartOfField(1, col+1), 1, 1, col+1, v.ColumnEnd, csvHeaderBudget)
		if err != nil {
			return v, err
		}
		for i := range v.Columns {
			column := &v.Columns[i]
			if len(headers) > 0 {
				cell := headers[0].Cells[i]
				column.Label, column.More = cell.Text, cell.More || cell.Pending
				column.Missing, column.Pending = cell.Missing, cell.Pending
			} else {
				column.More = next.Record <= 1
				column.Pending = column.More
			}
			column.InspectURL = f.csvURL(inspectQuery(1, column.Number), true)
		}
	}
	if start <= last {
		begin := idx.StartOfField(start, col+1)
		if q.Has(f.prefix + "csv_continue") {
			resume, err := csvResume(ctx, reader, d, q.Get(f.prefix+"csv_continue"))
			if err != nil {
				return v, err
			}
			if resume.Offset < begin.Offset || resume.Record > last {
				return v, errFileCursor
			}
			begin = resume
		}
		next, records, err := readCSVWindow(ctx, reader, d, begin, start, last, col+1, v.ColumnEnd, csvSheetBudget)
		if err != nil {
			return v, err
		}
		for i := range records {
			record := &records[i]
			record.Position = record.Number - firstRecord
			for j := range record.Cells {
				cell := &record.Cells[j]
				if !cell.Pending {
					cell.InspectURL = f.csvURL(inspectQuery(record.Number, cell.Column), true)
				}
			}
		}
		v.Records = records
		if next.Record <= last {
			params := f.csvSheetQuery(v, row, col)
			params.Set(f.prefix+"csv_continue", next.String())
			v.ContinueURL = f.csvURL(params, false)
		}
	}
	pageLink := func(row, col int) string {
		return f.csvURL(f.csvSheetQuery(v, row, col), false)
	}
	if row > 0 {
		v.PrevRows = pageLink(max(0, row-csvSheetRows), col)
	}
	if row+csvSheetRows < v.Total {
		v.NextRows = pageLink(row+csvSheetRows, col)
	}
	if col > 0 {
		v.PrevColumns = pageLink(row, max(0, col-csvSheetColumns))
	}
	if v.ColumnEnd < idx.MaxColumns {
		v.NextColumns = pageLink(row, v.ColumnEnd)
	}
	if q.Has(f.prefix+"csv_record") || q.Has(f.prefix+"csv_field") {
		record, err := csvPosition(q, f.prefix+"csv_record", 0, idx.Records)
		if err != nil || record == 0 {
			return v, errFileCursor
		}
		column, err := csvPosition(q, f.prefix+"csv_field", 0, idx.MaxColumns)
		if err != nil || column == 0 {
			return v, errFileCursor
		}
		begin := idx.StartOfField(record, column)
		if q.Has(f.prefix + "csv_cell") {
			begin, err = csvResume(ctx, reader, d, q.Get(f.prefix+"csv_cell"))
			if err != nil {
				return v, err
			}
			if begin.Record > record || (begin.Record == record && begin.Field > column) {
				return v, errFileCursor
			}
		}
		next, cells, err := readCSVWindow(ctx, reader, d, begin, record, record, column, column, csvInspectBudget)
		if err != nil {
			return v, err
		}
		inspector := &csvInspector{Record: record, Letter: csvLetter(column), Continued: q.Has(f.prefix + "csv_cell")}
		if len(cells) != 0 {
			cell := cells[0].Cells[0]
			inspector.Text, inspector.Missing = cell.Text, cell.Missing
		}
		if next.Record < record || (next.Record == record && next.Field <= column) {
			params := inspectQuery(record, column)
			params.Set(f.prefix+"csv_cell", next.String())
			inspector.More, inspector.NextURL = true, f.csvURL(params, true)
		}
		v.Inspector = inspector
	}
	return v, nil
}

// Reconstruct the parser state from saved checkpoints before accepting a URL
// cursor. The query supplies a position and cannot replace stored parser state.
func csvResume(ctx context.Context, reader io.ReadSeeker, d posts.FileDescriptor, raw string) (posts.CSVCursor, error) {
	target, err := posts.ParseCSVCursor(raw)
	if err != nil || target.Offset < 0 || target.Offset > d.SizeBytes {
		return posts.CSVCursor{}, errFileCursor
	}
	start := d.CSV.AtOffset(target.Offset)
	scanner, _, err := csvScanner(ctx, reader, d, start, int(target.Offset-start.Offset)+4)
	if err != nil {
		return posts.CSVCursor{}, err
	}
	for scanner.Cursor().Offset < target.Offset {
		if _, err := scanner.Next(int(target.Offset-scanner.Cursor().Offset), 0); err != nil {
			return posts.CSVCursor{}, err
		}
	}
	// A final empty field can be emitted without advancing the byte offset.
	if scanner.Cursor() != target && scanner.Cursor().Offset == d.SizeBytes {
		_, _ = scanner.Next(1, 0)
	}
	if scanner.Cursor() != target {
		return posts.CSVCursor{}, errFileCursor
	}
	return target, nil
}

func csvScanner(ctx context.Context, reader io.ReadSeeker, d posts.FileDescriptor, start posts.CSVCursor, budget int) (*posts.CSVScanner, *io.LimitedReader, error) {
	if _, err := reader.Seek(start.Offset, io.SeekStart); err != nil {
		return nil, nil, err
	}
	r := &io.LimitedReader{R: reader, N: min(int64(budget)+4, d.SizeBytes-start.Offset)}
	return posts.NewCSVScanner(ctx, r, start, d.SizeBytes), r, nil
}

// The requested window and inspected field share the same bounded scanner.
// A checkpoint can skip completed cells, but never skips a visible value.
func readCSVWindow(ctx context.Context, reader io.ReadSeeker, d posts.FileDescriptor, start posts.CSVCursor, first, last, left, right, budget int) (posts.CSVCursor, []csvRecord, error) {
	scanner, limited, err := csvScanner(ctx, reader, d, start, budget)
	if err != nil {
		return posts.CSVCursor{}, nil, err
	}
	previewLimit := csvCellPreview
	if budget == csvInspectBudget {
		previewLimit = csvInspectBudget
	}
	readEnd := start.Offset + limited.N
	var rows []csvRecord
	for budget > 0 {
		pos := scanner.Cursor()
		if pos.Record > last {
			break
		}
		record, field := pos.Record, pos.Field
		targetRecord := max(first, record)
		if record >= first && field > right {
			targetRecord++
		}
		if targetRecord > last {
			break
		}
		if record == targetRecord && (len(rows) == 0 || rows[len(rows)-1].Number != record) {
			row := csvRecord{Number: record, Cells: make([]csvCell, right-left+1)}
			for j := range row.Cells {
				column := left + j
				row.Cells[j] = csvCell{Column: column, Pending: true}
			}
			rows = append(rows, row)
		}
		if targetRecord > record || field < left {
			cp := d.CSV.StartOfField(targetRecord, left)
			bufferedEnd := readEnd - limited.N
			if cp.Offset > max(pos.Offset, bufferedEnd) {
				// Charge any prefetched bytes that a sparse seek discards.
				budget -= int(bufferedEnd - pos.Offset)
				if budget <= 0 {
					break
				}
				scanner, limited, err = csvScanner(ctx, reader, d, cp, budget)
				if err != nil {
					return pos, nil, err
				}
				readEnd = cp.Offset + limited.N
				continue
			}
		}
		var cell *csvCell
		limit := 0
		if record >= first && field >= left && field <= right {
			cell = &rows[len(rows)-1].Cells[field-left]
			if cell.Pending {
				limit = previewLimit
			}
		}
		part, err := scanner.Next(budget, limit)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return pos, nil, err
		}
		budget -= int(part.Next.Offset - pos.Offset)
		if cell != nil && cell.Pending {
			cell.Text, cell.More, cell.Pending = part.Value, !part.FieldEnd, false
			if previewLimit == csvInspectBudget && !part.FieldEnd {
				return part.Next, rows, nil
			}
		}
		if part.RecordEnd && record >= first && len(rows) != 0 && rows[len(rows)-1].Number == record {
			for i := range rows[len(rows)-1].Cells {
				c := &rows[len(rows)-1].Cells[i]
				if c.Pending && c.Column > field {
					c.Pending, c.Missing = false, true
				}
			}
		}
	}
	next := scanner.Cursor()
	if next.Record == last && next.Field > right {
		// The last visible field has ended. Ignore the rest of this record.
		next.Record++
	}
	return next, rows, nil
}

func (i csvInspector) Heading() string {
	return fmt.Sprintf("Record %d · %s", i.Record, i.Letter)
}
