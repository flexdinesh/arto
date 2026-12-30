package markdown

import (
	"embed"
	"html"
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	nethtml "golang.org/x/net/html"
)

// Heading describes a rendered heading in document order.
type Heading struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Level int    `json:"level"`
}

// LeadingHeading finds the first h1 when it opens a Markdown file's content.
// A file with no leading h1 returns a zero Heading.
func LeadingHeading(src string) Heading {
	source, _ := readProperties([]byte(src), nil)
	doc, _ := parseDocument(source, false, nil)
	if h := firstHeading(doc); h != nil {
		return describeHeading(h, source)
	}
	return Heading{}
}

// LeadingRenderedHeading reads an opening H1 from sanitized page HTML
// or from the first non-empty rendered slide.
func LeadingRenderedHeading(body string, slides bool) string {
	if slides {
		_, body, _ = strings.Cut(body, slideOpen)
		_, body, _ = strings.Cut(body, ">")
	}
	body = strings.TrimSpace(body)
	z := nethtml.NewTokenizer(strings.NewReader(body))
	if z.Next() != nethtml.StartTagToken {
		return ""
	}
	tag, _ := z.TagName()
	if string(tag) != "h1" {
		return ""
	}
	end := len(z.Raw())
	for tt := z.Next(); tt != nethtml.ErrorToken; tt = z.Next() {
		end += len(z.Raw())
		if tt == nethtml.EndTagToken {
			tag, _ := z.TagName()
			if string(tag) == "h1" {
				return plainText(body[:end], textOptions{})
			}
		}
	}
	return ""
}

func firstHeading(doc ast.Node) *ast.Heading {
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if n.Kind() == ast.KindLinkReferenceDefinition || n.Kind() == extast.KindFootnoteList {
			continue
		}
		if h, ok := n.(*ast.Heading); ok && h.Level == 1 {
			return h
		}
		break
	}
	return nil
}

func describeHeading(heading *ast.Heading, source []byte) Heading {
	value, _ := heading.AttributeString("id")
	id, _ := value.([]byte)
	return Heading{ID: string(id), Text: nodeText(heading, source), Level: heading.Level}
}

func nodeText(n ast.Node, source []byte) string {
	var b strings.Builder
	// Goldmark's built-in renderers write only to b, which cannot fail.
	_ = md.Renderer().Render(&b, source, n)
	return plainText(policy.Sanitize(b.String()), textOptions{})
}

const alertAttr = "arto-alert"

var alertMarker = regexp.MustCompile(`^\[!([a-zA-Z][a-zA-Z0-9_-]*)\]$`)

type alertStyle struct{ label, icon string }

var alertStyles = map[string]alertStyle{
	"note":      {"Note", "info"},
	"tip":       {"Tip", "lightbulb"},
	"important": {"Important", "circle-alert"},
	"warning":   {"Warning", "triangle-alert"},
	"caution":   {"Caution", "octagon-alert"},
}

// alertParagraph consumes a GitHub alert marker ahead of inline parsing.
// This keeps the body intact even when it contains code or nested blocks.
type alertParagraph struct{}

func (alertParagraph) Transform(p *ast.Paragraph, r text.Reader, pc parser.Context) {
	quote, ok := p.Parent().(*ast.Blockquote)
	if !ok || p.PreviousSibling() != nil || p.Lines().Len() == 0 {
		return
	}
	if _, ok := quote.AttributeString(alertAttr); ok {
		return
	}
	segment := p.Lines().At(0)
	m := alertMarker.FindStringSubmatch(strings.TrimSpace(string(segment.Value(r.Source()))))
	if m == nil {
		return
	}
	kind := strings.ToLower(m[1])
	if _, ok := alertStyles[kind]; !ok {
		if a := diagnostics(pc); a != nil {
			a.add(segment.Start, "alert-unknown", Warning, "Choose NOTE, TIP, IMPORTANT, WARNING or CAUTION, or remove the marker.")
		}
		return
	}
	quote.SetAttributeString(alertAttr, kind)
	if p.Lines().Len() == 1 {
		quote.RemoveChild(quote, p)
		return
	}
	p.Lines().SetSliced(1, p.Lines().Len())
	p.SetPos(p.Lines().At(0).Start)
}

