package markdown

import (
	"fmt"
	"strings"
	"testing"

	nethtml "golang.org/x/net/html"

	"github.com/flexdinesh/arto/internal/postcomponent"
)

func renderSlides(t *testing.T, src string) Rendered {
	t.Helper()
	r, err := RenderSlides(src)
	if err != nil {
		t.Fatalf("RenderSlides: %v", err)
	}
	return r
}

// slide is one rendered section: its attributes and inner HTML.
type slide struct {
	id, label, class, inner, layout, title string
}

// slidesOf parses the deck markup, failing unless it is one
// <div class="slides" data-slides> holding only slide sections.
func slidesOf(t *testing.T, h string) []slide {
	t.Helper()
	doc, err := nethtml.Parse(strings.NewReader(h))
	if err != nil {
		t.Fatal(err)
	}
	var deck *nethtml.Node
	var find func(*nethtml.Node)
	find = func(n *nethtml.Node) {
		if n.Type == nethtml.ElementNode && n.Data == "div" && attr(n, "class") == "slides" {
			deck = n
			return
		}
		for c := n.FirstChild; c != nil && deck == nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	if deck == nil || !hasAttr(deck, "data-slides") {
		t.Fatalf("no slides deck in %s", h)
	}
	var out []slide
	for c := deck.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == nethtml.TextNode && strings.TrimSpace(c.Data) == "" {
			continue
		}
		if c.Type != nethtml.ElementNode || c.Data != "section" {
			t.Fatalf("deck child %q is not a section: %s", c.Data, h)
		}
		var inner strings.Builder
		for k := c.FirstChild; k != nil; k = k.NextSibling {
			if err := nethtml.Render(&inner, k); err != nil {
				t.Fatal(err)
			}
		}
		out = append(out, slide{
			id: attr(c, "id"), label: attr(c, "aria-label"), class: attr(c, "class"), inner: inner.String(),
			layout: attr(c, "data-layout"), title: attr(c, "data-slide-title"),
		})
	}
	return out
}

