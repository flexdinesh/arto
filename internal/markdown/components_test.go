package markdown

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/postcomponent"
)

func componentFence(t *testing.T, kind string, d postcomponent.Definition) string {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return "```" + kind + "\n" + string(b) + "\n```\n"
}

func exampleComponent() postcomponent.Definition {
	return postcomponent.Definition{Version: 1, Title: "Search index", FallbackMarkdown: "Tokens map to documents.", HTML: `<button id="next">Next</button>`, JS: `document.querySelector('#next').addEventListener('click', () => { document.querySelector('#next').textContent = '</template><script>NEVER_PARENT</script>'; });`}
}

func TestInteractiveContentIsInertAndSearchable(t *testing.T) {
	t.Parallel()
	src := componentFence(t, postcomponent.Interactive, exampleComponent())
	if err := ValidateComponents(src); err != nil {
		t.Fatal(err)
	}
	r := render(t, "Before.\n\n"+src+"\nAfter.")
	for _, want := range []string{`data-post-component`, `post-component__payload`, "Tokens map to documents.", "After."} {
		if !strings.Contains(r.HTML, want) {
			t.Errorf("missing %q: %s", want, r.HTML)
		}
	}
	for _, bad := range []string{"<script>", "<button", "NEVER_PARENT", "addEventListener"} {
		if strings.Contains(r.Text, bad) {
			t.Errorf("executable source indexed: %q", r.Text)
		}
	}
	if strings.Contains(r.HTML, "<script>") || strings.Contains(r.HTML, "<button") {
		t.Fatalf("active code escaped payload: %s", r.HTML)
	}
	if r.Text != "Before. Search index Tokens map to documents. After." {
		t.Fatalf("text = %q", r.Text)
	}
}

func TestComponentValidationAndTolerantRendering(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"json":            "```arto-interactive\n{\n```",
		"unknown version": componentFence(t, postcomponent.Interactive, postcomponent.Definition{Version: 2, Title: "Future", FallbackMarkdown: "Explanation", HTML: "<p>Hi</p>"}),
		"nested":          componentFence(t, postcomponent.Interactive, postcomponent.Definition{Version: 1, Title: "Nested", FallbackMarkdown: componentFence(t, postcomponent.Interactive, exampleComponent()), HTML: "<p>Hi</p>"}),
		"empty fallback":  componentFence(t, postcomponent.Interactive, postcomponent.Definition{Version: 1, Title: "Empty", FallbackMarkdown: "<script>x</script>", HTML: "<p>Hi</p>"}),
		"too many":        strings.Repeat(componentFence(t, postcomponent.Interactive, exampleComponent()), postcomponent.MaxPerPost+1),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if ValidateComponents(src) == nil {
				t.Fatal("accepted invalid component")
			}
			if _, err := Render(src); err != nil {
				t.Fatalf("old content blocks startup: %v", err)
			}
		})
	}
}

