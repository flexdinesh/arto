// Package markdown renders post markdown to sanitized HTML and plain text.
package markdown

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	nethtml "golang.org/x/net/html"

	"github.com/flexdinesh/arto/internal/diagram"
	"github.com/flexdinesh/arto/internal/postcomponent"
)

// Version identifies the renderer output. Bump it whenever rendered HTML
// changes so stored posts get re-rendered at startup.
const Version = 14

// Rendered is the output of Render and RenderSlides.
type Rendered struct {
	HTML         string // sanitized HTML, safe to embed
	Text         string // plain text for search and word counts, whitespace collapsed; code kept, diagram source dropped, chart title, description and data kept
	Words        int
	Slides       int // slides in a deck (RenderSlides); 0 for Render
	Headings     []Heading
	LeadingTitle string
	Findings     []Finding
	FindingCount int // total before the display limit
	ErrorCount   int // errors before the display limit
	// TooLarge is set when the body went past MaxHTMLBytes or MaxTableCells;
	// HTML is then its source as text, and new writes are refused.
	TooLarge bool
}

// Rendered code fences look like:
//
//	<div class="code-block" data-lang="go"><pre class="chroma"><code>…</code></pre></div>
//
// Token spans use chroma's short CSS class names; see HighlightCSS.
//
// A mermaid fence becomes an inline SVG compiled by Ondine (internal/diagram),
// themed by --ondine-* CSS custom properties:
//
//	<div class="ondine-diagram" data-ondine-diagram="flowchart"><svg …>…</svg></div>
//
// If it cannot be rendered, the fence stays a code block followed by a
// <p class="diagram-error"> note.

var (
	md     = newGoldmark()
	policy = newPolicy()
)

// Render converts markdown to sanitized HTML. Raw HTML in the source is
// dropped rather than passed through.
func Render(src string) (Rendered, error) {
	return renderDocument(src, true, false)
}

// renderDocument renders src. With slides, heading ids never take the form
// slide-N, which RenderSlides gives its sections.
func renderDocument(src string, components, slides bool) (Rendered, error) {
	return renderWithOptions(src, renderOptions{components: components, slides: slides})
}

type renderOptions struct {
	components, slides, markdown, deriveTitle bool
}

// RenderMarkdown renders a Markdown file. When deriveTitle is true, the
// leading h1 is validated as a title. It remains in the preview body.
// Findings do not prevent rendering, so stored source can always be read.
func RenderMarkdown(src string, deriveTitle bool) (Rendered, error) {
	return renderWithOptions(src, renderOptions{markdown: true, deriveTitle: deriveTitle})
}

func renderWithOptions(src string, opts renderOptions) (Rendered, error) {
	a := newAnalysis(src, opts)
	source := []byte(src)
	var props []property
	if opts.markdown {
		source, props = readProperties(source, a)
	}
	doc, ok := parseDocument(source, opts.slides, a)
	if !ok {
		return tooLarge(src), nil
	}
	result := Rendered{}
	if leading := firstHeading(doc); leading != nil {
		result.LeadingTitle = nodeText(leading, source)
		if opts.deriveTitle && utf8.RuneCountInString(result.LeadingTitle) > MaxTitleRunes {
			a.add(leading.Pos(), "title-length", Error, fmt.Sprintf("Shorten the leading heading to %d characters or supply a separate title.", MaxTitleRunes))
		}
	}
	diagrams := mermaidSources(doc, source)
	body, err := renderBounded(source, doc)
	if errors.Is(err, errTooLarge) {
		return tooLarge(src), nil
	}
	if err != nil {
		return Rendered{}, fmt.Errorf("markdown: render: %w", err)
	}
	out, headings := decorateDocument(renderProperties(props)+policy.Sanitize(body), !opts.slides)
	if len(out) > MaxHTMLBytes {
		return tooLarge(src), nil
	}
	result.Headings = headings
	if opts.components {
		out = embedComponents(out, componentSources(doc, source))
	}
	// Text keeps code (it is worth searching) but not diagram source, which
	// reads as noise in search snippets; the drawn diagram is not text.
	result.Text = plainText(out, textOptions{keepComponentCode: opts.markdown})
	result.Words = len(strings.Fields(result.Text))
	result.HTML = motionImages(embedDiagrams(out, diagrams, a))
	a.finish(&result)
	return result, nil
}

