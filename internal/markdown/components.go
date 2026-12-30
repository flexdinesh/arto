package markdown

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	nethtml "golang.org/x/net/html"
	"html"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"github.com/flexdinesh/arto/internal/chart"
	"github.com/flexdinesh/arto/internal/postcomponent"
	"github.com/flexdinesh/arto/internal/svgimage"
)

type componentSource struct{ kind, source string }

func componentSources(doc ast.Node, source []byte) []componentSource {
	var out []componentSource
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		fence, ok := n.(*ast.FencedCodeBlock)
		if !ok || !entering {
			return ast.WalkContinue, nil
		}
		kind := string(fence.Language(source))
		if !postcomponent.IsKind(kind) {
			return ast.WalkContinue, nil
		}
		var b strings.Builder
		for i := range fence.Lines().Len() {
			seg := fence.Lines().At(i)
			b.Write(seg.Value(source))
		}
		out = append(out, componentSource{kind, b.String()})
		return ast.WalkSkipChildren, nil
	})
	return out
}

// ValidateComponents is strict on writes. Render itself is deliberately
// tolerant so previously saved source cannot prevent startup rerendering.
func ValidateComponents(source string) error {
	b := []byte(source)
	blocks := componentSources(md.Parser().Parse(text.NewReader(b)), b)
	if len(blocks) > postcomponent.MaxPerPost {
		return fmt.Errorf("at most %d component fences per post", postcomponent.MaxPerPost)
	}
	for i, block := range blocks {
		d, err := postcomponent.Parse(block.kind, block.source)
		if err != nil {
			return fmt.Errorf("component %d (%s): %w", i+1, block.kind, err)
		}
		if d.Chart != nil {
			continue // a chart's fallback is its generated data table
		}
		fallback := []byte(d.FallbackMarkdown)
		if len(componentSources(md.Parser().Parse(text.NewReader(fallback)), fallback)) != 0 {
			return fmt.Errorf("component %d fallback_markdown: nested components are unsupported", i+1)
		}
		if r, err := renderDocument(d.FallbackMarkdown, false, false); err != nil || r.Words == 0 {
			return fmt.Errorf("component %d fallback_markdown: must contain readable text", i+1)
		}
	}
	return nil
}

func embedComponents(h string, sources []componentSource) string {
	for i, block := range sources {
		open := `<div class="code-block" data-lang="` + block.kind + `">`
		start := strings.Index(h, open)
		if start < 0 {
			continue
		}
		end := strings.Index(h[start:], "</div>")
		if end < 0 {
			continue
		}
		end += start + len("</div>")
		replacement := `<p class="component-error">This section could not be rendered.</p>`
		if i < postcomponent.MaxPerPost {
			if d, err := postcomponent.Parse(block.kind, block.source); err == nil {
				if d.Chart != nil {
					replacement = chartHTML(*d.Chart, fmt.Sprintf("chart-%d", i+1))
				} else if fallback, err := renderDocument(d.FallbackMarkdown, false, false); err == nil {
					replacement = componentHTML(block.kind, d, namespaceFallback(fallback.HTML, fmt.Sprintf("component-%d-", i+1)))
				}
			}
		}
		h = h[:start] + replacement + h[end:]
	}
	return h
}

// Each fallback is rendered independently. Prefix generated heading/footnote
// IDs so links cannot jump into another fallback or the outer page.
func namespaceFallback(h, prefix string) string {
	ids := map[string]string{}
	z := nethtml.NewTokenizer(strings.NewReader(h))
	for z.Next() != nethtml.ErrorToken {
		for _, a := range z.Token().Attr {
			if a.Key == "id" {
				ids[a.Val] = prefix + a.Val
			}
		}
	}
	z = nethtml.NewTokenizer(strings.NewReader(h))
	var out strings.Builder
	for {
		tt := z.Next()
		if tt == nethtml.ErrorToken {
			break
		}
		raw := string(z.Raw())
		if tt == nethtml.StartTagToken || tt == nethtml.SelfClosingTagToken {
			t := z.Token()
			changed := false
			for i, a := range t.Attr {
				if a.Key == "id" {
					t.Attr[i].Val = ids[a.Val]
					changed = true
				}
				if a.Key == "href" && strings.HasPrefix(a.Val, "#") {
					if target, ok := ids[strings.TrimPrefix(a.Val, "#")]; ok {
						t.Attr[i].Val = "#" + target
						changed = true
					}
				}
			}
			if changed {
				raw = t.String()
			}
		}
		out.WriteString(raw)
	}
	return out.String()
}

