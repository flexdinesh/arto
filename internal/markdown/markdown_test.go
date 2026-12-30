package markdown

import (
	"os"
	"strings"
	"testing"

	nethtml "golang.org/x/net/html"
)

func render(t *testing.T, src string) Rendered {
	t.Helper()
	r, err := Render(src)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return r
}

func TestRenderStripsXSS(t *testing.T) {
	cases := map[string]string{
		"script tag":      "hi <script>alert(1)</script>",
		"inline handler":  `<img src="x" onerror="alert(1)">`,
		"javascript link": "[click](javascript:alert(1))",
		"js link entity":  "[click](jav&#x09;ascript:alert(1))",
		"data image":      "![x](data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=)",
		"svg raw":         `<svg onload="alert(1)"><circle/></svg>`,
		"iframe":          `<iframe src="https://evil.example"></iframe>`,
		"style":           `<style>body{display:none}</style>`,
		"autolink js":     "<javascript:alert(1)>",
		"image js":        "![x](javascript:alert(1))",
		"alt tags":        "![<script>alert(1)</script><img src=x onerror=alert(1)>](https://example.com/a.png)",
	}
	banned := []string{"<script", "onerror", "onload", `href="javascript`, `src="javascript`, `src="data:`, `href="data:`, "<svg", "<iframe", "<style"}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			out := strings.ToLower(render(t, src).HTML)
			for _, b := range banned {
				if strings.Contains(out, b) {
					t.Errorf("output contains %q: %s", b, out)
				}
			}
		})
	}
}

func TestRenderCodeFence(t *testing.T) {
	r := render(t, "```go\npackage main\n\nfunc main() {}\n```\n")
	for _, want := range []string{
		`<div class="code-block" data-lang="go">`,
		`<pre class="chroma"`,
		`<span class="kn">package</span>`,
	} {
		if !strings.Contains(r.HTML, want) {
			t.Errorf("missing %q in %s", want, r.HTML)
		}
	}
	if strings.Contains(r.HTML, "style=") {
		t.Errorf("inline styles present: %s", r.HTML)
	}
	if !strings.Contains(r.Text, "package main") {
		t.Errorf("text = %q", r.Text)
	}
}

func TestRenderCodeFenceUnknownLanguage(t *testing.T) {
	r := render(t, "```nosuchlang\n<b>x</b>\n```\n")
	if !strings.Contains(r.HTML, `data-lang="nosuchlang"`) {
		t.Errorf("missing lang: %s", r.HTML)
	}
	if !strings.Contains(r.HTML, "&lt;b&gt;x&lt;/b&gt;") {
		t.Errorf("code not escaped: %s", r.HTML)
	}
	r = render(t, "```\nplain\n```\n")
	if strings.Contains(r.HTML, "data-lang") || !strings.Contains(r.HTML, `<pre class="chroma"><code>plain`) {
		t.Errorf("no-lang fence: %s", r.HTML)
	}
	r = render(t, "```\"><script>x</script>\ncode\n```\n")
	if strings.Contains(r.HTML, "<script") {
		t.Errorf("lang injection: %s", r.HTML)
	}
}

func TestRenderImages(t *testing.T) {
	r := render(t, "![cat](/media/abc123.png \"Cat\") ![remote](https://example.com/a.png) ![bad](/admin/x.png) ![rel](foo.png)")
	h := r.HTML
	for _, want := range []string{
		`src="/media/abc123.png"`,
		`src="https://example.com/a.png"`,
		`loading="lazy"`,
		`decoding="async"`,
		`alt="cat"`,
		`title="Cat"`,
	} {
		if !strings.Contains(h, want) {
			t.Errorf("missing %q in %s", want, h)
		}
	}
	if strings.Contains(h, "/admin/x.png") || strings.Contains(h, "foo.png") {
		t.Errorf("disallowed image kept: %s", h)
	}
	if !strings.Contains(h, "bad") || !strings.Contains(h, "rel") {
		t.Errorf("alt text of dropped image lost: %s", h)
	}
	if strings.Count(h, "<img") != 2 {
		t.Errorf("img count: %s", h)
	}
}

