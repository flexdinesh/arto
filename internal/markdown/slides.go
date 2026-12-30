package markdown

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	nethtml "golang.org/x/net/html"
)

// Rendered slides look like:
//
//	<div class="slides" data-slides>
//	<section class="slide" id="slide-1" aria-label="Slide 1 of 2" data-layout="cover" data-slide-title="Intro">…</section>
//	<section class="slide" id="slide-2" aria-label="Slide 2 of 2" data-layout="quote">…</section>
//	</div>
//
// Sections are split at top-level thematic breaks (--- on its own line);
// a break inside a list, blockquote or footnote stays a rule.

// slideOpen starts every slide section; SlideCount counts it. Authored
// markup cannot produce it: raw HTML is dropped and code is escaped.
const slideOpen = `<section class="slide" `

// RenderSlides renders src like Render and splits the result into slides at
// top-level thematic breaks. Empty slides are dropped and the rest numbered
// from 1; Rendered.Slides counts them.
func RenderSlides(src string) (Rendered, error) {
	r, err := renderDocument(src, true, true)
	if err != nil {
		return Rendered{}, err
	}
	if r.TooLarge {
		return r, nil
	}
	r.HTML, r.Slides = splitSlides(r.HTML)
	return r, nil
}

// SlideCount returns the number of slides in HTML from RenderSlides, or 0.
func SlideCount(h string) int { return strings.Count(h, slideOpen) }

var slideIDRe = regexp.MustCompile(`^slide-[0-9]+$`)

// slideIDs keeps generated heading ids clear of the slide-N section ids: a
// heading "Slide 2" gets slide-2-1 instead. Regenerating from the refused id,
// not the heading, ends the loop: "Slide" repeated would yield slide-1,
// slide-2 and so on forever.
type slideIDs struct{ parser.IDs }

func (s slideIDs) Generate(value []byte, kind ast.NodeKind) []byte {
	id := s.IDs.Generate(value, kind)
	for slideIDRe.Match(id) {
		id = s.IDs.Generate(id, kind)
	}
	return id
}

// voidElements have no end tag, so they never open a nesting level.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true,
}

// splitSlides wraps the parts of rendered HTML between top-level <hr>s in
// numbered slide sections, dropping the rules and the empty parts.
func splitSlides(h string) (string, int) {
	type part struct{ body, layout, title string }
	var parts []part
	var blocks []slideBlock
	var blockStart int
	var cur strings.Builder
	flush := func() {
		if body := strings.TrimSpace(cur.String()); body != "" {
			p := part{body: body, layout: slideLayout(blocks, len(parts) == 0)}
			for _, block := range blocks {
				if htmlHeadingLevel(block.tag) != 0 {
					p.title = plainText(block.body, textOptions{})
					break
				}
			}
			parts = append(parts, p)
		}
		blocks = blocks[:0]
		cur.Reset()
	}
	depth := 0
	z := nethtml.NewTokenizer(strings.NewReader(h))
	for {
		tt := z.Next()
		if tt == nethtml.ErrorToken {
			break
		}
		raw := z.Raw()
		switch tt {
		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			name, _ := z.TagName()
			if string(name) == "hr" && depth == 0 {
				flush()
				continue
			}
			if depth == 0 {
				blockStart = cur.Len()
				blocks = append(blocks, slideBlock{tag: string(name)})
			}
			if tt == nethtml.StartTagToken && !voidElements[string(name)] {
				depth++
			}
		case nethtml.EndTagToken:
			depth = max(0, depth-1)
		}
		cur.Write(raw)
		if depth == 0 && len(blocks) > 0 && tt != nethtml.TextToken {
			blocks[len(blocks)-1].body = cur.String()[blockStart:]
		}
	}
	flush()
	var b strings.Builder
	b.WriteString("<div class=\"slides\" data-slides>\n")
	for i, p := range parts {
		fmt.Fprintf(&b, `%sid="slide-%d" aria-label="Slide %d of %d" data-layout="%s"`, slideOpen, i+1, i+1, len(parts), p.layout)
		if p.title != "" {
			fmt.Fprintf(&b, ` data-slide-title="%s"`, html.EscapeString(p.title))
		}
		fmt.Fprintf(&b, ">\n%s\n</section>\n", p.body)
	}
	b.WriteString("</div>\n")
	return b.String(), len(parts)
}

type slideBlock struct{ tag, body string }

// Only a single direct block, optionally preceded by a heading, gets a
// specialized layout. Nested blocks belong to their enclosing list, quote,
// component or other container.
func slideLayout(blocks []slideBlock, first bool) string {
	headed := len(blocks) > 0 && htmlHeadingLevel(blocks[0].tag) != 0
	if headed {
		blocks = blocks[1:]
		if len(blocks) == 0 {
			return "section"
		}
	}
	if len(blocks) != 1 {
		return "standard"
	}
	block := blocks[0]
	switch block.tag {
	case "ul", "ol":
		if headed {
			return "content"
		}
	case "blockquote":
		return "quote"
	case "pre":
		return "code"
	case "div", "figure", "p":
		z := nethtml.NewTokenizer(strings.NewReader(block.body))
		z.Next()
		switch attribute(z.Token(), "class") {
		case "code-block":
			return "code"
		case "post-chart", "post-svg", "ondine-diagram":
			return "visual"
		case "":
			if block.tag == "p" {
				return paragraphLayout(z, block.body, first && headed)
			}
		}
	}
	return "standard"
}

// A picture or link may wrap the image. Its alt text is not a caption.
func paragraphLayout(z *nethtml.Tokenizer, body string, cover bool) string {
	images, hasText := 0, false
	for tt := z.Next(); tt != nethtml.ErrorToken; tt = z.Next() {
		switch tt {
		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			if name, _ := z.TagName(); string(name) == "img" {
				images++
			}
		case nethtml.TextToken:
			if strings.TrimSpace(string(z.Text())) != "" {
				hasText = true
			}
		}
	}
	if images == 1 && !hasText {
		return "visual"
	}
	if cover && images == 0 {
		const maxSubtitleRunes = 160
		subtitle := plainText(body, textOptions{})
		if subtitle != "" && utf8.RuneCountInString(subtitle) <= maxSubtitleRunes {
			return "cover"
		}
	}
	return "standard"
}
