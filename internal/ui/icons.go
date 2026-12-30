package ui

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

// iconFiles are arto's line icons (icons/arto, 24-unit grid with rounded
// caps and joins) and third-party brand marks (icons/brand).
//
//go:embed icons/arto/*.svg icons/brand/*.svg
var iconFiles embed.FS

// svgIcon is one icon's viewBox and inner markup.
type svgIcon struct {
	viewBox string
	body    string
	brand   bool
}

// icons are the registry, keyed by file name ({{icon "trash-2"}},
// {{icon "copy" "sm"}}) and the brand marks ("google").
var icons = mustLoadIcons()

var (
	svgOpen    = regexp.MustCompile(`(?s)<svg\b([^>]*)>(.*)</svg>`)
	svgViewBox = regexp.MustCompile(`\bviewBox="([0-9. ]+)"`)
)

func mustLoadIcons() map[string]svgIcon {
	out := map[string]svgIcon{}
	for _, dir := range []string{"icons/arto", "icons/brand"} {
		files, err := fs.Glob(iconFiles, dir+"/*.svg")
		if err != nil {
			panic(err)
		}
		for _, file := range files {
			data, err := iconFiles.ReadFile(file)
			if err != nil {
				panic(err)
			}
			ic, err := parseIcon(string(data))
			if err != nil {
				panic(fmt.Sprintf("ui: icon %s: %v", file, err))
			}
			ic.brand = dir == "icons/brand"
			out[strings.TrimSuffix(path.Base(file), ".svg")] = ic
		}
	}
	return out
}

// parseIcon keeps an SVG file's viewBox and its inner markup, one element
// per line with the indentation dropped.
func parseIcon(src string) (svgIcon, error) {
	m := svgOpen.FindStringSubmatch(src)
	if m == nil {
		return svgIcon{}, fmt.Errorf("no <svg> element")
	}
	vb := svgViewBox.FindStringSubmatch(m[1])
	if vb == nil {
		return svgIcon{}, fmt.Errorf("no viewBox")
	}
	var body strings.Builder
	for line := range strings.SplitSeq(m[2], "\n") {
		body.WriteString(strings.TrimSpace(line))
	}
	if body.Len() == 0 {
		return svgIcon{}, fmt.Errorf("empty")
	}
	return svgIcon{viewBox: vb[1], body: body.String()}, nil
}

// icon renders a named icon. An optional size "sm" draws it at 0.875rem;
// extra arguments are literal classes added after the size (e.g.
// "user-menu__chevron"). Line icons stroke currentColor (the .icon class);
// brand marks keep their own fills (.icon--brand).
func icon(name string, opts ...string) (template.HTML, error) {
	ic, ok := icons[name]
	if !ok {
		return "", fmt.Errorf("ui: unknown icon %q", name)
	}
	class := "icon"
	if ic.brand {
		class += " icon--brand"
	}
	for _, o := range opts {
		switch {
		case o == "":
		case o == "sm":
			class += " icon--sm"
		case className.MatchString(o):
			class += " " + o
		default:
			return "", fmt.Errorf("ui: icon %q: bad class %q", name, o)
		}
	}
	// #nosec: the markup is from the embedded icon files; classes are validated.
	return template.HTML(`<svg class="` + class + `" viewBox="` + ic.viewBox + `" aria-hidden="true">` + ic.body + `</svg>`), nil
}

// IconNames lists the registry, sorted (for the catalog and tests).
func IconNames() []string {
	names := make([]string, 0, len(icons))
	for n := range icons {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

var className = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