type alertRenderer struct{}

func withAlerts() renderer.Option {
	return renderer.WithNodeRenderers(util.Prioritized(alertRenderer{}, 500))
}

func (alertRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindBlockquote, renderQuote)
}

func renderQuote(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	value, _ := n.AttributeString(alertAttr)
	kind, _ := value.(string)
	style, alert := alertStyles[kind]
	switch {
	case alert && entering:
		_, _ = w.WriteString(`<div class="md-alert md-alert--` + kind + `"><div class="md-alert__title">` + style.label + "</div>\n")
	case alert:
		_, _ = w.WriteString("</div>\n")
	case entering:
		_, _ = w.WriteString("<blockquote>\n")
	default:
		_, _ = w.WriteString("</blockquote>\n")
	}
	return ast.WalkContinue, nil
}

// Trusted copies of UI icons (internal/ui/icons/arto) are added after
// sanitizing.
//
//go:embed icons/*.svg
var icons embed.FS

func iconSVG(name string) string {
	svg, _ := icons.ReadFile("icons/" + name + ".svg")
	return strings.Replace(string(svg), "<svg", `<svg aria-hidden="true" focusable="false"`, 1)
}

var renderedID = regexp.MustCompile(`^[\p{L}\p{N}:_.-]{1,128}$`)

// Keep Goldmark's normal IDs and shorten only those that sanitizing would
// drop. Regenerating from the prefix reserves the ID and handles collisions.
type headingIDs struct{ parser.IDs }

func (ids headingIDs) Generate(value []byte, kind ast.NodeKind) []byte {
	id := ids.IDs.Generate(value, kind)
	if len(id) > 128 {
		return ids.IDs.Generate(id[:120], kind)
	}
	return id
}

// decorateDocument inserts alert icons and, with permalinks, heading links
// into already sanitized HTML. Raw HTML and code cannot introduce the generated
// markup. Slides leave permalinks out: the outline links to each slide.
func decorateDocument(h string, permalinks bool) (string, []Heading) {
	z := nethtml.NewTokenizer(strings.NewReader(h))
	var b strings.Builder
	var headings []Heading
	var current Heading
	var headingStart int
	var icon string
	for tt := z.Next(); tt != nethtml.ErrorToken; tt = z.Next() {
		raw := string(z.Raw())
		switch tt {
		case nethtml.StartTagToken:
			t := z.Token()
			if level := htmlHeadingLevel(t.Data); level != 0 {
				current, headingStart = Heading{ID: attribute(t, "id"), Level: level}, b.Len()
			}
			if t.Data == "div" {
				class := attribute(t, "class")
				if kind, ok := strings.CutPrefix(class, "md-alert md-alert--"); ok {
					icon = alertStyles[kind].icon
				}
				if class == "md-alert__title" && icon != "" {
					raw += iconSVG(icon)
					icon = ""
				}
			}
		case nethtml.EndTagToken:
			name, _ := z.TagName()
			if level := htmlHeadingLevel(string(name)); level != 0 && level == current.Level {
				current.Text = plainText(b.String()[headingStart:], textOptions{})
				headings = append(headings, current)
				if permalinks && renderedID.MatchString(current.ID) {
					label := "Link to heading"
					if current.Text != "" {
						label = "Link to " + current.Text
					}
					b.WriteString(`<a class="heading-anchor" href="#` + html.EscapeString(current.ID) + `" aria-label="` + html.EscapeString(label) + `">` + iconSVG("link") + `</a>`)
				}
				current = Heading{}
			}
		}
		b.WriteString(raw)
	}
	return b.String(), headings
}

func htmlHeadingLevel(tag string) int {
	if len(tag) == 2 && tag[0] == 'h' && tag[1] >= '1' && tag[1] <= '6' {
		return int(tag[1] - '0')
	}
	return 0
}

func attribute(t nethtml.Token, key string) string {
	for _, a := range t.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
