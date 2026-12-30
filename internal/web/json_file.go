package web

import (
	"encoding/json"
	"io"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/posts"
)

type jsonView struct {
	Root jsonPreviewRow   `json:"root"`
	Rows []jsonPreviewRow `json:"rows"`
	Next *jsonChildCursor `json:"next,omitempty"`
}

type jsonChildCursor struct {
	Offset int64 `json:"offset"`
	Index  int   `json:"index"`
}

type jsonPreviewRow struct {
	Kind         string `json:"kind"`
	Index        int    `json:"index"`
	Start        int64  `json:"start"`
	End          int64  `json:"end"`
	Entry        int64  `json:"entry"`
	Count        *int   `json:"count,omitempty"`
	KeyStart     int64  `json:"keyStart,omitempty"`
	KeyEnd       int64  `json:"keyEnd,omitempty"`
	Key          string `json:"key,omitempty"`
	Preview      string `json:"preview,omitempty"`
	KeyContinues bool   `json:"keyContinues,omitempty"`
	Continues    bool   `json:"continues,omitempty"`
}

func (v jsonView) Initial() string {
	data, _ := json.Marshal(v)
	return string(data)
}

func readJSONPreview(reader io.ReadSeeker, d posts.FileDescriptor) (jsonView, error) {
	idx := d.JSON
	if idx == nil {
		return jsonView{}, posts.ErrFileStorage
	}
	start := idx.Root.Start
	if _, err := reader.Seek(start, io.SeekStart); err != nil {
		return jsonView{}, err
	}
	data := make([]byte, min(idx.Root.End-start, filePageBytes))
	if _, err := io.ReadFull(reader, data); err != nil {
		return jsonView{}, err
	}
	lexeme := func(from, through int64) (string, bool) {
		a := from - start
		b := min(int64(len(data)), through-start, a+320)
		if a >= b {
			return "", true
		}
		for !utf8.Valid(data[a:b]) {
			b--
		}
		return string(data[a:b]), b < through-start
	}
	row := func(span posts.JSONSpan, index int) jsonPreviewRow {
		n := jsonPreviewRow{
			Kind: span.Type, Index: index, Start: span.Start, End: span.End, Entry: span.Start,
			KeyStart: span.KeyStart, KeyEnd: span.KeyEnd,
		}
		if span.Container() {
			n.Count = &span.Count
		} else {
			n.Preview, n.Continues = lexeme(span.Start, span.End)
		}
		if span.KeyEnd != 0 {
			n.Entry = span.KeyStart
			n.Key, n.KeyContinues = lexeme(span.KeyStart, span.KeyEnd)
		}
		return n
	}
	view := jsonView{Root: row(idx.Root, 0), Rows: []jsonPreviewRow{}}
	for i, span := range idx.First {
		n := row(span, i)
		if n.Entry-start >= int64(len(data)) || i == len(idx.First)-1 && idx.Root.Count > len(idx.First) {
			view.Next = &jsonChildCursor{Offset: n.Entry, Index: i}
			break
		}
		view.Rows = append(view.Rows, n)
	}
	return view, nil
}

func (f fileView) jsonURL(mode string) string {
	q := cloneFileQuery(f.Params)
	q.Set(f.prefix+"json_view", mode)
	return f.Action + "?" + q.Encode() + "#file-" + f.LineField
}

func (f fileView) TreeURL() string   { return f.jsonURL("tree") }
func (f fileView) SourceURL() string { return f.jsonURL("original") }

func (f fileView) OffsetField() string { return f.prefix + "offset" }
