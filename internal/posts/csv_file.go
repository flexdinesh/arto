package posts

import (
	"context"
	"io"
	"unicode"
)

// CSVStats describes one immutable source. Records includes the first record
// in either header mode. RaggedRecords counts records shorter than MaxColumns.
type CSVStats struct {
	HasHeader     bool `json:"has_header"`
	Records       int  `json:"records"`
	Rows          int  `json:"rows"`
	MaxColumns    int  `json:"max_columns"`
	RaggedRecords int  `json:"ragged_records"`
	FormulaCells  int  `json:"formula_cells"`
}

// ValidateCSV validates a file with the first record as its starting header.
func ValidateCSV(ctx context.Context, source io.Reader) (FileFacts, error) {
	return validateCSV(ctx, source, true)
}

func validateCSV(ctx context.Context, source io.Reader, hasHeader bool) (FileFacts, error) {
	scan := NewCSVScanner(ctx, source, CSVCursor{}, -1)
	index := &CSVIndex{CSVStats: CSVStats{HasHeader: hasHeader}}
	var sourceCheckpoints []FileCheckpoint
	nextCheckpoint := int64(fileCheckpointStride)
	var widestRecords int
	leading := true
	for {
		before := scan.Cursor()
		token, err := scan.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return FileFacts{}, err
		}
		if before.Offset >= nextCheckpoint && before.Offset < scan.Cursor().Offset {
			index.checkpoints = append(index.checkpoints, before)
			sourceCheckpoints = append(sourceCheckpoints, FileCheckpoint{
				Line: before.Line, Offset: before.Offset, Continued: before.continued,
			})
			nextCheckpoint = before.Offset + fileCheckpointStride
		}
		if token.value != 0 && leading {
			switch token.value {
			case '=', '+', '-', '@', '＝', '＋', '－', '＠', '\t', '\r', '\n':
				index.FormulaCells++
				leading = false
			default:
				leading = unicode.IsSpace(token.value) || token.value == '\uFEFF'
			}
		}
		if token.fieldEnd {
			leading = true
		}
		if token.recordEnd {
			index.Records++
			if before.Field > index.MaxColumns {
				index.MaxColumns = before.Field
				widestRecords = 0
			}
			if before.Field == index.MaxColumns {
				widestRecords++
			}
		}
	}
	if index.Records == 0 {
		return FileFacts{}, scan.reject("csv_empty", "add at least one record")
	}
	index.RaggedRecords = index.Records - widestRecords
	index.Rows = index.Records
	if hasHeader {
		index.Rows--
	}
	lines := scan.Cursor().Line - 1
	if scan.Cursor().continued {
		lines++
	}
	var warnings []FileFinding
	if index.RaggedRecords != 0 {
		warnings = append(warnings, FileFinding{Code: "csv_ragged", Field: "file",
			Fix: "review shorter records for missing cells"})
	}
	if index.FormulaCells != 0 {
		warnings = append(warnings, FileFinding{Code: "csv_formula_risk", Field: "file",
			Fix: "review formula-like cells before opening the file or pasting values in a spreadsheet"})
	}
	return FileFacts{
		CSV: index, MIME: "text/csv", ValidationVersion: 2, sourceLines: lines,
		Stats: FileStats{
			HasHeader: &index.HasHeader, Records: &index.Records, Rows: &index.Rows,
			MaxColumns: &index.MaxColumns, RaggedRecords: &index.RaggedRecords, FormulaCells: &index.FormulaCells,
		}, Warnings: warnings, Checkpoints: sourceCheckpoints,
	}, nil
}