// parseDocument parses source; ok is false when its tables have more than
// MaxTableCells cells.
func parseDocument(source []byte, slides bool, a *analysis) (doc ast.Node, ok bool) {
	var ids parser.IDs = headingIDs{newUniqueIDs()}
	if slides {
		ids = slideIDs{ids}
	}
	pc := parser.NewContext(parser.WithIDs(ids))
	if a != nil {
		pc.Set(analysisKey, a)
	}
	doc = md.Parser().Parse(text.NewReader(source), parser.WithContext(pc))
	cells, _ := pc.Get(tableCellsKey).(int)
	return doc, cells <= MaxTableCells
}

// Lead returns the running text that opens rendered post HTML, for excerpts:
// like Rendered.Text, but without code blocks, diagrams (or their source when
// they failed to render) and footnotes. It stops reading once it holds more
// than n runes, so callers truncate it; n <= 0 reads the whole document.
func Lead(h string, n int) string {
	return plainText(h, textOptions{lead: true, limit: n})
}

// HighlightCSS returns chroma CSS rules for the named style (e.g. "github",
// "github-dark"); unknown names fall back to chroma's default style.
func HighlightCSS(style string) string {
	var b strings.Builder
	f := chromahtml.New(chromahtml.WithClasses(true))
	// strings.Builder never returns write errors.
	_ = f.WriteCSS(&b, styles.Get(style))
	return b.String()
}

func newGoldmark() goldmark.Markdown {
	blocks := parser.DefaultBlockParsers()
	for i, p := range blocks {
		if p.Value == parser.NewFencedCodeBlockParser() {
			blocks[i].Value = trackedFence{p.Value.(parser.BlockParser)}
		}
	}
	inlines := parser.DefaultInlineParsers()
	for i, p := range inlines {
		if p.Value == parser.NewLinkParser() {
			inlines[i].Value = trackedLink{p.Value.(parser.InlineParser)}
		}
	}
	return goldmark.New(
		goldmark.WithParser(parser.NewParser(
			parser.WithBlockParsers(blocks...),
			parser.WithInlineParsers(inlines...),
			parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
		)),
		goldmark.WithExtensions(
			extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
			extension.Strikethrough,
			extension.Linkify,
			extension.TaskList,
			extension.Footnote,
			highlighting.NewHighlighting(
				highlighting.WithFormatOptions(chromahtml.WithClasses(true)),
				highlighting.WithWrapperRenderer(codeWrapper),
			),
		),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
			parser.WithParagraphTransformers(util.Prioritized(alertParagraph{}, 50), util.Prioritized(countTableCells{}, 199)),
			parser.WithInlineParsers(util.Prioritized(unresolvedFootnote{}, 102)),
			parser.WithASTTransformers(util.Prioritized(lintDocument{}, 90), util.Prioritized(imageTransformer{}, 100)),
		),
		goldmark.WithRendererOptions(withAlerts()),
	)
}

var langRe = regexp.MustCompile(`^[A-Za-z0-9_+#.-]{1,40}$`)

func codeWrapper(w util.BufWriter, ctx highlighting.CodeBlockContext, entering bool) {
	if entering {
		_, _ = w.WriteString(`<div class="code-block"`)
		if lang, ok := ctx.Language(); ok && langRe.Match(lang) {
			_, _ = w.WriteString(` data-lang="`)
			_, _ = w.WriteString(html.EscapeString(string(lang)))
			_, _ = w.WriteString(`"`)
		}
		_, _ = w.WriteString(">")
		if !ctx.Highlighted() {
			_, _ = w.WriteString(`<pre class="chroma"><code>`)
		}
		return
	}
	if !ctx.Highlighted() {
		_, _ = w.WriteString("</code></pre>")
	}
	_, _ = w.WriteString("</div>\n")
}

// imageTransformer drops images whose source is not http(s) or /media/ (keeping
// their alt text inline) and marks the rest as lazy.
type imageTransformer struct{}