func TestRenderImageAltAndTitleFreeText(t *testing.T) {
	r := render(t, `![Latency histogram: p99 drops from 80ms to 12ms? 50% = "fast" → done](/media/h.png "Before: 80ms → after: 12ms?")`)
	for _, want := range []string{
		`alt="Latency histogram: p99 drops from 80ms to 12ms? 50% = &#34;fast&#34; → done"`,
		`title="Before: 80ms → after: 12ms?"`,
	} {
		if !strings.Contains(r.HTML, want) {
			t.Errorf("missing %q in %s", want, r.HTML)
		}
	}
	if !strings.Contains(r.Text, `Latency histogram: p99 drops from 80ms to 12ms? 50% = "fast" → done`) {
		t.Errorf("text = %q", r.Text)
	}
}

// Quotes and angle brackets in alt/title stay inside the escaped attribute
// value: the parsed output has only the expected elements and attributes.
func TestRenderImageAttrInjection(t *testing.T) {
	cases := map[string]string{
		"alt quote":    `![a" onerror="alert(1)](https://example.com/a.png)`,
		"alt brackets": `![x"><script>alert(1)</script>](https://example.com/a.png)`,
		"alt entities": "![&quot; onerror=&quot;alert(1)&gt;<svg onload=alert(1)>](https://example.com/a.png)",
		"title quote":  `![a](https://example.com/a.png "t\" onload=\"alert(1)\"><script>x</script>")`,
	}
	allowed := map[string]bool{"src": true, "alt": true, "title": true, "loading": true, "decoding": true}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			out := render(t, src).HTML
			z := nethtml.NewTokenizer(strings.NewReader(out))
			imgs := 0
			for tt := z.Next(); tt != nethtml.ErrorToken; tt = z.Next() {
				if tt != nethtml.StartTagToken && tt != nethtml.SelfClosingTagToken {
					continue
				}
				tok := z.Token()
				switch tok.Data {
				case "p":
				case "img":
					imgs++
					for _, a := range tok.Attr {
						if !allowed[a.Key] {
							t.Errorf("unexpected attr %q in %s", a.Key, out)
						}
					}
				default:
					t.Errorf("unexpected element <%s> in %s", tok.Data, out)
				}
			}
			if imgs != 1 {
				t.Errorf("img count = %d: %s", imgs, out)
			}
		})
	}
}

func TestRenderTextDropsControlChars(t *testing.T) {
	r := render(t, "needle \x03\x03 foo \x02 bar\x01baz\tqux")
	if r.Text != "needle foo barbaz qux" {
		t.Errorf("text = %q", r.Text)
	}
}

func TestRenderTextKeepsTableStructure(t *testing.T) {
	r := render(t, "Settings:\n\n| Pragma | Value |\n| --- | --: |\n| journal_mode | **WAL** |\n| synchronous |  |\n\nThen restart.")
	want := "Settings: Pragma · Value; journal_mode · WAL; synchronous. Then restart."
	if r.Text != want {
		t.Errorf("text = %q\nwant   %q", r.Text, want)
	}
}

func TestRenderGFM(t *testing.T) {
	src := `# Title Here

| a | b |
|:--|--:|
| 1 | 2 |

~~gone~~ www.example.com

- [x] done
- [ ] todo

Note[^1].

[^1]: Footnote text.
`
	h := render(t, src).HTML
	for _, want := range []string{
		`<h1 id="title-here">`,
		"<table>", `<th align="left">a</th>`, `<td align="right">2</td>`,
		"<del>gone</del>",
		`href="http://www.example.com"`,
		`<input checked="" disabled="" type="checkbox"`,
		`<input disabled="" type="checkbox"`,
		`class="footnote-ref"`, `role="doc-endnotes"`, `id="fn:1"`,
	} {
		if !strings.Contains(h, want) {
			t.Errorf("missing %q in %s", want, h)
		}
	}
}

func TestRenderLinks(t *testing.T) {
	h := render(t, "[ext](https://example.com) [int](/p/abc)").HTML
	if !strings.Contains(h, `href="https://example.com" rel="nofollow noopener" target="_blank"`) {
		t.Errorf("external link: %s", h)
	}
	if !strings.Contains(h, `href="/p/abc" rel="nofollow"`) {
		t.Errorf("internal link: %s", h)
	}
}

