package ui

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed templates/*.html
var templateFS embed.FS

// Site is the site identity every page shows. BaseURL is the absolute origin
// without a trailing slash (config guarantees it).
type Site struct {
	Name        string // "arto" if empty
	Description string
	BaseURL     string
	PrivacyURL  string // the operator's privacy policy; "" shows no link
	TermsURL    string // the operator's terms; "" shows no link
	DevIcon     bool   // the yellow dev icons and mark, so the site is not mistaken for production
	Build       string // BuildID of the running server; "" turns the update prompt off
}

// DefaultSiteName names the site when Site.Name is empty.
const DefaultSiteName = "arto"

// WithDefaults fills an empty Name.
func (s Site) WithDefaults() Site {
	if s.Name == "" {
		s.Name = DefaultSiteName
	}
	return s
}

// Secure reports whether the site is served over https, so cookies it sets
// must be Secure.
func (s Site) Secure() bool { return strings.HasPrefix(s.BaseURL, "https://") }

// Pages is a set of page templates sharing one layout. Every page is parsed
// into its own clone of the base set, which holds ui's partials ("ui-head",
// "ui-mark") and components ("ui-btn", "ui-field", ... in
// templates/components.html) and the adapter's layout and partials; pages
// are executed as "layout".
type Pages struct {
	base  *template.Template
	pages map[string]*template.Template
}

// MustParsePages parses ui's partials and base (glob patterns in fsys), then
// every other .html file in dir as a page named by its file stem. funcs are
// added to ui.FuncMap. It panics on a parse error, which is a build defect
// caught by tests.
func MustParsePages(fsys fs.FS, dir string, funcs template.FuncMap, base ...string) *Pages {
	p, err := parsePages(fsys, dir, funcs, base)
	if err != nil {
		panic(fmt.Sprintf("ui: parse pages in %s: %v", dir, err))
	}
	return p
}

func parsePages(fsys fs.FS, dir string, funcs template.FuncMap, base []string) (*Pages, error) {
	b, err := template.New("").Funcs(FuncMap()).Funcs(funcs).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	if b, err = b.ParseFS(fsys, base...); err != nil {
		return nil, err
	}
	isBase := map[string]bool{}
	for _, pattern := range base {
		names, err := fs.Glob(fsys, pattern)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			isBase[n] = true
		}
	}
	names, err := fs.Glob(fsys, path.Join(dir, "*.html"))
	if err != nil {
		return nil, err
	}
	bindRender(b)
	p := &Pages{base: b, pages: map[string]*template.Template{}}
	for _, name := range names {
		if isBase[name] {
			continue
		}
		t, err := b.Clone()
		if err != nil {
			return nil, err
		}
		if t, err = t.ParseFS(fsys, name); err != nil {
			return nil, err
		}
		bindRender(t)
		p.pages[strings.TrimSuffix(path.Base(name), ".html")] = t
	}
	return p, nil
}

// Render executes page as "layout" into a buffer, then writes status and the
// HTML (no body for HEAD). On error nothing has been written, so the caller
// can still send an error page.
func (p *Pages) Render(w http.ResponseWriter, r *http.Request, status int, page string, data any) error {
	t, ok := p.pages[page]
	if !ok {
		return fmt.Errorf("ui: unknown page %q", page)
	}
	return write(w, r, status, t, "layout", data)
}

func write(w http.ResponseWriter, r *http.Request, status int, t *template.Template, name string, data any) error {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = buf.WriteTo(w)
	}
	return nil
}

// ClientGone reports whether err is the request's own cancellation: the
// client went away, so nothing should be written or logged as a failure.
func ClientGone(r *http.Request, err error) bool {
	return errors.Is(err, context.Canceled) && r.Context().Err() != nil
}