func attr(n *nethtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *nethtml.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func TestRenderSlidesSplitsAtTopLevelBreaks(t *testing.T) {
	t.Parallel()
	r := renderSlides(t, "## One\n\nfirst\n\n---\n\n## Two\n\nsecond\n\n***\n\nthird")
	got := slidesOf(t, r.HTML)
	if len(got) != 3 || r.Slides != 3 {
		t.Fatalf("slides = %d (Slides %d), want 3: %s", len(got), r.Slides, r.HTML)
	}
	for i, s := range got {
		n := i + 1
		if s.class != "slide" || s.id != fmt.Sprintf("slide-%d", n) || s.label != fmt.Sprintf("Slide %d of 3", n) {
			t.Errorf("slide %d = %+v", n, s)
		}
		if strings.Contains(s.inner, "<hr") {
			t.Errorf("slide %d keeps the separator: %s", n, s.inner)
		}
	}
	if !strings.Contains(got[0].inner, "first") || !strings.Contains(got[1].inner, "second") || !strings.Contains(got[2].inner, "third") {
		t.Errorf("content in the wrong slides: %+v", got)
	}
	if SlideCount(r.HTML) != 3 {
		t.Errorf("SlideCount = %d, want 3", SlideCount(r.HTML))
	}
	if r.Text != "One first Two second third" || r.Words != 5 {
		t.Errorf("text = %q (%d words)", r.Text, r.Words)
	}
	if lead := Lead(r.HTML, 0); lead != "One first Two second third" {
		t.Errorf("Lead = %q", lead)
	}
}

func TestRenderSlidesKeepsNestedRules(t *testing.T) {
	t.Parallel()
	src := "intro\n\n- item\n\n  ---\n\n  more\n\n> quoted\n>\n> ---\n>\n> after\n\nnote[^1]\n\n[^1]: a footnote\n\n---\n\nlast"
	r := renderSlides(t, src)
	got := slidesOf(t, r.HTML)
	if len(got) != 2 {
		t.Fatalf("slides = %d, want 2: %s", len(got), r.HTML)
	}
	// The list's and blockquote's rules stay; the footnotes section (with its
	// own rule) closes the last slide.
	if n := strings.Count(got[0].inner, "<hr"); n != 2 {
		t.Errorf("first slide has %d nested rules, want 2: %s", n, got[0].inner)
	}
	if !strings.Contains(got[1].inner, "last") || !strings.Contains(got[1].inner, `class="footnotes"`) {
		t.Errorf("last slide = %s", got[1].inner)
	}
}

func TestSlideLayoutsAndTitles(t *testing.T) {
	t.Parallel()
	cases := []struct{ src, layout, title string }{
		{`# **Plan** &amp; " onload="x` + "\n\nShort introduction.", "cover", `Plan & " onload="x`},
		{"## Part one", "section", "Part one"},
		{"## Steps\n\n1. First\n2. Second", "content", "Steps"},
		{"> ## Nested\n>\n> Only a quote.", "quote", ""},
		{"## Plot\n\n![Chart](/media/chart.png)", "visual", "Plot"},
		{chartFence(chartSource), "visual", ""},
		{"```html\n<h1>Not a heading</h1>\n```", "code", ""},
		{"## More\n\nShort paragraph.", "standard", "More"},
		{"![Inline](/media/chart.png) with a caption", "standard", ""},
		{"> # Nested\n\nText\n\n## First *direct*\n\n# Last", "standard", "First direct"},
	}
	var parts []string
	for _, tc := range cases {
		parts = append(parts, tc.src)
	}
	r := renderSlides(t, "---\n\n"+strings.Join(parts, "\n\n---\n\n"))
	got := slidesOf(t, r.HTML)
	if len(got) != len(cases) || strings.Contains(r.HTML, `data-slide-title=""`) {
		t.Fatalf("unexpected slides: %s", r.HTML)
	}
	for i, tc := range cases {
		if got[i].layout != tc.layout || got[i].title != tc.title {
			t.Errorf("slide %d: got (%q, %q), want (%q, %q)", i+1, got[i].layout, got[i].title, tc.layout, tc.title)
		}
	}
}

func TestCoverNeedsShortSubtitle(t *testing.T) {
	t.Parallel()
	for _, subtitle := range []string{strings.Repeat("長", 161), "Text ![Chart](/media/chart.png)"} {
		r := renderSlides(t, "# Intro\n\n"+subtitle)
		if got := slidesOf(t, r.HTML)[0].layout; got != "standard" {
			t.Errorf("layout = %q, want standard for %q", got, subtitle)
		}
	}
}

func TestRenderSlidesDropsEmptySlides(t *testing.T) {
	t.Parallel()
	r := renderSlides(t, "---\n\none\n\n---\n\n---\n\ntwo\n\n---\n")
	got := slidesOf(t, r.HTML)
	if len(got) != 2 || r.Slides != 2 {
		t.Fatalf("slides = %d (Slides %d), want 2: %s", len(got), r.Slides, r.HTML)
	}
	if got[0].id != "slide-1" || got[1].id != "slide-2" || got[1].label != "Slide 2 of 2" {
		t.Errorf("numbering not contiguous: %+v", got)
	}
	if empty := renderSlides(t, "---\n\n***\n"); empty.Slides != 0 || SlideCount(empty.HTML) != 0 {
		t.Errorf("breaks only: Slides = %d, SlideCount = %d", empty.Slides, SlideCount(empty.HTML))
	}
}

func TestRenderSlidesHeadingIDsStayUnique(t *testing.T) {
	t.Parallel()
	r := renderSlides(t, "## Slide 2\n\n---\n\n## Intro\n\n---\n\n## Intro\n\n---\n\n## Slide 1")
	if strings.Contains(r.HTML, "heading-anchor") {
		t.Errorf("slides carry heading links: %s", r.HTML)
	}
	ids := map[string]int{}
	z := nethtml.NewTokenizer(strings.NewReader(r.HTML))
	for z.Next() != nethtml.ErrorToken {
		for _, a := range z.Token().Attr {
			if a.Key == "id" {
				ids[a.Val]++
			}
		}
	}
	for id, n := range ids {
		if n > 1 {
			t.Errorf("id %q used %d times: %s", id, n, r.HTML)
		}
	}
	for _, want := range []string{"slide-1", "slide-2", "slide-3", "slide-4", "intro", "intro-1"} {
		if ids[want] != 1 {
			t.Errorf("id %q missing: %v", want, ids)
		}
	}
}

func TestRenderPageUnchangedBySlides(t *testing.T) {
	t.Parallel()
	src := "## Slide 1\n\nbefore\n\n---\n\nafter"
	r := render(t, src)
	if r.Slides != 0 || SlideCount(r.HTML) != 0 || strings.Contains(r.HTML, "<section") {
		t.Errorf("page rendered as slides: %s", r.HTML)
	}
	if !strings.Contains(r.HTML, `id="slide-1"`) || !strings.Contains(r.HTML, "<hr") {
		t.Errorf("page heading id or rule changed: %s", r.HTML)
	}
}

func TestRenderSlidesKeepsComponents(t *testing.T) {
	t.Parallel()
	src := "one\n\n---\n\n" + componentFence(t, postcomponent.Interactive, exampleComponent()) +
		"\n---\n\n```mermaid\nflowchart LR\n  A --> B\n```\n"
	r := renderSlides(t, src)
	got := slidesOf(t, r.HTML)
	if len(got) != 3 {
		t.Fatalf("slides = %d, want 3: %s", len(got), r.HTML)
	}
	if !strings.Contains(got[1].inner, "data-post-component") || !strings.Contains(got[2].inner, "ondine-diagram") {
		t.Errorf("components not embedded in their slides: %+v", got)
	}
	if got[1].layout != "standard" || got[2].layout != "visual" {
		t.Errorf("interactive and diagram layouts = %q, %q", got[1].layout, got[2].layout)
	}
	if SlideCount(r.HTML) != 3 {
		t.Errorf("SlideCount = %d, want 3 (component sections are not slides)", SlideCount(r.HTML))
	}
}