func (imageTransformer) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	var images []*ast.Image
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if img, ok := n.(*ast.Image); ok && entering {
			images = append(images, img)
		}
		return ast.WalkContinue, nil
	})
	for _, img := range images {
		if allowedImageURL(string(img.Destination)) {
			img.SetAttributeString("loading", []byte("lazy"))
			img.SetAttributeString("decoding", []byte("async"))
			continue
		}
		parent := img.Parent()
		if parent == nil {
			continue
		}
		for c := img.FirstChild(); c != nil; {
			next := c.NextSibling()
			parent.InsertBefore(parent, img, c)
			c = next
		}
		parent.RemoveChild(parent, img)
	}
}

var mediaPathRe = regexp.MustCompile(`^/media/[A-Za-z0-9._-]+$`)

func allowedImageURL(raw string) bool {
	return mediaPathRe.MatchString(raw) || httpURL(raw)
}

func httpURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// mermaidSources returns the source of each mermaid fence in document order,
// which is the order their code blocks appear in the HTML.
type mermaidSource struct {
	source string
	pos    int
}

func mermaidSources(doc ast.Node, source []byte) []mermaidSource {
	var out []mermaidSource
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		fence, ok := n.(*ast.FencedCodeBlock)
		if !ok || !entering || string(fence.Language(source)) != "mermaid" {
			return ast.WalkContinue, nil
		}
		out = append(out, mermaidSource{blockSource(fence, source), fence.Pos()})
		return ast.WalkSkipChildren, nil
	})
	return out
}

func blockSource(n ast.Node, source []byte) string {
	var b strings.Builder
	lines := n.Lines()
	for i := range lines.Len() {
		seg := lines.At(i)
		b.Write(seg.Value(source))
	}
	return b.String()
}

// mermaidBlock opens a mermaid fence's code block in sanitized HTML. Raw HTML
// in posts is dropped, so only a mermaid fence produces it.
const mermaidBlock = `<div class="code-block" data-lang="mermaid">`

const diagramError = `<p class="diagram-error">This diagram could not be rendered; showing its Mermaid source.</p>` + "\n"

// diagramFontSize matches the design's 14px diagram labels.
const diagramFontSize = 14

// embedDiagrams replaces each mermaid code block in sanitized HTML with its
// Ondine SVG. The SVG is inserted after sanitizing: Ondine escapes labels and
// drops script URLs, and bluemonday cannot keep SVG.
func embedDiagrams(h string, sources []mermaidSource, a *analysis) string {
	if len(sources) == 0 || strings.Count(h, mermaidBlock) != len(sources) {
		return h
	}
	var b strings.Builder
	for i, src := range sources {
		start := strings.Index(h, mermaidBlock)
		n := strings.Index(h[start:], "</div>")
		if n < 0 {
			break
		}
		end := start + n + len("</div>")
		b.WriteString(h[:start])
		if svg, err := diagramHTML(src.source, i+1); err == nil {
			b.WriteString(svg)
		} else {
			a.add(src.pos, "mermaid", Error, "Fix the Mermaid diagram syntax or use a plain text fence.")
			b.WriteString(h[start:end])
			b.WriteString("\n")
			b.WriteString(diagramError)
		}
		h = strings.TrimPrefix(h[end:], "\n")
	}
	b.WriteString(h)
	return b.String()
}

func diagramHTML(src string, n int) (string, error) {
	res, err := diagram.Render(src, diagram.Options{IDPrefix: fmt.Sprintf("ondine-%d", n), FontSize: diagramFontSize})
	if err != nil {
		return "", err
	}
	return `<div class="ondine-diagram" data-ondine-diagram="` + html.EscapeString(res.Type) + `">` +
		diagramLinks(res.SVG) + "</div>\n", nil
}

var (
	svgLink = regexp.MustCompile(`<a [^>]*>|</a>`)
	svgHref = regexp.MustCompile(` href="([^"]*)"`)
)

