package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

type logLevelReader interface {
	LogLevelBlocks(int, int) ([]byte, error)
}

func labelLogRows(reader io.ReadSeeker, d posts.FileDescriptor, rows []fileRow) error {
	if d.Format != posts.FormatLog || len(rows) == 0 {
		return nil
	}
	index, ok := reader.(logLevelReader)
	if !ok {
		return posts.ErrFileStorage
	}
	block := -1
	var levels []byte
	for i := range rows {
		line := rows[i].Line - 1
		if n := line / posts.LogLevelBlockLines; n != block {
			var err error
			block = n
			levels, err = index.LogLevelBlocks(block, 1)
			if err != nil {
				return err
			}
		}
		within := line % posts.LogLevelBlockLines
		level := (levels[within/2] >> (4 * (within % 2))) & 15
		rows[i].Level, rows[i].LevelLabel = level, posts.LogLevelLabel(level)
	}
	return nil
}

func visibleLogText(text string) string {
	var out strings.Builder
	for _, r := range text {
		if (unicode.IsControl(r) && r != '\t') || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			fmt.Fprintf(&out, "⟦U+%04X⟧", r)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func (h *Handler) storedLogLevels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", privateCache)
	w.Header().Set("Content-Security-Policy", fileCSP)
	d, reader, err := h.openStoredFile(r)
	if err != nil {
		if !ui.ClientGone(r, err) {
			fragmentError(w, h.fileStatus(r, err))
		}
		return
	}
	defer reader.Close()
	if d.Format != posts.FormatLog {
		fragmentError(w, http.StatusNotFound)
		return
	}
	q := r.URL.Query()
	block, err := strconv.Atoi(q.Get("block"))
	count := 1
	if q.Has("count") {
		var countErr error
		count, countErr = strconv.Atoi(q.Get("count"))
		if countErr != nil {
			count = 0
		}
	}
	total := (d.Lines + posts.LogLevelBlockLines - 1) / posts.LogLevelBlockLines
	if err != nil || count < 1 || count > posts.LogLevelReadBlocks || block < 0 || block > total-count {
		fragmentError(w, http.StatusBadRequest)
		return
	}
	index, ok := reader.(logLevelReader)
	if !ok {
		fragmentError(w, http.StatusServiceUnavailable)
		return
	}
	data, err := index.LogLevelBlocks(block, count)
	if err != nil {
		if !ui.ClientGone(r, err) {
			fragmentError(w, h.fileStatus(r, err))
		}
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func serveFilePage(w http.ResponseWriter, r *http.Request, d posts.FileDescriptor, reader io.ReadSeeker) error {
	q := r.URL.Query()
	var result any
	var err error
	switch {
	case d.Format == posts.FormatLog && q.Has("bounds"):
		result, err = logCopyBounds(reader, d, q.Get("bounds"))
	case d.Format == posts.FormatLog && q.Has("select"):
		result, err = selectedLogRows(reader, d, q.Get("select"))
	default:
		var cursor fileCursor
		cursor, err = parseFileCursor(q, "")
		if err == nil && d.Format == posts.FormatLog {
			err = logPageWindow(q, &cursor, d.Lines)
		}
		if err == nil {
			result, err = readFilePage(reader, d, cursor)
		}
	}
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodHead {
		_ = json.NewEncoder(w).Encode(result)
	}
	return nil
}

func logPageWindow(q url.Values, c *fileCursor, lines int) error {
	if !q.Has("from") && !q.Has("through") {
		return nil
	}
	from, e1 := strconv.Atoi(q.Get("from"))
	through, e2 := strconv.Atoi(q.Get("through"))
	if e1 != nil || e2 != nil || from < 1 || through < from || through > lines || c.Tail {
		return errFileCursor
	}
	c.From, c.Through = from, through
	if c.Offset < 0 && c.Line < from {
		c.Line = from
	}
	return nil
}

func selectedLogRows(r io.ReadSeeker, d posts.FileDescriptor, raw string) (filePage, error) {
	const rows, rowBytes = 12, 640
	if len(raw) > rows*9 {
		return filePage{}, errFileCursor
	}
	parts := strings.Split(raw, ",")
	if len(parts) > rows {
		return filePage{}, errFileCursor
	}
	result := filePage{Rows: make([]fileRow, 0, len(parts))}
	previous := 0
	for _, part := range parts {
		line, err := strconv.Atoi(part)
		if err != nil || line <= previous || line > d.Lines {
			return filePage{}, errFileCursor
		}
		previous = line
		p, err := readFilePageSized(r, d, fileCursor{Line: line, Offset: -1}, rowBytes, 1)
		if err != nil {
			return filePage{}, err
		}
		result.Rows = append(result.Rows, p.Rows...)
	}
	return result, labelLogRows(r, d, result.Rows)
}

type logByteRange struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

func logCopyBounds(r io.ReadSeeker, d posts.FileDescriptor, raw string) (logByteRange, error) {
	a, b, ok := strings.Cut(raw, ",")
	first, e1 := strconv.Atoi(a)
	last, e2 := strconv.Atoi(b)
	if !ok || e1 != nil || e2 != nil || first < 1 || last < first || last > d.Lines {
		return logByteRange{}, errFileCursor
	}
	result := logByteRange{End: d.SizeBytes}
	if first > 1 {
		start, err := filePageStart(r, d, fileCursor{Line: first, Offset: -1})
		if err != nil {
			return logByteRange{}, err
		}
		result.Start = start.Offset
	}
	if last < d.Lines {
		end, err := filePageStart(r, d, fileCursor{Line: last + 1, Offset: -1})
		if err != nil {
			return logByteRange{}, err
		}
		result.End = end.Offset
	}
	return result, nil
}
