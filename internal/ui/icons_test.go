package ui

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The standalone files (including Markdown's alert icons) use the same
// grid and stroke defaults as the .icon class on inline icons.
func TestLineIconDefaults(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join("icons", "arto", "*.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no arto icons")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var svg struct {
			XMLName xml.Name `xml:"svg"`
			ViewBox string   `xml:"viewBox,attr"`
			Fill    string   `xml:"fill,attr"`
			Stroke  string   `xml:"stroke,attr"`
			Width   string   `xml:"stroke-width,attr"`
			Cap     string   `xml:"stroke-linecap,attr"`
			Join    string   `xml:"stroke-linejoin,attr"`
		}
		if err := xml.Unmarshal(data, &svg); err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		if svg.ViewBox != "0 0 24 24" {
			t.Errorf("%s is not on the 24-unit grid", file)
		}
		if svg.Fill != "none" || svg.Stroke != "currentColor" || svg.Width != "1.8" || svg.Cap != "round" || svg.Join != "round" {
			t.Errorf("%s: expected a 1.8-unit currentColor stroke with round caps and joins, got %+v", file, svg)
		}
	}
}

// Scripts that draw icons (copy feedback, slide controls, image zoom) use
// the registry's exact markup.
func TestScriptIconsMatchRegistry(t *testing.T) {
	t.Parallel()
	scripts, err := filepath.Glob(filepath.Join("static", "js", "*.js"))
	if err != nil {
		t.Fatal(err)
	}
	svg := regexp.MustCompile(`<svg class="icon([^"]*)"[^>]*>.*?</svg>`)
	seen := 0
	for _, file := range scripts {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range svg.FindAllStringSubmatch(string(data), -1) {
			seen++
			var opts []string
			for c := range strings.FieldsSeq(m[1]) {
				opts = append(opts, strings.TrimPrefix(c, "icon--"))
			}
			if !matchesIcon(t, m[0], opts) {
				t.Errorf("%s draws an icon not in the registry: %s", file, m[0])
			}
		}
	}
	if seen == 0 {
		t.Fatal("no script icons found; the pattern is stale")
	}
}

func matchesIcon(t *testing.T, got string, opts []string) bool {
	t.Helper()
	for _, name := range IconNames() {
		want, err := icon(name, opts...)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) == got {
			return true
		}
	}
	return false
}
