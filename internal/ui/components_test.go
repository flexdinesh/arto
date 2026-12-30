package ui

import (
	"html/template"
	"strings"
	"testing"
)

// render executes src against the component set (ui's templates plus the
// funcs and render binding pages get).
func render(t *testing.T, src string, data any) (string, error) {
	t.Helper()
	set := template.Must(template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html"))
	page := template.Must(set.New("page").Parse(src))
	bindRender(page)
	var b strings.Builder
	err := page.ExecuteTemplate(&b, "page", data)
	return b.String(), err
}

func mustRender(t *testing.T, src string, data any) string {
	t.Helper()
	out, err := render(t, src, data)
	if err != nil {
		t.Fatalf("render %s: %v", src, err)
	}
	return out
}

func TestUnknownVariantFailsTheRender(t *testing.T) {
	for _, src := range []string{
		`{{template "ui-btn" (props "label" "x" "variant" "primray")}}`,
		`{{template "ui-btn" (props "label" "x" "size" "lg")}}`,
		`{{template "ui-status" (props "label" "x" "tone" "green")}}`,
		`{{template "ui-status" (props "label" "x")}}`,
		`{{template "ui-format" (props "format" "markdown" "variant" "fil")}}`,
		`{{template "ui-format" (props "format" "unknown" "variant" "file")}}`,
		`{{template "ui-flash" (props "text" "x" "tone" "warn")}}`,
		`{{template "ui-field" (props "id" "x" "label" "X" "control" "radio")}}`,
		`{{template "ui-empty" (props "title" "x" "level" "3")}}`,
		`{{icon "nope"}}`,
		`{{props "odd"}}`,
		`{{props 1 2}}`,
	} {
		if _, err := render(t, src, nil); err == nil {
			t.Errorf("%s rendered without error", src)
		}
	}
}

func TestFormatMarks(t *testing.T) {
	// A format must be identifiable by shape alone, even in monochrome.
	seen := make(map[string]string)
	for _, format := range []string{"page", "markdown", "html", "slides", "mermaid", "image", "csv", "json", "txt", "log"} {
		file := mustRender(t, `{{template "ui-format" (props "format" . "variant" "file")}}`, format)
		compact := mustRender(t, `{{template "ui-format" (props "format" . "label" "Format name")}}`, format)
		wrapper, svg, _ := strings.Cut(file, "<svg")
		svg, _, ok := strings.Cut(svg, "</svg>")
		if !ok || !strings.Contains(compact, "<svg"+svg+"</svg>") {
			t.Errorf("%s needs the same mark at both sizes", format)
		}
		if other, exists := seen[svg]; exists {
			t.Errorf("%s and %s share a mark", other, format)
		}
		seen[svg] = format
		if !strings.Contains(wrapper, `aria-hidden="true"`) || strings.Count(compact, "Format name") != 1 {
			t.Errorf("%s should hide decorative marks and announce a supplied label once", format)
		}
	}
}

func TestAttrsEscapesAndRefuses(t *testing.T) {
	got := mustRender(t, `<b {{attrs "data-x" "a\"b<c" "hidden" true "aria-busy" false "data-n" 3}}></b>`, nil)
	if got != `<b data-x="a&#34;b&lt;c" hidden data-n="3"></b>` {
		t.Errorf("attrs = %s", got)
	}
	for _, name := range []string{"onclick", "style", "class", "Data-X", "data x", ""} {
		if _, err := render(t, `<b {{attrs .}}></b>`, nil); err == nil {
			t.Fatal("attrs with no value rendered")
		}
		if _, err := render(t, `<b {{attrs .N "v"}}></b>`, map[string]string{"N": name}); err == nil {
			t.Errorf("attrs accepted name %q", name)
		}
	}
}

func TestOptionsRejectInvalidInputs(t *testing.T) {
	if _, err := options("only-value"); err == nil {
		t.Error("options accepted a value without a label")
	}
	if _, err := options([]int{1}); err == nil {
		t.Error("options accepted ints")
	}
}
