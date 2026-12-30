package web

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/textdiff"
)

const (
	maxFileDiffBytes = 256 << 10
	maxFileDiffLines = 5000
)

type fileSnapshot struct {
	Version     int
	Descriptor  posts.FileDescriptor
	DownloadURL string
	PreviewURL  string
	Alt         string
}

type fileComparison struct {
	Before, After        fileSnapshot
	OldPage, NewPage     fileView
	Large, Unchanged     bool
	Rows                 []diffRow
	Added, Removed       int
	NextURL, PreviousURL string
}

func (h *Handler) compareFiles(r *http.Request, a posts.Actor, id string, version int) (*fileComparison, error) {
	describe := func(v int) (fileSnapshot, error) {
		d, err := h.posts.DescribeFile(r.Context(), a, id, v, true)
		path := storedFilePath(id, v, true)
		f := fileSnapshot{Version: v, Descriptor: d, DownloadURL: path + "/original"}
		if d.Format == posts.FormatImage {
			f.PreviewURL = storedImagePath(id, v, true) + "/preview"
		}
		return f, err
	}
	before, err := describe(version - 1)
	if err != nil {
		return nil, err
	}
	after, err := describe(version)
	if err != nil {
		return nil, err
	}
	c := &fileComparison{Before: before, After: after, Unchanged: before.Descriptor.SHA256 == after.Descriptor.SHA256}
	if c.Unchanged || after.Descriptor.Format == posts.FormatImage {
		return c, nil
	}
	if max(before.Descriptor.SizeBytes, after.Descriptor.SizeBytes) > maxFileDiffBytes ||
		max(before.Descriptor.Lines, after.Descriptor.Lines) > maxFileDiffLines {
		c.Large = true
		path := diffURL(id, version)
		if after.Descriptor.Format == posts.FormatJSON || after.Descriptor.Format == posts.FormatCSV {
			request := r.Clone(r.Context())
			q := request.URL.Query()
			for _, prefix := range []string{"before_", "after_"} {
				field, mode := "json_view", "original"
				if after.Descriptor.Format == posts.FormatCSV {
					field, mode = "csv_view", "source"
				}
				if !q.Has(prefix + field) {
					q.Set(prefix+field, mode)
				}
			}
			request.URL.RawQuery = q.Encode()
			r = request
		}
		c.OldPage = h.historyFileView(r, a, id, version-1, path, compareFileQuery(r, "after_"), "before_")
		c.NewPage = h.historyFileView(r, a, id, version, path, compareFileQuery(r, "before_"), "after_")
		if c.OldPage.Status == http.StatusNotFound || c.NewPage.Status == http.StatusNotFound {
			return nil, posts.ErrNotFound
		}
		return c, r.Context().Err()
	}
	beforeLines, err := h.fileDiffLines(r, a, id, before)
	if err != nil {
		return nil, err
	}
	afterLines, err := h.fileDiffLines(r, a, id, after)
	if err != nil {
		return nil, err
	}
	edits := textdiff.Lines(beforeLines, afterLines)
	c.Added, c.Removed = textdiff.Count(edits)
	page, _ := strconv.Atoi(r.URL.Query().Get("diff_page"))
	rows, page, more := boundedDiffRows(diffRows(edits), max(1, page))
	if after.Descriptor.Format == posts.FormatLog {
		for i := range rows {
			rows[i].Text = visibleLogText(rows[i].Text)
		}
	}
	c.Rows = rows
	link := func(n int) string { return diffURL(id, version) + "?diff_page=" + strconv.Itoa(n) + "#diff-h" }
	if page > 1 {
		c.PreviousURL = link(page - 1)
	}
	if more {
		c.NextURL = link(page + 1)
	}
	return c, nil
}

func boundedDiffRows(rows []diffRow, wanted int) ([]diffRow, int, bool) {
	var page []diffRow
	number, used := 1, 0
	for _, row := range rows {
		text := row.Text
		for {
			if used >= filePageBytes || len(page) == filePageRows {
				if number == wanted {
					return page, number, true
				}
				number++
				page, used = page[:0], 0
			}
			n := min(len(text), filePageBytes-used)
			for n < len(text) && !utf8.RuneStart(text[n]) {
				n--
			}
			if n == 0 && len(text) > 0 {
				// The next rune belongs on the next page.
				used = filePageBytes
				continue
			}
			row.Text = text[:n]
			page = append(page, row)
			used += n
			text = text[n:]
			if text == "" {
				break
			}
			row.Continued = true
		}
	}
	return page, number, false
}

func compareFileQuery(r *http.Request, prefix string) url.Values {
	q := url.Values{}
	for _, key := range []string{"csv_view", "csv_header", "csv_row", "csv_column", "csv_continue", "csv_record", "csv_field", "csv_cell"} {
		if value := r.URL.Query().Get(prefix + key); value != "" {
			q.Set(prefix+key, value)
		}
	}
	if view := r.URL.Query().Get(prefix + "json_view"); view == "tree" || view == "original" {
		q.Set(prefix+"json_view", view)
	}
	pos, err := parseFileCursor(r.URL.Query(), prefix)
	if err == nil && (pos.Offset >= 0 || pos.Line > 1 || pos.Tail) {
		pos.addQuery(q, prefix)
	}
	return q
}

func (h *Handler) fileDiffLines(r *http.Request, a posts.Actor, id string, snapshot fileSnapshot) ([]string, error) {
	d, reader, err := h.posts.OpenFileRevision(r.Context(), a, id, snapshot.Version)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	if d.SizeBytes > maxFileDiffBytes || d.Lines > maxFileDiffLines {
		return nil, posts.ErrFileStorage
	}
	source := make([]byte, d.SizeBytes)
	if _, err = io.ReadFull(reader, source); err != nil {
		return nil, err
	}
	s := strings.TrimPrefix(string(source), "\uFEFF")
	if s == "" {
		return nil, nil
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n"), nil
}
