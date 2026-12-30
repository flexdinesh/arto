package markdown

import (
	"html"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A source view shows exactly the source: every line, escaped, whatever the
// lexer makes of it.
func TestSourceLinesKeepTheSource(t *testing.T) {
	t.Parallel()
	tags := regexp.MustCompile(`</?span[^>]*>`)
	for _, tc := range []struct {
		name, lang, source string
		lines              []string
		colored            bool
	}{
		{"markdown", "markdown", "# Title\r\n\n<!-- <b>note</b> -->\n```js\nconst a = '<i>';\n```\n\n", []string{"# Title", "", "<!-- <b>note</b> -->", "```js", "const a = '<i>';", "```", ""}, true},
		{"html", "html", "<!doctype html>\n<style>a{color:red}</style>\n<script>\nalert('</b>')\n</script>", []string{"<!doctype html>", "<style>a{color:red}</style>", "<script>", "alert('</b>')", "</script>"}, true},
		{"json", "json", "{\n  \"a<b\" : \"x: \\\"1\\\"\", \"n\": [-1.5e+3, true, null]\n}\n", []string{"{", `  "a<b" : "x: \"1\"", "n": [-1.5e+3, true, null]`, "}"}, true},
		{"plain", "mermaid", "flowchart LR\n  A --> B & C\n", []string{"flowchart LR", "  A --> B & C"}, false},
		{"large", "markdown", strings.Repeat("# <a>\n", maxHighlightBytes/6+1), slices.Repeat([]string{"# <a>"}, maxHighlightBytes/6+1), false},
		{"empty", "markdown", "", []string{""}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SourceLines(tc.lang, tc.source)
			if colored := strings.Contains(strings.Join(got, ""), "<span"); colored != tc.colored {
				t.Errorf("colored = %v, want %v", colored, tc.colored)
			}
			for i, line := range got {
				got[i] = html.UnescapeString(tags.ReplaceAllString(line, ""))
				if strings.Contains(tags.ReplaceAllString(line, ""), "<") {
					t.Errorf("line %d has unescaped markup: %q", i+1, line)
				}
			}
			if !slices.Equal(got, tc.lines) {
				t.Errorf("lines = %q, want %q", got, tc.lines)
			}
		})
	}
	if got := SourceLines("json", `{"k": "v"}`)[0]; got != `{<span class="nt">&#34;k&#34;</span>: <span class="s2">&#34;v&#34;</span>}` {
		t.Errorf("JSON key and value = %s", got)
	}
}