func TestRenderTextAndWords(t *testing.T) {
	r := render(t, "# Hello\n\nOne *two* three &amp; four.\n\n- five\n- six")
	if r.Text != "Hello One two three & four. five six" {
		t.Errorf("text = %q", r.Text)
	}
	if r.Words != 8 {
		t.Errorf("words = %d", r.Words)
	}
}

func TestRenderTextOmitsFootnoteMarkers(t *testing.T) {
	r := render(t, "Checkpoints matter.[^1]\n\n[^1]: See the WAL docs.\n")
	if r.Text != "Checkpoints matter. See the WAL docs." {
		t.Errorf("Text = %q", r.Text)
	}
}

func TestRenderMermaidDiagram(t *testing.T) {
	r := render(t, "Before.\n\n```mermaid\nflowchart LR\n  A[Agent] --> S[Server]\n```\n\nAfter.\n")
	for _, want := range []string{
		`<div class="ondine-diagram" data-ondine-diagram="flowchart"><svg `,
		`class="ondine ondine-flowchart"`,
		">Agent<",
		"</svg></div>",
		"<p>After.</p>",
	} {
		if !strings.Contains(r.HTML, want) {
			t.Errorf("missing %q in %s", want, r.HTML)
		}
	}
	for _, unwanted := range []string{`data-lang="mermaid"`, "diagram-error", "&gt; S[Server]"} {
		if strings.Contains(r.HTML, unwanted) {
			t.Errorf("unexpected %q in %s", unwanted, r.HTML)
		}
	}
	// The diagram source is not text: search snippets would show it.
	if want := "Before. After."; r.Text != want {
		t.Errorf("Text = %q, want %q", r.Text, want)
	}
}

func TestRenderMermaidFallback(t *testing.T) {
	r := render(t, "```mermaid\nflowchart LR\n  A -->\n```\n\nAfter.\n")
	for _, want := range []string{
		`<div class="code-block" data-lang="mermaid">`,
		`<p class="diagram-error">This diagram could not be rendered; showing its Mermaid source.</p>`,
		"<p>After.</p>",
	} {
		if !strings.Contains(r.HTML, want) {
			t.Errorf("missing %q in %s", want, r.HTML)
		}
	}
	if strings.Contains(r.HTML, "<svg") {
		t.Errorf("failed diagram rendered an SVG: %s", r.HTML)
	}
}

func TestRenderTextKeepsCodeDropsDiagramSource(t *testing.T) {
	// Code stays searchable; diagram source does not, rendered or not.
	r := render(t, "Tune it.\n\n```sql\nPRAGMA journal_mode = WAL;\n```\n\n"+
		"```mermaid\nflowchart LR\n  A[Agent] --> S[Server]\n```\n\n"+
		"```mermaid\nflowchart LR\n  A -->\n```\n\nDone.\n")
	if want := "Tune it. PRAGMA journal_mode = WAL; Done."; r.Text != want {
		t.Errorf("Text = %q, want %q", r.Text, want)
	}
	if r.Words != 7 {
		t.Errorf("Words = %d, want 7 (code counts, diagram source does not)", r.Words)
	}
}

func TestLead(t *testing.T) {
	r := render(t, "## Why\n\nCheckpoints *matter*.[^1]\n\n```go\nfunc main() {}\n```\n\n    indented code\n\n"+
		"```mermaid\nflowchart LR\n  A[Agent] --> S[Server]\n```\n\n```mermaid\nflowchart LR\n  A -->\n```\n\n"+
		"| a | b |\n| - | - |\n| 1 | 2 |\n\nInline `code` stays.\n\n[^1]: See the WAL docs.\n")
	if want := "Why Checkpoints matter. a · b; 1 · 2. Inline code stays."; Lead(r.HTML, 0) != want {
		t.Errorf("Lead = %q, want %q", Lead(r.HTML, 0), want)
	}
	for _, leak := range []string{"func main", "indented", "flowchart", "Agent", "could not be rendered", "WAL docs", "↩"} {
		if strings.Contains(Lead(r.HTML, 0), leak) {
			t.Errorf("Lead contains %q", leak)
		}
	}
}