// diagramLinks keeps http(s) links in a diagram, opened like other external
// post links, and unwraps the rest (relative, fragment, mailto). Ondine
// writes well-formed SVG with double-quoted attributes and never nests links.
func diagramLinks(svg string) string {
	var kept []bool
	return svgLink.ReplaceAllStringFunc(svg, func(tag string) string {
		if tag == "</a>" {
			if len(kept) == 0 {
				return ""
			}
			keep := kept[len(kept)-1]
			kept = kept[:len(kept)-1]
			if keep {
				return tag
			}
			return ""
		}
		m := svgHref.FindStringSubmatch(tag)
		if m == nil || !httpURL(html.UnescapeString(m[1])) {
			kept = append(kept, false)
			return ""
		}
		kept = append(kept, true)
		return `<a href="` + m[1] + `" target="_blank" rel="nofollow noopener">`
	})
}

func newPolicy() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowURLSchemes("http", "https", "mailto")
	p.RequireParseableURLs(true)
	p.AllowRelativeURLs(true)
	p.RequireNoFollowOnLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)

	p.AllowElements(
		"p", "br", "hr", "span", "div", "blockquote",
		"h1", "h2", "h3", "h4", "h5", "h6",
		"ul", "ol", "li", "dl", "dt", "dd",
		"strong", "em", "b", "i", "del", "s", "ins", "sub", "sup", "kbd", "mark", "abbr",
		"code", "pre",
		"table", "thead", "tbody", "tfoot", "tr", "th", "td",
	)
	p.AllowAttrs("id").Matching(renderedID).Globally()
	// Free text; bluemonday escapes attribute values on output.
	p.AllowAttrs("title").Globally()
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^[A-Za-z0-9_ -]{1,128}$`)).
		OnElements("span", "pre", "code", "div", "a", "sup", "li", "ul", "ol")
	p.AllowAttrs("data-lang").Matching(langRe).OnElements("div")
	p.AllowAttrs("tabindex").Matching(regexp.MustCompile(`^0$`)).OnElements("pre")
	p.AllowAttrs("role").Matching(regexp.MustCompile(`^doc-(noteref|endnotes|backlink)$`)).OnElements("a", "div")
	p.AllowAttrs("start").Matching(bluemonday.Integer).OnElements("ol")
	p.AllowAttrs("align").Matching(regexp.MustCompile(`^(left|center|right)$`)).OnElements("th", "td")

	p.AllowAttrs("href").OnElements("a")

	p.AllowAttrs("src").Matching(regexp.MustCompile(`^(https?://\S+|/media/[A-Za-z0-9._-]+)$`)).OnElements("img")
	p.AllowAttrs("alt").OnElements("img")
	p.AllowAttrs("width", "height").Matching(bluemonday.NumberOrPercent).OnElements("img")
	p.AllowAttrs("loading").Matching(regexp.MustCompile(`^lazy$`)).OnElements("img")
	p.AllowAttrs("decoding").Matching(regexp.MustCompile(`^async$`)).OnElements("img")

	// Task list checkboxes only; goldmark always renders them disabled.
	p.AllowAttrs("type").Matching(regexp.MustCompile(`^checkbox$`)).OnElements("input")
	p.AllowAttrs("checked", "disabled").Matching(regexp.MustCompile(`^(|checked|disabled)$`)).OnElements("input")
	return p
}

var blockElements = map[string]bool{
	"p": true, "br": true, "hr": true, "div": true, "blockquote": true, "pre": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"ul": true, "ol": true, "li": true, "dl": true, "dt": true, "dd": true,
	"table": true, "tr": true, "th": true, "td": true, "img": true,
}

// textOptions selects what plainText keeps.
type textOptions struct {
	lead              bool // running text only: skip code blocks, diagrams and footnotes
	limit             int  // stop once the text holds more than limit runes; 0 reads all
	keepComponentCode bool // component-looking fences are regular code in Markdown files
}

