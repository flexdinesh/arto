// Package design reads design previews: one HTML document whose elements are
// tagged with data-screen and, for alternatives of a screen, data-option.
package design

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// Limits that agents are told about.
const (
	MaxScreens   = 24
	MaxOptions   = 6
	MaxNameRunes = 60
)

const (
	screenAttr = "data-screen"
	optionAttr = "data-option"
)

// Screen is one state or page of the design. Key is its address in a link.
type Screen struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Options []Option `json:"options,omitempty"`
}

// Option is one alternative of a screen: "B: Map first" has label B, name
// "Map first" and key b. Options without a short prefix get letters in order.
type Option struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Name  string `json:"name"`
}

// Parse lists the screens in document order. Its errors tell the author what
// to change.
func Parse(source string) ([]Screen, error) {
	d, err := parse(source)
	if err != nil {
		return nil, err
	}
	return d.screens, nil
}

// Document returns the source with only the chosen screen and option in it.
// Everything outside tagged elements stays. An unknown key selects the first,
// so a link survives a renamed screen.
func Document(source, screen, option string) (string, error) {
	d, err := parse(source)
	if err != nil {
		return "", err
	}
	s := max(0, slices.IndexFunc(d.screens, func(v Screen) bool { return v.Key == screen }))
	o := max(0, slices.IndexFunc(d.screens[s].Options, func(v Option) bool { return v.Key == option }))
	for _, t := range d.tagged {
		if t.screen != s || t.option != o {
			t.node.Parent.RemoveChild(t.node)
		}
	}
	var out strings.Builder
	if err := html.Render(&out, d.root); err != nil {
		return "", fmt.Errorf("design: serialize: %w", err)
	}
	return out.String(), nil
}

type tagged struct {
	node           *html.Node
	screen, option int
}

type document struct {
	root    *html.Node
	screens []Screen
	tagged  []tagged
}

func parse(source string) (document, error) {
	root, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return document{}, fmt.Errorf("must be valid HTML: %w", err)
	}
	d := document{root: root}
	if err := d.walk(root, false); err != nil {
		return document{}, err
	}
	if len(d.screens) == 0 {
		return document{}, fmt.Errorf(`must tag at least one element with data-screen="Name"`)
	}
	return d, nil
}

func (d *document) walk(n *html.Node, inside bool) error {
	if n.Type == html.ElementNode {
		if n.Data == "template" {
			return nil // inert until a script clones it
		}
		screen, isScreen := attr(n, screenAttr)
		option, isOption := attr(n, optionAttr)
		switch {
		case isOption && !isScreen:
			return fmt.Errorf("data-option %q must be on an element that also has data-screen", option)
		case isScreen && inside:
			return fmt.Errorf("data-screen %q must not be inside another data-screen element", screen)
		case isScreen:
			if err := d.add(n, screen, option, isOption); err != nil {
				return err
			}
			inside = true
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if err := d.walk(c, inside); err != nil {
			return err
		}
	}
	return nil
}

func (d *document) add(n *html.Node, name, option string, isOption bool) error {
	if err := checkName(screenAttr, name); err != nil {
		return err
	}
	at := slices.IndexFunc(d.screens, func(s Screen) bool { return s.Name == name })
	if at >= 0 && (!isOption || len(d.screens[at].Options) == 0) {
		return fmt.Errorf("data-screen %q is used more than once; give every version of it a data-option", name)
	}
	if at < 0 {
		if len(d.screens) == MaxScreens {
			return fmt.Errorf("must have at most %d screens", MaxScreens)
		}
		at = len(d.screens)
		key := unique(slug(name, "screen-"+strconv.Itoa(at+1)), func(key string) bool {
			return slices.ContainsFunc(d.screens, func(s Screen) bool { return s.Key == key })
		})
		d.screens = append(d.screens, Screen{Key: key, Name: name})
	}
	s := &d.screens[at]
	if isOption {
		if err := checkName(optionAttr, option); err != nil {
			return err
		}
		if len(s.Options) == MaxOptions {
			return fmt.Errorf("screen %q must have at most %d options", name, MaxOptions)
		}
		o := newOption(option, len(s.Options))
		if slices.ContainsFunc(s.Options, func(v Option) bool { return v.Label == o.Label || v.Key == o.Key }) {
			return fmt.Errorf("screen %q has two options labelled %q", name, o.Label)
		}
		s.Options = append(s.Options, o)
	}
	d.tagged = append(d.tagged, tagged{node: n, screen: at, option: max(0, len(s.Options)-1)})
	return nil
}

func newOption(text string, index int) Option {
	letter := string(rune('A' + index))
	label, name := letter, text
	if prefix, rest, ok := strings.Cut(text, ":"); ok {
		prefix, rest = strings.TrimSpace(prefix), strings.TrimSpace(rest)
		if rest != "" && prefix != "" && utf8.RuneCountInString(prefix) <= 3 {
			label, name = prefix, rest
		}
	}
	return Option{Key: slug(label, strings.ToLower(letter)), Label: label, Name: name}
}

func checkName(field, name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("%s must have a name", field)
	}
	if name != strings.TrimSpace(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return fmt.Errorf("%s %q must be one line without surrounding spaces", field, name)
	}
	if utf8.RuneCountInString(name) > MaxNameRunes {
		return fmt.Errorf("%s %q must be at most %d characters", field, name, MaxNameRunes)
	}
	return nil
}

// slug keeps ASCII letters and digits; a name without any uses fallback.
func slug(name, fallback string) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	if len(words) == 0 {
		return fallback
	}
	return strings.Join(words, "-")
}

func unique(key string, taken func(string) bool) string {
	out := key
	for n := 2; taken(out); n++ {
		out = key + "-" + strconv.Itoa(n)
	}
	return out
}

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}