func TestLeadStopsAfterLimit(t *testing.T) {
	h := "<p>" + strings.Repeat("word ", 50) + "</p><p>" + strings.Repeat("more ", 50) + "</p>"
	if got := Lead(h, 20); !strings.HasPrefix(got, "word word") || strings.Contains(got, "more") || len([]rune(got)) <= 20 {
		t.Errorf("Lead(h, 20) = %q, want the first paragraph only (more than 20 runes)", got)
	}
	if got := Lead("<p>short</p>", 20); got != "short" {
		t.Errorf("Lead(short) = %q", got)
	}
}

func TestRenderMermaidSeveral(t *testing.T) {
	extended(t)
	r := render(t, "```mermaid\nflowchart LR\n  A --> B\n```\n\n- item\n\n  ```mermaid\n  flowchart LR\n    A -->\n  ```\n\n```mermaid\nsequenceDiagram\n  A->>B: hi\n```\n")
	if got := strings.Count(r.HTML, `<div class="ondine-diagram"`); got != 2 {
		t.Errorf("rendered %d diagrams, want 2: %s", got, r.HTML)
	}
	if !strings.Contains(r.HTML, `data-ondine-diagram="sequence"`) {
		t.Errorf("sequence diagram missing: %s", r.HTML)
	}
	if got := strings.Count(r.HTML, `class="diagram-error"`); got != 1 {
		t.Errorf("%d error notes, want 1 (the broken one in the list): %s", got, r.HTML)
	}
}

func TestRenderMermaidLabelsEscaped(t *testing.T) {
	r := render(t, "```mermaid\nflowchart LR\n  A[\"<script>alert(1)</script> <img src=x onerror=alert(1)>\"] --> B\n```\n")
	if !strings.Contains(r.HTML, "<svg") {
		t.Fatalf("no diagram: %s", r.HTML)
	}
	out := strings.ToLower(r.HTML)
	for _, b := range []string{"<script", "onerror", "<img"} {
		if strings.Contains(out, b) {
			t.Errorf("output contains %q: %s", b, r.HTML)
		}
	}
}

func TestRenderMermaidLinks(t *testing.T) {
	r := render(t, "```mermaid\nflowchart LR\n  A --> B --> C --> D\n"+
		"  click A href \"https://example.com/a\"\n"+
		"  click B \"javascript:alert(1)\"\n"+
		"  click C \"/p/1\"\n"+
		"  click D \"mailto:a@example.com\"\n```\n")
	if !strings.Contains(r.HTML, "<svg") {
		t.Fatalf("no diagram: %s", r.HTML)
	}
	if got := strings.Count(r.HTML, "<a "); got != 1 || strings.Count(r.HTML, "</a>") != 1 {
		t.Errorf("%d links, want only the https one: %s", got, r.HTML)
	}
	if want := `<a href="https://example.com/a" target="_blank" rel="nofollow noopener">`; !strings.Contains(r.HTML, want) {
		t.Errorf("missing %q in %s", want, r.HTML)
	}
	for _, b := range []string{"javascript", `href="/p/1"`, "mailto"} {
		if strings.Contains(r.HTML, b) {
			t.Errorf("output contains %q: %s", b, r.HTML)
		}
	}
}

func TestRenderMermaidFenceTextIsNotHTML(t *testing.T) {
	// A non-mermaid fence or inline code quoting the mermaid block markup
	// stays text; only mermaid fences become diagrams.
	r := render(t, "`<div class=\"code-block\" data-lang=\"mermaid\">`\n\n```text\nflowchart LR\n  A --> B\n```\n")
	if strings.Contains(r.HTML, "<svg") {
		t.Errorf("non-mermaid content rendered a diagram: %s", r.HTML)
	}
}

// extended skips t unless ARTO_EXTENDED=1, as mise run check:extended sets:
// slow rendering checks stay out of required validation (ADR 0032).
func extended(t *testing.T) {
	t.Helper()
	if os.Getenv("ARTO_EXTENDED") != "1" {
		t.Skip("slow rendering check: runs in mise run check:extended (ARTO_EXTENDED=1)")
	}
}
