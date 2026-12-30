package markdown

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"
)

func renderMarkdown(t *testing.T, src string, deriveTitle bool) Rendered {
	t.Helper()
	r, err := RenderMarkdown(src, deriveTitle)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMarkdownFindings(t *testing.T) {
	t.Parallel()
	cases := []struct {
		rule, src, severity string
		line, col           int
	}{
		{"raw-html", "One\n\né <em>two", Error, 3, 3},
		{"unclosed-fence", "> ~~~text\n> one\n\nOutside", Error, 1, 3},
		{"undefined-footnote", "Text [^missing].", Error, 1, 6},
		{"undefined-reference", "[**text**][missing]", Error, 1, 11},
		{"image-src", "![alt](relative.png)", Error, 1, 1},
		{"link-scheme", "[text](javascript:example)", Error, 1, 1},
		{"mermaid", "```mermaid\nnot a diagram\n```", Error, 1, 1},
		{"front-matter", "---\nkey: {nested: value}\n---", Error, 2, 6},
		{"table-extra-cells", "| a | b |\n|---|---|\n| 1 | 2 | 3 |", Error, 3, 1},
		{"title-length", "# " + strings.Repeat("x", MaxTitleRunes+1), Error, 1, 1},
		{"component-fence", "```arto-chart\n{}\n```", Warning, 1, 1},
		{"code-no-lang", "```\nplain code\n```", Warning, 1, 1},
		{"heading-skip", "## First\n\n#### Details", Warning, 3, 1},
		{"extra-h1", "# First\n\n# Second", Warning, 3, 1},
		{"unused-footnote", "Text\n\n[^unused]: Detail.", Warning, 3, 1},
		{"empty-link", "[text]()", Warning, 1, 1},
		{"alert-unknown", "> [!REMINDER]\n> Body", Warning, 1, 3},
		{"table-missing-cells", "| a | b |\n|---|---|\n| 1 |", Warning, 3, 1},
		{"relative-md-link", "[text](../another.md#section)", Warning, 1, 1},
	}
	for _, c := range cases {
		t.Run(c.rule, func(t *testing.T) {
			t.Parallel()
			r := renderMarkdown(t, c.src, true)
			match := func(f Finding) bool {
				return f.Rule == c.rule && f.Severity == c.severity && f.Line == c.line && f.Col == c.col && f.Message != ""
			}
			if !slices.ContainsFunc(r.Findings, match) {
				t.Fatalf("wanted %s %s at %d:%d, got %+v", c.severity, c.rule, c.line, c.col, r.Findings)
			}
		})
	}
}

func TestMarkdownLintUsesParsedSyntax(t *testing.T) {
	t.Parallel()
	src := "---\nowner: team\n---\n\n# Title\n\n" +
		"`<html> [^unresolved] [x][missing]` and \\[^example].\n\n" +
		"![alt][good] [one][good] Note[^present].\n\n" +
		"> ~~~text\n> [x][example]\n> ~~~~\n\n" +
		"| a | b |\n|---|---|\n| 1 \\| 2 | 3 |\n\n" +
		"[^present]: Real note.\n\n[good]: https://example.com/image.png"
	if r := renderMarkdown(t, src, true); len(r.Findings) != 0 {
		t.Fatalf("unexpected findings: %+v", r.Findings)
	}
	if r := renderMarkdown(t, "---\nowner: ops\n---\n\n# Title\n\nÉté [^missing].", true); !slices.ContainsFunc(r.Findings, func(f Finding) bool {
		return f.Rule == "undefined-footnote" && f.Line == 7 && f.Col == 5
	}) {
		t.Fatalf("line positions shifted by the front matter: %+v", r.Findings)
	}
}

func TestMarkdownFindingsPreserveErrorsAtLimit(t *testing.T) {
	t.Parallel()
	src := strings.Repeat("[empty]()\n\n", MaxFindings+2) + "<div>raw HTML</div>"
	strict := renderMarkdown(t, src, true)
	if strict.FindingCount != MaxFindings+3 || strict.ErrorCount != 1 ||
		len(strict.Findings) != MaxFindings || strict.Findings[0].Rule != "raw-html" {
		t.Fatalf("strict counts and findings = %d, %d, %+v", strict.FindingCount, strict.ErrorCount, strict.Findings)
	}
	legacy := render(t, src)
	if legacy.FindingCount != MaxFindings+3 || legacy.ErrorCount != 0 {
		t.Fatalf("legacy counts = %d, %d", legacy.FindingCount, legacy.ErrorCount)
	}
}

func TestMarkdownGeneratedMarkupAndTitle(t *testing.T) {
	t.Parallel()
	src := "---\nowner: ops\nexample: '<img src=x onerror=alert(1)>'\nlabels: [one, two]\n---\n\n" +
		"# **Deploy** &amp; review\n\n## Links\n\n> [!TIP]\n> Apply slowly.\n\n" +
		"<div class=\"md-alert md-alert--tip\"><a class=\"heading-anchor\" href=\"#fake\">fake</a></div>\n\n" +
		"```arto-chart\nraw-code\n```\n\n# Follow-up"
	got := renderMarkdown(t, src, true)
	leading := LeadingHeading(src)
	if got.LeadingTitle != "Deploy & review" || leading.Text != got.LeadingTitle {
		t.Fatalf("title = %q, body = %s", got.LeadingTitle, got.HTML)
	}
	headings := []Heading{leading, {ID: "links", Level: 2, Text: "Links"}, {ID: "follow-up", Level: 1, Text: "Follow-up"}}
	if !slices.Equal(got.Headings, headings) {
		t.Fatalf("headings = %+v", got.Headings)
	}
	for _, want := range []string{
		`<dl class="md-props">`, "<dt>labels</dt><dd>one, two</dd>",
		`<h1 id="` + leading.ID + `"><strong>Deploy</strong> &amp; review<a class="heading-anchor" href="#` + leading.ID + `" aria-label="Link to Deploy &amp; review">` + iconSVG("link") + `</a></h1>`,
		`<a class="heading-anchor" href="#links" aria-label="Link to Links"><svg aria-hidden="true"`,
		`class="md-alert md-alert--tip"`, `<svg aria-hidden="true" focusable="false"`,
		`class="code-block" data-lang="arto-chart"`,
	} {
		if !strings.Contains(got.HTML, want) {
			t.Errorf("missing %q in %s", want, got.HTML)
		}
	}
	if strings.Contains(got.HTML, "<img") || strings.Contains(got.HTML, "#fake") ||
		strings.Count(got.HTML, `class="md-alert md-alert--tip"`) != 1 {
		t.Fatalf("authored markup reached the HTML: %s", got.HTML)
	}
	for _, want := range []string{"ops", "one, two", "Deploy & review", "Links", "Apply slowly.", "raw-code", "Follow-up"} {
		if !strings.Contains(got.Text, want) {
			t.Errorf("search text missing %q: %s", want, got.Text)
		}
	}
	if strings.Contains(got.Text, "#") || strings.Contains(got.Text, "Tip") {
		t.Fatalf("generated controls in search text: %q", got.Text)
	}
	explicit := renderMarkdown(t, "# Title\n\nContent", false)
	if !strings.Contains(explicit.HTML, "<h1") || len(explicit.Findings) != 0 {
		t.Fatalf("explicit title content = %s, %+v", explicit.HTML, explicit.Findings)
	}
}

func TestLongHeadingPermalinksRemainUnique(t *testing.T) {
	t.Parallel()
	title := strings.Repeat("section-", 20)
	src := "# " + title + "\n\n## " + title + "\n\n## " + title
	got := renderMarkdown(t, src, false)
	if len(got.Headings) != 3 || got.Headings[0].ID != LeadingHeading(src).ID {
		t.Fatalf("headings = %+v", got.Headings)
	}
	seen := make(map[string]bool)
	for _, h := range got.Headings {
		if !renderedID.MatchString(h.ID) || seen[h.ID] || !strings.Contains(got.HTML, `href="#`+h.ID+`"`) {
			t.Fatalf("invalid permalink for %+v", h)
		}
		seen[h.ID] = true
	}
}

func TestIconsMatchUI(t *testing.T) {
	t.Parallel()
	names := []string{"link"}
	for _, style := range alertStyles {
		names = append(names, style.icon)
	}
	for _, name := range names {
		name += ".svg"
		embedded, err := icons.ReadFile("icons/" + name)
		if err != nil {
			t.Fatal(err)
		}
		ui, err := os.ReadFile("../ui/icons/arto/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(embedded, ui) {
			t.Errorf("rendered icon %s differs from the UI icon", name)
		}
	}
}