func TestSVGSectionAndUploadedImageReducedMotion(t *testing.T) {
	t.Parallel()
	d := postcomponent.Definition{Version: 1, Title: "Moving dot", FallbackMarkdown: "The dot moves right.", SVG: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 50"><circle cx="10" cy="25" r="5"><animate attributeName="cx" values="10;90;10" dur="2s" repeatCount="indefinite"/></circle></svg>`}
	src := componentFence(t, postcomponent.SVG, d)
	if err := ValidateComponents(src); err != nil {
		t.Fatal(err)
	}
	r := render(t, src+"\n![Uploaded](/media/0123456789abcdef01234567.svg)\n\nAfter SVG.")
	for _, want := range []string{`prefers-reduced-motion: reduce`, `data:image/svg+xml;base64,`, `/media/0123456789abcdef01234567.svg?motion=reduce`, "After SVG."} {
		if !strings.Contains(r.HTML, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(r.Text, "attributeName") || !strings.Contains(r.Text, "The dot moves right.") {
		t.Fatalf("text = %q", r.Text)
	}
}

func TestFallbackImageHasOnePicture(t *testing.T) {
	t.Parallel()
	d := exampleComponent()
	d.FallbackMarkdown = "Explanation. ![Diagram](/media/0123456789abcdef01234567.svg)"
	r := render(t, componentFence(t, postcomponent.Interactive, d))
	if strings.Count(r.HTML, "<picture>") != 1 {
		t.Fatalf("nested picture wrapper: %s", r.HTML)
	}
}

func TestFallbackFootnotesHaveIndependentIDs(t *testing.T) {
	t.Parallel()
	d := exampleComponent()
	d.FallbackMarkdown = "Inner[^b]\n\n[^b]: Inner note"
	fence := componentFence(t, postcomponent.Interactive, d)
	r := render(t, "Outer[^a]\n\n"+fence+"\n"+fence+"\n[^a]: Outer note")
	for _, prefix := range []string{"", "component-1-", "component-2-"} {
		for _, id := range []string{"fn:1", "fnref:1"} {
			if strings.Count(r.HTML, `id="`+prefix+id+`"`) != 1 {
				t.Errorf("missing or duplicate %s%s: %s", prefix, id, r.HTML)
			}
			if !strings.Contains(r.HTML, `href="#`+prefix+id+`"`) {
				t.Errorf("missing link %s%s", prefix, id)
			}
		}
	}
}

const chartSource = `{
  "title": "Deploys per week",
  "description": "Web overtook API in the second week.",
  "data": {"values": [
    {"week": "2026-10-05", "team": "API", "deploys": 4},
    {"week": "2026-10-05", "team": "Web <b>", "deploys": 2},
    {"week": "2026-10-12", "team": "API", "deploys": 3},
    {"week": "2026-10-12", "team": "Web <b>", "deploys": 5}
  ]},
  "mark": "bar",
  "encoding": {
    "x": {"field": "week", "type": "temporal", "title": "Week"},
    "y": {"field": "deploys", "type": "quantitative", "title": "Deploys"},
    "color": {"field": "team", "type": "nominal", "title": "Team"}
  }
}`

func chartFence(source string) string { return "```arto-chart\n" + source + "\n```\n" }

func TestChartRendersFigureWithDataTable(t *testing.T) {
	t.Parallel()
	src := "Intro.\n\n" + chartFence(chartSource) + "\nAfter."
	if err := ValidateComponents(src); err != nil {
		t.Fatal(err)
	}
	r := render(t, src)
	for _, want := range []string{
		`<figure class="post-chart"><p class="post-component__title">Deploys per week</p>`,
		`<ul class="post-chart__legend" aria-label="Team"><li><span class="post-chart__swatch post-chart__s1" aria-hidden="true"></span>API</li><li><span class="post-chart__swatch post-chart__s2" aria-hidden="true"></span>Web &lt;b&gt;</li></ul>`,
		`<div class="post-chart__plot"><svg xmlns="http://www.w3.org/2000/svg" class="post-chart__svg"`,
		`aria-labelledby="chart-1-title"`,
		`<p class="post-chart__description">Web overtook API in the second week.</p>`,
		`<details class="post-chart__data"><summary class="post-chart__summary">Data</summary><table><thead><tr><th>Week</th><th>Team</th><th align="right">Deploys</th></tr></thead>`,
		`<tr><td>2026-10-12</td><td>Web &lt;b&gt;</td><td align="right">5</td></tr>`,
		"<p>After.</p>",
	} {
		if !strings.Contains(r.HTML, want) {
			t.Errorf("missing %q in %s", want, r.HTML)
		}
	}
	if strings.Contains(r.HTML, `data-lang="arto-chart"`) || strings.Contains(r.HTML, "<b>") {
		t.Errorf("chart source or markup leaked: %s", r.HTML)
	}
	// Search text: title, description and the table, not the drawing, the
	// legend or the toggle.
	want := "Intro. Deploys per week Web overtook API in the second week. " +
		"Week · Team · Deploys; 2026-10-05 · API · 4; 2026-10-05 · Web <b> · 2; 2026-10-12 · API · 3; 2026-10-12 · Web <b> · 5. After."
	if r.Text != want {
		t.Errorf("text = %q\nwant  %q", r.Text, want)
	}
	// Excerpts skip the whole chart.
	if lead := Lead(r.HTML, 0); lead != "Intro. After." {
		t.Errorf("lead = %q", lead)
	}
}

func TestChartValidationIsStrictAndRenderTolerant(t *testing.T) {
	t.Parallel()
	bad := chartFence(strings.Replace(chartSource, `"mark": "bar"`, `"mark": "pie"`, 1))
	err := ValidateComponents("Before.\n\n" + bad)
	if err == nil || err.Error() != `component 1 (arto-chart): mark: must be "bar", "line", "area" or "point", as a string or {"type": "bar"}` {
		t.Fatalf("err = %v", err)
	}
	r := render(t, "Before.\n\n"+bad+"\nAfter.")
	if !strings.Contains(r.HTML, `<p class="component-error">This section could not be rendered.</p>`) || strings.Contains(r.HTML, "post-chart") {
		t.Errorf("html = %s", r.HTML)
	}
	// A chart has no fallback_markdown; adding one is an unknown key.
	withFallback := chartFence(strings.Replace(chartSource, `"title"`, `"fallback_markdown": "x", "title"`, 1))
	if err := ValidateComponents(withFallback); err == nil || !strings.Contains(err.Error(), "fallback_markdown: unsupported key") {
		t.Errorf("err = %v", err)
	}
}

func TestComponentLimitCountsChartsWithOtherKinds(t *testing.T) {
	t.Parallel()
	interactive := componentFence(t, postcomponent.Interactive, exampleComponent())
	ok := strings.Repeat(interactive, postcomponent.MaxPerPost/2) + strings.Repeat(chartFence(chartSource), postcomponent.MaxPerPost/2)
	if err := ValidateComponents(ok); err != nil {
		t.Fatalf("%d components rejected: %v", postcomponent.MaxPerPost, err)
	}
	over := ok + chartFence(chartSource)
	if err := ValidateComponents(over); err == nil || err.Error() != "at most 8 component fences per post" {
		t.Fatalf("err = %v", err)
	}
	r := render(t, over)
	if strings.Count(r.HTML, `<figure class="post-chart">`) != postcomponent.MaxPerPost/2 || !strings.Contains(r.HTML, "component-error") {
		t.Errorf("components past the limit must not render: %s", r.HTML)
	}
	// Ids stay unique per chart.
	if !strings.Contains(r.HTML, `id="chart-5-title"`) || !strings.Contains(r.HTML, `id="chart-8-title"`) {
		t.Error("chart ids are not numbered by component")
	}
}
