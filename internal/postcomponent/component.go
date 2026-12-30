// Package postcomponent validates self-contained post sections. It never runs
// supplied code; browser execution belongs to the isolated UI runtime.
package postcomponent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/flexdinesh/arto/internal/chart"
	"github.com/flexdinesh/arto/internal/svgimage"
)

const (
	Interactive   = "arto-interactive"
	SVG           = "arto-svg"
	Chart         = "arto-chart"
	Version       = 1
	MaxPerPost    = 8
	MaxTitleRunes = 200
)

// Definition is the versioned JSON authoring contract. Code is inert data until
// the UI sends it to the sandbox; never embed it as parent-page markup.
type Definition struct {
	Version          int    `json:"version"`
	Title            string `json:"title"`
	FallbackMarkdown string `json:"fallback_markdown"`
	HTML             string `json:"html,omitempty"`
	CSS              string `json:"css,omitempty"`
	JS               string `json:"js,omitempty"`
	SVG              string `json:"svg,omitempty"`
	// Chart is the parsed spec of an arto-chart fence, which has its own
	// JSON contract (a Vega-Lite subset) and no fallback_markdown: the
	// generated data table is its fallback.
	Chart *chart.Spec `json:"-"`
}

type ValidationError struct{ Field, Message string }

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalid(field, message string) error { return &ValidationError{field, message} }

func IsKind(kind string) bool { return kind == Interactive || kind == SVG || kind == Chart }

// Parse rejects unsupported fields and unsafe markup instead of silently
// changing the author's visualization. SVG validation is shared with uploads.
func Parse(kind, source string) (Definition, error) {
	var d Definition
	if kind == Chart {
		spec, err := chart.Parse(source)
		if ve, ok := errors.AsType[*chart.ValidationError](err); ok {
			field := ve.Field
			if len(field) > 128 || strings.ContainsAny(field, "/\\:\r\n\t") {
				field = "chart"
			}
			return d, invalid(field, ve.Message)
		} else if err != nil {
			return d, invalid("json", "use one JSON object that matches the component schema")
		}
		d.Title, d.Chart = spec.Title, &spec
		return d, nil
	}
	dec := json.NewDecoder(strings.NewReader(source))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, invalid("json", "use one JSON object that matches the component schema")
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return d, invalid("json", "expected one JSON object")
	}
	if d.Version != Version {
		return d, invalid("version", "must be 1")
	}
	d.Title = strings.TrimSpace(d.Title)
	if d.Title == "" || utf8.RuneCountInString(d.Title) > MaxTitleRunes || strings.ContainsAny(d.Title, "\r\n") {
		return d, invalid("title", "must be one line, 1-200 characters")
	}
	if strings.TrimSpace(d.FallbackMarkdown) == "" {
		return d, invalid("fallback_markdown", "required: explain the section without interaction")
	}
	switch kind {
	case Interactive:
		if d.SVG != "" {
			return d, invalid("svg", "use an arto-svg fence")
		}
		if strings.TrimSpace(d.HTML) == "" {
			return d, invalid("html", "required: provide the initial view")
		}
		if err := validateHTML(d.HTML); err != nil {
			return d, err
		}
	case SVG:
		if d.HTML != "" || d.CSS != "" || d.JS != "" {
			return d, invalid("svg", "SVG fences accept svg, not html/css/js")
		}
		if _, err := svgimage.Parse([]byte(d.SVG)); err != nil {
			return d, invalid("svg", "provide a valid self-contained SVG with supported elements, attributes and local references")
		}
	default:
		return d, invalid("kind", "unsupported component fence")
	}
	return d, nil
}

func validateHTML(src string) error {
	nodes, err := html.ParseFragment(strings.NewReader(src), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return invalid("html", "provide a valid HTML fragment")
	}
	var visit func(*html.Node) error
	visit = func(n *html.Node) error {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "iframe", "frame", "frameset", "object", "embed", "base", "meta", "link", "foreignObject", "foreignobject", "form", "template":
				return invalid("html", fmt.Sprintf("<%s> is unsupported; use the css/js fields and self-contained markup", n.Data))
			}
			for _, a := range n.Attr {
				key := strings.ToLower(a.Key)
				if strings.HasPrefix(key, "on") {
					return invalid("html", "use addEventListener in js for event handlers")
				}
				if key == "srcdoc" || key == "style" || key == "is" || key == "target" || key == "autofocus" {
					return invalid("html", fmt.Sprintf("attribute %s is unsupported; use css and addEventListener in js", key))
				}
				switch key {
				case "src", "href", "action", "formaction", "poster", "background", "data", "srcset", "ping":
					value := strings.TrimSpace(a.Val)
					if value != "" && !strings.HasPrefix(value, "#") && !(key == "src" && n.Data == "img" && strings.HasPrefix(value, "data:image/")) {
						return invalid("html", fmt.Sprintf("%s must be a local fragment or an img data:image URL; external resources are unsupported", key))
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if err := visit(c); err != nil {
				return err
			}
		}
		return nil
	}
	for _, n := range nodes {
		if err := visit(n); err != nil {
			return err
		}
	}
	return nil
}
