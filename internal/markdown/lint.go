package markdown

import (
	"bytes"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

const (
	MaxFindings   = 20
	MaxTitleRunes = 200
	Error         = "error"
	Warning       = "warning"
)

// Finding identifies a source problem and how to fix it. Lines and columns
// are one-based; columns count Unicode code points.
type Finding struct {
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

func (f Finding) String() string {
	return fmt.Sprintf("line %d col %d [%s]: %s", f.Line, f.Col, f.Rule, f.Message)
}

type analysis struct {
	source string
	starts []int
	opts   renderOptions
	issues []issue
	errors int
}

type issue struct {
	pos                     int
	rule, severity, message string
}

func newAnalysis(src string, opts renderOptions) *analysis {
	a := &analysis{source: src, starts: []int{0}, opts: opts}
	for i := range len(src) {
		if src[i] == '\n' {
			a.starts = append(a.starts, i+1)
		}
	}
	return a
}

func (a *analysis) add(pos int, rule, severity, message string) {
	if !a.opts.markdown {
		severity = Warning
	}
	if severity == Error {
		a.errors++
	}
	a.issues = append(a.issues, issue{min(max(0, pos), len(a.source)), rule, severity, message})
}

func (a *analysis) finish(r *Rendered) {
	sort.SliceStable(a.issues, func(i, j int) bool {
		x, y := a.issues[i], a.issues[j]
		if x.severity != y.severity {
			return x.severity == Error
		}
		return x.pos < y.pos
	})
	r.FindingCount, r.ErrorCount = len(a.issues), a.errors
	for _, f := range a.issues[:min(len(a.issues), MaxFindings)] {
		line := sort.SearchInts(a.starts, f.pos+1)
		col := utf8.RuneCountInString(a.source[a.starts[line-1]:f.pos]) + 1
		r.Findings = append(r.Findings, Finding{line, col, f.rule, f.severity, f.message})
	}
}

var analysisKey = parser.NewContextKey()

func diagnostics(pc parser.Context) *analysis {
	a, _ := pc.Get(analysisKey).(*analysis)
	return a
}

// Goldmark accepts a fence closed implicitly by EOF or its parent block.
// Track explicit closing fences using its own container and indentation rules.
const closedFence = "arto-closed-fence"

type trackedFence struct{ parser.BlockParser }

func (p trackedFence) Continue(n ast.Node, r text.Reader, pc parser.Context) parser.State {
	s := p.BlockParser.Continue(n, r, pc)
	if s == parser.Close && diagnostics(pc) != nil {
		n.SetAttributeString(closedFence, true)
	}
	return s
}

// An unresolved full reference consumes the trailing label before returning
// nil. The inline parser restores the reader afterward to keep it as text.
type trackedLink struct{ parser.InlineParser }

func (p trackedLink) Parse(parent ast.Node, r text.Reader, pc parser.Context) ast.Node {
	a := diagnostics(pc)
	if a == nil {
		return p.InlineParser.Parse(parent, r, pc)
	}
	line, start := r.PeekLine()
	n := p.InlineParser.Parse(parent, r, pc)
	if n == nil && bytes.HasPrefix(line, []byte("][")) {
		_, end := r.Position()
		if end.Start > start.Start+3 && !util.IsBlank(r.Source()[start.Start+2:end.Start-1]) {
			a.add(start.Start+1, "undefined-reference", Error, "Add a definition for this reference label or use an inline link.")
		}
	}
	return n
}

func (p trackedLink) CloseBlock(parent ast.Node, r text.Reader, pc parser.Context) {
	p.InlineParser.(parser.CloseBlocker).CloseBlock(parent, r, pc)
}

// Runs immediately after Goldmark's footnote parser. Only a footnote that
// failed to resolve reaches this parser.
type unresolvedFootnote struct{}

func (unresolvedFootnote) Trigger() []byte { return []byte{'[', '!'} }

func (unresolvedFootnote) Parse(_ ast.Node, r text.Reader, pc parser.Context) ast.Node {
	if a := diagnostics(pc); a != nil {
		line, seg := r.PeekLine()
		offset := 0
		if len(line) != 0 && line[0] == '!' {
			line, offset = line[1:], 1
		}
		if bytes.HasPrefix(line, []byte("[^")) {
			r.Advance(offset + 2)
			label, ok := r.FindClosure('[', ']', text.FindClosureOptions{})
			if ok && label.Len() == 1 && !util.IsBlank(r.Value(label.At(0))) {
				a.add(seg.Start+offset, "undefined-footnote", Error, "Add a matching footnote definition.")
			}
		}
	}
	return nil
}

// Runs before Goldmark drops unused footnotes and Arto drops invalid images.
type lintDocument struct{}

func (lintDocument) Transform(doc *ast.Document, r text.Reader, pc parser.Context) {
	a := diagnostics(pc)
	if a == nil {
		return
	}
	source := r.Source()
	leading := firstHeading(doc)
	lastLevel, usedH1 := 1, false
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.HTMLBlock, *ast.RawHTML:
			a.add(n.Pos(), "raw-html", Error, "Replace raw HTML with Markdown or put the HTML in a code fence.")
		case *ast.FencedCodeBlock:
			a.fence(node, source)
		case *ast.Image:
			if !allowedImageURL(string(node.Destination)) {
				a.add(n.Pos(), "image-src", Error, "Use an HTTP(S) image URL or upload the image and use its /media/ URL.")
			}
		case *ast.Link:
			a.link(n.Pos(), util.URLEscape(node.Destination, true))
		case *ast.AutoLink:
			if node.AutoLinkType == ast.AutoLinkURL {
				a.link(n.Pos(), node.URL(source))
			}
		case *extast.Footnote:
			if node.Index < 0 {
				a.add(n.Pos(), "unused-footnote", Warning, "Reference this footnote in the body or remove its definition.")
			}
		case *extast.TableRow:
			a.tableRow(node, source)
		case *ast.Heading:
			if node.Level > lastLevel+1 {
				a.add(n.Pos(), "heading-skip", Warning, "Add the missing parent heading level or reduce this heading's level.")
			}
			if node.Level == 1 {
				if usedH1 || (a.opts.markdown && node != leading) {
					a.add(n.Pos(), "extra-h1", Warning, "Use a level-two heading for this section.")
				}
				usedH1 = true
			}
			lastLevel = node.Level
		case *ast.ThematicBreak:
			if a.opts.slides && n.Parent() == doc {
				lastLevel, usedH1 = 1, false
			}
		}
		return ast.WalkContinue, nil
	})
}