func componentHTML(kind string, d postcomponent.Definition, fallback string) string {
	title := `<p class="post-component__title">` + html.EscapeString(d.Title) + `</p>`
	if kind == postcomponent.SVG {
		img, err := svgimage.Parse([]byte(d.SVG))
		if err != nil {
			return fallback
		}
		encode := func(b []byte) string { return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(b) }
		return `<figure class="post-svg">` + title + `<picture><source media="(prefers-reduced-motion: reduce)" srcset="` + encode(img.Static) + `"><img src="` + encode(img.Animated) + `" alt="` + html.EscapeString(d.Title) + `" width="` + fmt.Sprint(img.Width) + `" height="` + fmt.Sprint(img.Height) + `" loading="lazy" decoding="async"></picture><figcaption>` + fallback + `</figcaption></figure>`
	}
	payload, _ := json.Marshal(d) // Definition has only JSON primitives.
	return `<section class="post-component" data-post-component>` + title +
		`<div class="post-component__fallback">` + fallback + `</div>` +
		`<template class="post-component__payload">` + html.EscapeString(string(payload)) + `</template>` +
		`<div class="post-component__mount"></div></section>`
}

// chartHTML frames a chart's SVG with its title, legend, description and a
// data table, the chart's text fallback. Like diagrams, it is inserted after
// sanitizing: bluemonday cannot keep SVG, and every value here is escaped.
func chartHTML(s chart.Spec, id string) string {
	var b strings.Builder
	b.WriteString(`<figure class="post-chart"><p class="post-component__title">` + html.EscapeString(s.Title) + `</p>`)
	if series := s.Series(); len(series) > 0 {
		b.WriteString(`<ul class="post-chart__legend" aria-label="` + html.EscapeString(s.Color.Label()) + `">`)
		for i, name := range series {
			fmt.Fprintf(&b, `<li><span class="post-chart__swatch post-chart__s%d" aria-hidden="true"></span>%s</li>`, i+1, html.EscapeString(name))
		}
		b.WriteString(`</ul>`)
	}
	b.WriteString(`<div class="post-chart__plot">` + chart.Render(s, chart.Options{IDPrefix: id}) + `</div>`)
	if s.Description != "" {
		b.WriteString(`<p class="post-chart__description">` + html.EscapeString(s.Description) + `</p>`)
	}
	t := s.Table()
	b.WriteString(`<details class="post-chart__data"><summary class="post-chart__summary">Data</summary><table><thead><tr>`)
	align := func(numeric bool) string {
		if numeric {
			return ` align="right"`
		}
		return ""
	}
	for _, c := range t.Columns {
		b.WriteString(`<th` + align(c.Numeric) + `>` + html.EscapeString(c.Title) + `</th>`)
	}
	b.WriteString(`</tr></thead><tbody>`)
	for _, row := range t.Rows {
		b.WriteString(`<tr>`)
		for i, cell := range row {
			b.WriteString(`<td` + align(t.Columns[i].Numeric) + `>` + html.EscapeString(cell) + `</td>`)
		}
		b.WriteString(`</tr>`)
	}
	b.WriteString(`</tbody></table></details></figure>`)
	return b.String()
}

// motionImages adds a native, no-JS reduced-motion source for local SVG
// uploads. All other serialized markup stays byte-for-byte intact.
func motionImages(h string) string {
	z := nethtml.NewTokenizer(strings.NewReader(h))
	var out strings.Builder
	pictureDepth := 0
	for {
		tt := z.Next()
		if tt == nethtml.ErrorToken {
			break
		}
		raw := string(z.Raw())
		if tt == nethtml.StartTagToken || tt == nethtml.SelfClosingTagToken || tt == nethtml.EndTagToken {
			t := z.Token()
			if t.Data == "picture" {
				if tt == nethtml.StartTagToken {
					pictureDepth++
				} else if tt == nethtml.EndTagToken {
					pictureDepth = max(0, pictureDepth-1)
				}
			}
			if t.Data == "img" && pictureDepth == 0 {
				for _, a := range t.Attr {
					if a.Key == "src" {
						if static := svgimage.StaticURL(a.Val); static != "" {
							raw = `<picture><source media="(prefers-reduced-motion: reduce)" srcset="` + html.EscapeString(static) + `">` + raw + `</picture>`
						}
					}
				}
			}
		}
		out.WriteString(raw)
	}
	return out.String()
}
