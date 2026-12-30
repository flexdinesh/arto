package markdown

import (
	"bufio"
	"bytes"
	"errors"
	"html"
	"strconv"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// A short source can render to far more HTML than it holds: a table pads
// every row to the header's width, and each use of a reference link repeats
// its URL. These bound the work and the stored size of one body.
const (
	// MaxHTMLBytes caps the HTML of a rendered body, before diagrams and
	// components are drawn into it.
	MaxHTMLBytes = 8 << 20
	// MaxTableCells caps the cells of all tables in a body, counting the
	// empty ones that pad short rows.
	MaxTableCells = 50_000
)

var errTooLarge = errors.New("markdown: rendered HTML is too large")

// tooLarge is what an over-limit body renders to: its escaped source, so a
// body stored before the limits stays readable. New writes are refused.
func tooLarge(src string) Rendered {
	return Rendered{
		HTML:     `<p class="diagram-error">This document is too large to render; showing its source.</p>` + "\n<pre class=\"chroma\"><code>" + html.EscapeString(src) + "</code></pre>\n",
		TooLarge: true,
	}
}

// limitedBuffer fails once it would hold more than MaxHTMLBytes.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > MaxHTMLBytes {
		return 0, errTooLarge
	}
	return b.Buffer.Write(p)
}

// renderBounded renders doc, or returns errTooLarge. The bufio.Writer keeps
// the first write error, and Flush reports it.
func renderBounded(source []byte, doc ast.Node) (string, error) {
	var buf limitedBuffer
	w := bufio.NewWriter(&buf)
	if err := md.Renderer().Render(w, source, doc); err != nil {
		return "", err
	}
	if err := w.Flush(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

var tableCellsKey = parser.NewContextKey()

// countTableCells runs before the table extension reads the same paragraph.
type countTableCells struct{}

// Transform adds the cells the paragraph's table would have, padding
// included. Past the limit it leaves one line, too few for a table, so none
// is allocated; parseDocument then refuses the document.
func (countTableCells) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	lines, columns := node.Lines(), 0
	for i := range lines.Len() {
		seg := lines.At(i)
		columns = max(columns, delimiterColumns(seg.Value(reader.Source())))
	}
	if columns == 0 {
		return
	}
	cells, _ := pc.Get(tableCellsKey).(int)
	cells += columns * lines.Len()
	pc.Set(tableCellsKey, cells)
	if cells > MaxTableCells {
		lines.SetSliced(0, 1)
	}
}

// delimiterColumns returns the columns of a table's delimiter row, which
// sets its width, or 0 for any other line.
func delimiterColumns(line []byte) int {
	line = bytes.TrimSpace(line)
	if bytes.IndexByte(line, '-') < 0 || len(bytes.Trim(line, "|:- \t")) != 0 {
		return 0
	}
	line = bytes.TrimSuffix(bytes.TrimPrefix(line, []byte("|")), []byte("|"))
	return bytes.Count(line, []byte("|")) + 1
}

// uniqueIDs generates the same heading ids as goldmark's parser.IDs, but
// remembers the last suffix of each one: goldmark counts up from 1 for every
// repeated heading, which is quadratic.
type uniqueIDs struct {
	used map[string]bool
	last map[string]int
}

func newUniqueIDs() *uniqueIDs {
	return &uniqueIDs{used: map[string]bool{}, last: map[string]int{}}
}

func (s *uniqueIDs) Generate(value []byte, kind ast.NodeKind) []byte {
	var slug []byte
	for _, c := range bytes.TrimSpace(value) {
		switch {
		case c >= 'A' && c <= 'Z':
			slug = append(slug, c+'a'-'A')
		case util.IsAlphaNumeric(c):
			slug = append(slug, c)
		case util.IsSpace(c), c == '-', c == '_':
			slug = append(slug, '-')
		}
	}
	base := string(slug)
	if base == "" {
		base = "id"
		if kind == ast.KindHeading {
			base = "heading"
		}
	}
	id := base
	for s.used[id] {
		s.last[base]++
		id = base + "-" + strconv.Itoa(s.last[base])
	}
	s.used[id] = true
	return []byte(id)
}

func (s *uniqueIDs) Put(value []byte) { s.used[string(value)] = true }