// skipped reports whether plainText leaves out the element that starts with
// this tag, and everything inside it. Footnote reference numbers and
// back-reference arrows never count as text, nor does a mermaid fence's
// source, nor a chart's drawing, legend or table toggle (its title,
// description and data table do count); Lead also leaves out code, diagrams,
// their error notes, charts and the footnotes section.
func (o textOptions) skipped(name, class, lang string) bool {
	classes := strings.Fields(class)
	switch {
	case name == "template":
		return true
	case name == "div" && !o.keepComponentCode && postcomponent.IsKind(lang):
		return true
	case slices.Contains(classes, "post-chart__svg"), slices.Contains(classes, "post-chart__legend"), slices.Contains(classes, "post-chart__summary"):
		return true
	case name == "sup", name == "a" && (slices.Contains(classes, "footnote-backref") || slices.Contains(classes, "heading-anchor")):
		return true
	case name == "div" && slices.Contains(classes, "md-alert__title"):
		return true
	case name == "div" && lang == "mermaid":
		return true
	case !o.lead:
		return false
	case name == "pre", name == "p" && slices.Contains(classes, "diagram-error"):
		return true
	case name == "div":
		return slices.Contains(classes, "ondine-diagram") || slices.Contains(classes, "footnotes")
	case name == "figure":
		return slices.Contains(classes, "post-chart")
	}
	return false
}

// plainText extracts visible text from sanitized HTML, separating blocks.
// Table cells in a row are joined with " · ", rows with "; ", and a table
// ends with a full stop, so excerpts and search snippets keep its structure.
// Elements o skips are left out so they do not leak into excerpts and search
// snippets, and C0 control characters are dropped (search uses some as
// snippet delimiters).
func plainText(h string, o textOptions) string {
	var b bytes.Buffer
	collapse := func() string {
		return strings.Join(strings.Fields(strings.Map(dropControl, b.String())), " ")
	}
	// sep replaces trailing whitespace with a separator, so cell text and
	// separators join without stray spaces.
	sep := func(s string) {
		b.Truncate(len(bytes.TrimRight(b.Bytes(), " \t\n\r")))
		b.WriteString(s)
	}
	z := nethtml.NewTokenizer(strings.NewReader(h))
	skipTag, skipDepth := "", 0
	rowsSeen, cellsSeen := 0, 0 // in the current table / row
	for {
		tt := z.Next()
		switch tt {
		case nethtml.ErrorToken:
			// io.EOF or malformed input: either way return what was read.
			return collapse()
		case nethtml.TextToken:
			if skipDepth > 0 {
				continue
			}
			b.Write(z.Text())
			// Collapsing only shrinks the text, so count raw runes first.
			if o.limit > 0 && utf8.RuneCount(b.Bytes()) > o.limit {
				if s := collapse(); utf8.RuneCountInString(s) > o.limit {
					return s
				}
			}
		case nethtml.StartTagToken, nethtml.EndTagToken, nethtml.SelfClosingTagToken:
			nameBytes, hasAttr := z.TagName()
			name := string(nameBytes)
			var alt, class, lang string
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				switch string(k) {
				case "alt":
					alt = string(v)
				case "class":
					class = string(v)
				case "data-lang":
					lang = string(v)
				}
			}
			if skipDepth > 0 {
				if name == skipTag && tt == nethtml.StartTagToken {
					skipDepth++
				} else if name == skipTag && tt == nethtml.EndTagToken {
					skipDepth--
				}
				continue
			}
			if tt == nethtml.StartTagToken && o.skipped(name, class, lang) {
				skipTag, skipDepth = name, 1
				continue
			}
			if tt == nethtml.StartTagToken {
				switch name {
				case "table":
					rowsSeen = 0
				case "tr":
					if rowsSeen > 0 {
						sep("; ")
					}
					rowsSeen++
					cellsSeen = 0
				case "th", "td":
					if cellsSeen > 0 {
						sep(" · ")
					}
					cellsSeen++
				}
			}
			if tt == nethtml.EndTagToken {
				switch name {
				case "tr": // drop the separator left by trailing empty cells
					b.Truncate(len(bytes.TrimRight(b.Bytes(), " \t\n\r·")))
				case "table":
					sep("")
					if t := b.Bytes(); len(t) > 0 && !bytes.ContainsAny(t[len(t)-1:], ".!?:;") {
						b.WriteByte('.')
					}
				}
			}
			if name == "img" && alt != "" {
				b.WriteByte(' ')
				b.WriteString(alt)
			}
			if blockElements[name] {
				b.WriteByte(' ')
			}
		}
	}
}

// dropControl removes C0 control characters other than tab, newline and
// carriage return.
func dropControl(r rune) rune {
	if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
		return -1
	}
	return r
}
