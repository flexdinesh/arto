package ui

import (
	"fmt"
	"html"
	"html/template"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// Component helpers. The partials in templates/components.html take one
// argument, a props map built in the template:
//
//	{{template "ui-btn" (props "label" "Save" "variant" "primary")}}
//
// Each partial documents its keys. A variant outside its set is an
// execution error (oneOf), so a page with a typo fails to render instead of
// shipping an unstyled control; tests render every page.

// componentFuncs are the helpers the partials and their callers use.
func componentFuncs() template.FuncMap {
	return template.FuncMap{
		"props":   props,
		"oneOf":   oneOf,
		"attrs":   attrs,
		"icon":    icon,
		"options": options,
		"list":    func(v ...any) []any { return v },
		"words":   words,
		"webNav":  webNav,
		"appNav":  appNav,
		// render is replaced per template set (see bindRender); this
		// placeholder lets templates that call it parse.
		"render": func(string, any) (template.HTML, error) {
			return "", fmt.Errorf("ui: render is not bound to a template set")
		},
	}
}

// navLink is one app destination for webNav or appNav.
type navLink struct{ id, label, href, icon string }

// webNav are the web app's top-level destinations on the launch page, with
// current ("library" or "media") marked. With teams on they redirect into the
// current team.
func webNav(current string) ([]any, error) {
	return navLinks("web destination", current, []navLink{
		{"library", "Artifacts", "/", "layers"},
		{"media", "Media", "/media", "images"},
	})
}

// appNav are the local app's, including Settings since it has no account
// menu.
func appNav(current string) ([]any, error) {
	return navLinks("app destination", current, []navLink{
		{"library", "Artifacts", "/", "layers"},
		{"media", "Media", "/media", "images"},
		{"settings", "Settings", "/settings", "settings"},
	})
}

// navLinks builds props for links, marking current; an id not in links is an
// error so a typo fails to render.
func navLinks(kind, current string, links []navLink) ([]any, error) {
	out := make([]any, 0, len(links))
	ids := make([]string, 0, len(links))
	found := current == ""
	for _, l := range links {
		found = found || l.id == current
		ids = append(ids, l.id)
		out = append(out, map[string]any{"label": l.label, "href": l.href, "icon": l.icon, "current": l.id == current})
	}
	if !found {
		return nil, fmt.Errorf("ui: %s %q is not one of %s", kind, current, strings.Join(ids, ", "))
	}
	return out, nil
}

// props builds a component's argument from key/value pairs.
func props(kv ...any) (map[string]any, error) {
	if len(kv)%2 != 0 {
		return nil, fmt.Errorf("ui: props needs key/value pairs, got %d values", len(kv))
	}
	m := make(map[string]any, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		k, ok := kv[i].(string)
		if !ok {
			return nil, fmt.Errorf("ui: props key %v is %T, want string", kv[i], kv[i])
		}
		m[k] = kv[i+1]
	}
	return m, nil
}

// oneOf returns v when it is one of allowed ("" stands for a missing prop).
func oneOf(v any, allowed ...string) (string, error) {
	var s string
	switch x := v.(type) {
	case nil:
	case string:
		s = x
	default:
		return "", fmt.Errorf("ui: variant %v is %T, want string", v, v)
	}
	if !slices.Contains(allowed, s) {
		return "", fmt.Errorf("ui: variant %q is not one of %q", s, allowed)
	}
	return s, nil
}

var attrName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// attrs renders extra attributes for a component's root element: string
// values are escaped, true renders a bare attribute, false or nil omits it.
// Names are restricted to lowercase data-*, aria-* style names; event
// handlers (on*), style and class are refused.
func attrs(kv ...any) (template.HTMLAttr, error) {
	if len(kv)%2 != 0 {
		return "", fmt.Errorf("ui: attrs needs name/value pairs, got %d values", len(kv))
	}
	var b strings.Builder
	for i := 0; i < len(kv); i += 2 {
		name, ok := kv[i].(string)
		if !ok || !attrName.MatchString(name) || strings.HasPrefix(name, "on") || name == "style" || name == "class" {
			return "", fmt.Errorf("ui: attrs refuses attribute name %v", kv[i])
		}
		switch v := kv[i+1].(type) {
		case nil:
		case bool:
			if v {
				b.WriteString(" " + name)
			}
		case string:
			b.WriteString(" " + name + `="` + html.EscapeString(v) + `"`)
		case fmt.Stringer:
			b.WriteString(" " + name + `="` + html.EscapeString(v.String()) + `"`)
		default:
			b.WriteString(" " + name + `="` + html.EscapeString(fmt.Sprint(v)) + `"`)
		}
	}
	// #nosec: names are validated and values escaped above.
	return template.HTMLAttr(strings.TrimPrefix(b.String(), " ")), nil
}

// words joins the non-empty strings among v with spaces (id lists for
// aria-describedby); nil and false are skipped.
func words(v ...any) string {
	var out []string
	for _, x := range v {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

// Option is one choice of a select or combobox. Hint is a line under the
// label and Icon a registry icon before it.
type Option struct {
	Value, Label string
	Hint, Icon   string
}

// options builds select options from value/label pairs, followed by any
// slices whose elements have Value and Label string fields (handler data).
func options(args ...any) ([]Option, error) {
	var out []Option
	for i := 0; i < len(args); i++ {
		if s, ok := args[i].(string); ok {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("ui: options value %q has no label", s)
			}
			label, ok := args[i+1].(string)
			if !ok {
				return nil, fmt.Errorf("ui: options label for %q is %T, want string", s, args[i+1])
			}
			out = append(out, Option{Value: s, Label: label})
			i++
			continue
		}
		v := reflect.ValueOf(args[i])
		if v.Kind() != reflect.Slice {
			return nil, fmt.Errorf("ui: options got %T, want value/label strings or a slice", args[i])
		}
		for j := range v.Len() {
			e := reflect.Indirect(v.Index(j))
			if e.Kind() != reflect.Struct {
				return nil, fmt.Errorf("ui: options element is %s, want a struct with Value and Label", e.Kind())
			}
			val, lab := e.FieldByName("Value"), e.FieldByName("Label")
			if val.Kind() != reflect.String || lab.Kind() != reflect.String {
				return nil, fmt.Errorf("ui: options element %s needs string Value and Label fields", e.Type())
			}
			o := Option{Value: val.String(), Label: lab.String()}
			if full, ok := e.Interface().(Option); ok {
				o = full
			}
			out = append(out, o)
		}
	}
	return out, nil
}

// bindRender gives t a render func that executes one of t's own templates
// into HTML: the slot for components that wrap caller content (flash body,
// panel, empty-state extras).
//
//	{{define "flash-body"}}Saved <a href="/x">x</a>.{{end}}
//	{{template "ui-flash" (props "tone" "ok" "body" (render "flash-body" .))}}
func bindRender(t *template.Template) {
	t.Funcs(template.FuncMap{
		"render": func(name string, data any) (template.HTML, error) {
			var b strings.Builder
			if err := t.ExecuteTemplate(&b, name, data); err != nil {
				return "", err
			}
			// The slot was produced by html/template, so it is already escaped.
			return template.HTML(b.String()), nil
		},
	})
}
