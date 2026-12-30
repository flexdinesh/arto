package markdown

import (
	"errors"
	"strings"

	"golang.org/x/net/html"

	"github.com/flexdinesh/arto/internal/diagram"
)

// RenderMermaid compiles one raw file through the same SVG and link policy as
// article fences. Findings reject new writes but let an older file remain
// readable if a renderer upgrade stops supporting its syntax.
func RenderMermaid(src string) (Rendered, error) {
	body, err := diagramHTML(src, 1)
	if err != nil {
		var problem *diagram.RenderError
		if !errors.As(err, &problem) {
			return Rendered{}, err
		}
		message := "Fix the Mermaid syntax near this position and check again."
		if problem.Code == "unsupported-diagram" || strings.HasPrefix(strings.TrimSpace(src), "```") {
			message = "Supply one supported Mermaid diagram without Markdown fences."
		}
		finding := Finding{Rule: "mermaid", Severity: Error, Line: max(1, problem.Line), Col: max(1, problem.Column), Message: message}
		return Rendered{HTML: `<p class="diagram-error">Preview unavailable. Open Source to read the diagram.</p>`, Findings: []Finding{finding}, FindingCount: 1, ErrorCount: 1}, nil
	}
	text := diagramLabels(body)
	return Rendered{HTML: body, Text: text, Words: len(strings.Fields(text))}, nil
}

// Only index SVG labels. Source comments, paths, styles and link targets
// should never become search snippets or the title of an untitled file.
func diagramLabels(body string) string {
	z := html.NewTokenizer(strings.NewReader(body))
	var b strings.Builder
	label := false
	for {
		kind := z.Next()
		switch kind {
		case html.ErrorToken:
			return strings.Join(strings.Fields(strings.Map(dropControl, b.String())), " ")
		case html.StartTagToken, html.EndTagToken:
			name, _ := z.TagName()
			if string(name) == "text" {
				label = kind == html.StartTagToken
			}
		case html.TextToken:
			if label {
				b.Write(z.Text())
				b.WriteByte(' ')
			}
		}
	}
}