func (a *analysis) fence(n *ast.FencedCodeBlock, source []byte) {
	if _, ok := n.AttributeString(closedFence); !ok {
		a.add(n.Pos(), "unclosed-fence", Error, "Close the code fence with the same character and at least as many markers.")
	}
	lang := string(n.Language(source))
	if lang == "" {
		a.add(n.Pos(), "code-no-lang", Warning, "Add a language such as go, or use text for plain text.")
	}
	if a.opts.markdown && strings.HasPrefix(strings.ToLower(lang), "arto-") {
		a.add(n.Pos(), "component-fence", Warning, "Use the page format to render Arto components, or label this fence with the source language.")
	}
}

func (a *analysis) link(pos int, dest []byte) {
	if len(dest) == 0 {
		a.add(pos, "empty-link", Warning, "Set a link destination or use plain text.")
		return
	}
	u, err := url.Parse(string(dest))
	if err != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "mailto") {
		a.add(pos, "link-scheme", Error, "Use an HTTP(S), mailto or valid relative URL.")
		return
	}
	if u.Scheme == "" && u.Host == "" && !strings.HasPrefix(u.Path, "/") && strings.EqualFold(path.Ext(u.Path), ".md") {
		a.add(pos, "relative-md-link", Warning, "Use the published artifact URL instead of a relative .md file path.")
	}
}

func (a *analysis) tableRow(n *extast.TableRow, source []byte) {
	// Goldmark pads short rows and discards extra cells. Count the source
	// separators as its table parser does, including escaped pipes.
	line, _, _ := bytes.Cut(source[n.Pos():], []byte("\n"))
	line = bytes.TrimSpace(line)
	line = bytes.TrimPrefix(line, []byte("|"))
	line = bytes.TrimSuffix(line, []byte("|"))
	count := 0
	if len(line) > 0 {
		count = 1
		for i, c := range line {
			if c == '|' && (i == 0 || line[i-1] != '\\') {
				count++
			}
		}
	}
	want := len(n.Alignments)
	switch {
	case count > want:
		a.add(n.Pos(), "table-extra-cells", Error, fmt.Sprintf("Remove or escape extra separators so this row has %d cells.", want))
	case count < want:
		a.add(n.Pos(), "table-missing-cells", Warning, fmt.Sprintf("Add cells or empty placeholders so this row has %d cells.", want))
	}
}
