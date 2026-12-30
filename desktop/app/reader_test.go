package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/ui"
)

func TestReaderSubresources(t *testing.T) {
	t.Parallel()
	for _, p := range []string{
		"/_/files/abc/21/page?line=4", "/_/files/abc/21/levels?block=0&count=2",
		"/_/files/abc/21/original", "/_/source/abc",
		"/_/files/abc/revisions/1/page", "/_/files/abc/revisions/1/levels", "/_/files/abc/revisions/1/original",
		"/_/images/abc/revisions/1/detail", "/_/images/abc/revisions/1/preview", "/_/images/abc/revisions/1/animation",
		"/_/images/abc/21/preview", "/_/images/abc/21/detail", "/_/images/abc/21/animation",
	} {
		u := mustOrigin(appOrigin + p)
		if !servedRoute("GET", u) || servedRoute("POST", u) || navigationAllowed(u) ||
			redirectTarget("GET", mustOrigin(appOrigin+"/p/abc"), 301, []string{p}) != nil {
			t.Errorf("expected a read-only subresource at %s", p)
		}
	}
	for _, p := range []string{
		"/_/files/abc/0/original", "/_/files/abc/01/original", "/_/files/abc/1/other",
		"/_/files/abc/revisions/0/page", "/_/images/abc/revisions/01/detail", "/_/images/abc/1/original",
		"/_/files/abc/1/%70age", "/_/files/abc/1/../original", "/_/source/abc/extra",
		"/_/source/title--abc", "/_/source/%61bc", "/_/source/ABC", "/_/source/",
	} {
		u := mustOrigin(appOrigin + p)
		if servedRoute("GET", u) || servedRoute("HEAD", u) || navigationAllowed(u) {
			t.Errorf("unexpected route %s", p)
		}
	}
}

func TestReaderBridge(t *testing.T) {
	t.Parallel()
	const body = "a,b\r\nx,y\r\n"
	const original = "/_/files/abc/2/original"
	const attachment = "attachment; filename=data.csv"
	const csp = "default-src 'none'; sandbox; frame-ancestors 'none'"
	b := &bridge{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Host != socketOrigin.Host || r.Header.Get("Origin") != socketOrigin.String() ||
			r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Fatalf("unsafe upstream request: %v", r)
		}
		w := httptest.NewRecorder()
		w.Header().Set("Content-Disposition", attachment)
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("ETag", "\"2\"")
		http.ServeContent(w, r, "data.csv", time.Time{}, strings.NewReader(body))
		return w.Result(), nil
	})}
	for _, tc := range []struct {
		method, path, ifRange           string
		code                            int
		want, contentRange, disposition string
	}{
		{"HEAD", original, "", 200, "", "", attachment},
		{"HEAD", "/_/files/abc/revisions/2/original", "", 200, "", "", attachment},
		{"GET", "/_/files/abc/revisions/2/original", "\"2\"", 206, "b\r\nx", "bytes 2-5/10", attachment},
		{"GET", original, "\"2\"", 206, "b\r\nx", "bytes 2-5/10", attachment},
		{"GET", original, "\"1\"", 200, body, "", attachment},
		{"GET", "/_/source/abc", "", 200, body, "", attachment},
		{"GET", "/_/images/abc/2/detail", "", 200, body, "", ""},
		{"GET", "/_/api/v1/artifacts/abc/source", "", 200, body, "", ""},
	} {
		r := httptest.NewRequest(tc.method, appOrigin+tc.path, nil)
		r.Header.Set("Origin", appOrigin)
		r.Header.Set("Cookie", "session=secret")
		r.Header.Set("Authorization", "Bearer secret")
		if tc.ifRange != "" {
			r.Header.Set("Range", "bytes=2-5")
			r.Header.Set("If-Range", tc.ifRange)
		}
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		h := w.Header()
		if w.Code != tc.code || w.Body.String() != tc.want || h.Get("Content-Range") != tc.contentRange ||
			h.Get("Accept-Ranges") != "bytes" || h.Get("Content-Disposition") != tc.disposition ||
			h.Get("Content-Security-Policy") != csp || h.Get("Cross-Origin-Resource-Policy") != "same-origin" ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s %s: %d %v %q", tc.method, tc.path, w.Code, h, w.Body.String())
		}
	}
}

func TestReaderWorkerModules(t *testing.T) {
	t.Parallel()
	assets := ui.Handler()
	b := &bridge{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		assets.ServeHTTP(w, r)
		return w.Result(), nil
	})}
	for _, module := range []string{"file-worker", "csv-worker", "csv-parser", "json-worker"} {
		r := httptest.NewRequest("GET", appOrigin+ui.AssetURL("js/"+module+".js"), nil)
		r.Header.Set("Origin", appOrigin)
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		if navigationAllowed(r.URL) || w.Code != 200 || w.Body.Len() == 0 ||
			!strings.Contains(w.Header().Get("Content-Type"), "javascript") ||
			w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("worker module %s: %d %v", module, w.Code, w.Header())
		}
	}
}
