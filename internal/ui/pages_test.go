package ui

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

var testPagesFS = fstest.MapFS{
	"t/layout.html": {Data: []byte(`{{define "layout"}}<head>{{template "ui-head"}}</head>{{template "ui-mark"}}[{{template "content" .}}]{{end}}{{define "row"}}row {{.}}{{end}}`)},
	"t/hello.html":  {Data: []byte(`{{define "content"}}hello {{shout .}}{{end}}`)},
	"t/broken.html": {Data: []byte(`{{define "content"}}{{.Missing.Field}}{{end}}`)},
}

func testPages(t *testing.T) *Pages {
	t.Helper()
	return MustParsePages(testPagesFS, "t", template.FuncMap{"shout": strings.ToUpper}, "t/layout.html")
}

// A failing page writes nothing, so the caller can still send an error page.
func TestPagesRenderErrorWritesNothing(t *testing.T) {
	p := testPages(t)
	for _, page := range []string{"broken", "missing", "layout"} {
		rec := httptest.NewRecorder()
		if err := p.Render(rec, httptest.NewRequest(http.MethodGet, "/", nil), http.StatusOK, page, 1); err == nil {
			t.Errorf("%s: no error", page)
		}
		if rec.Body.Len() != 0 || len(rec.Header()) != 0 {
			t.Errorf("%s: wrote %q %v", page, rec.Body.String(), rec.Header())
		}
	}
}

func TestClientGone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	if ClientGone(r, context.Canceled) {
		t.Error("gone before the request was cancelled")
	}
	cancel()
	if !ClientGone(r, context.Canceled) || ClientGone(r, errors.New("db down")) {
		t.Error("ClientGone mismatched")
	}
}
