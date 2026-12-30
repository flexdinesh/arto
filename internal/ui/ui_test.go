package ui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestAssetURLMatchesServedContent(t *testing.T) {
	for _, name := range []string{"css/app.css", "js/site.js", "js/rail.js", "favicon.svg", "interactive.html"} {
		url := AssetURL(name)
		rec := serve(t, url, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", url, rec.Code)
		}
		v := url[strings.Index(url, "?v=")+3:]
		if got := hashOf(rec.Body.Bytes()); got != v {
			t.Errorf("%s: fingerprint %s does not match served bytes hash %s", name, v, got)
		}
	}
}

func TestInteractiveRuntimeIsSandboxedWithoutNetworkScripts(t *testing.T) {
	t.Parallel()
	for _, url := range []string{"/static/interactive.html", AssetURL("interactive.html")} {
		rec := serve(t, url, nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("runtime response = %d %q", rec.Code, rec.Header().Get("Content-Type"))
		}
		csp := rec.Header().Get("Content-Security-Policy")
		for _, directive := range []string{"default-src 'none'", "connect-src 'none'", "frame-src 'none'", "worker-src 'none'", "base-uri 'none'", "form-action 'none'", "sandbox allow-scripts", "frame-ancestors 'self'"} {
			if !strings.Contains(csp, directive) {
				t.Errorf("runtime CSP lacks %q: %s", directive, csp)
			}
		}
		if strings.Contains(csp, "allow-same-origin") || strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-eval") {
			t.Errorf("runtime CSP grants forbidden authority: %s", csp)
		}
		if rec.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Error("runtime must not send a referrer")
		}
		body := rec.Body.String()
		if !strings.Contains(body, "data:font/woff2;base64,") || !strings.Contains(body, `font-family:"Geist"`) {
			t.Error("runtime must provide its typography without network font requests")
		}
		start := strings.Index(body, "<script>")
		end := strings.Index(body, "</script>")
		if start < 0 || end < start || strings.Contains(body, "<!-- interactive-runtime -->") {
			t.Fatal("runtime bootstrap was not embedded")
		}
		sum := sha256.Sum256([]byte(body[start+len("<script>") : end]))
		if !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
			t.Error("runtime CSP does not authorize the actual embedded bootstrap")
		}
	}
}

func TestInteractiveDocumentFingerprintTracksBootstrap(t *testing.T) {
	t.Parallel()
	fixture := fstest.MapFS{
		"static/interactive.html":          {Data: []byte("<body><!-- interactive-runtime --></body>")},
		"static/js/interactive-runtime.js": {Data: []byte("first();")},
	}
	first, err := load(fixture)
	if err != nil {
		t.Fatal(err)
	}
	fixture["static/js/interactive-runtime.js"].Data = []byte("second();")
	second, err := load(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if first["interactive.html"].hash == second["interactive.html"].hash {
		t.Error("runtime document fingerprint did not change with its bootstrap")
	}
}

func TestCacheHeaders(t *testing.T) {
	url := AssetURL("css/app.css")
	cases := []struct {
		name, url, want string
	}{
		{"matching fingerprint", url, cacheImmutable},
		{"no fingerprint", "/static/css/app.css", cacheShort},
		{"stale fingerprint", "/static/css/app.css?v=000000000000", cacheShort},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := serve(t, tc.url, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			if got := rec.Header().Get("Cache-Control"); got != tc.want {
				t.Errorf("Cache-Control = %q, want %q", got, tc.want)
			}
			if rec.Header().Get("ETag") == "" {
				t.Error("missing ETag")
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q", got)
			}
		})
	}
}

func TestContentTypes(t *testing.T) {
	cases := map[string]string{
		"/static/css/app.css":                         "text/css; charset=utf-8",
		"/static/js/site.js":                          "text/javascript; charset=utf-8",
		"/static/favicon.svg":                         "image/svg+xml",
		"/static/fonts/geist-latin-wght-normal.woff2": "font/woff2",
	}
	for url, want := range cases {
		if got := serve(t, url, nil).Header().Get("Content-Type"); got != want {
			t.Errorf("%s Content-Type = %q, want %q", url, got, want)
		}
	}
}

func TestRejectsDirectoriesAndTraversal(t *testing.T) {
	for _, url := range []string{"/static/", "/static/css/", "/static/../ui.go", "/static/css/../../ui.go"} {
		if rec := serve(t, url, nil); rec.Code != http.StatusNotFound && rec.Code != http.StatusMovedPermanently {
			t.Errorf("GET %s = %d, want 404", url, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/static/css/app.css", nil)
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d, want 405", rec.Code)
	}
}

func TestCSSURLRewriteLeavesQualifiedURLsAlone(t *testing.T) {
	all := map[string]asset{"fonts/a.woff2": {hash: "abc"}}
	in := `a{src:url("../fonts/a.woff2")} b{background:url("data:image/svg+xml,<svg/>")} c{background:url(/x.png)} d{src:url(../fonts/missing.woff2)}`
	want := `a{src:url("../fonts/a.woff2?v=abc")} b{background:url("data:image/svg+xml,<svg/>")} c{background:url(/x.png)} d{src:url(../fonts/missing.woff2)}`
	if got := string(rewriteCSSURLs("css/base.css", []byte(in), all)); got != want {
		t.Errorf("rewrite =\n%s\nwant\n%s", got, want)
	}
}

func serve(t *testing.T, url string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, url, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, req)
	return rec
}

func TestJSImportRewriteSettlesChains(t *testing.T) {
	fsys := fstest.MapFS{
		"static/js/a.js": {Data: []byte(`import { b } from "./b.js";`)},
		"static/js/b.js": {Data: []byte(`export const b = await import("./c.js");`)},
		"static/js/c.js": {Data: []byte(`export {};`)},
	}
	all, err := load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if want := `import("./c.js?v=` + all["js/c.js"].hash + `")`; !strings.Contains(string(all["js/b.js"].data), want) {
		t.Errorf("b.js = %s, want %s", all["js/b.js"].data, want)
	}
	if want := `from "./b.js?v=` + all["js/b.js"].hash + `"`; !strings.Contains(string(all["js/a.js"].data), want) {
		t.Errorf("a.js = %s, want %s", all["js/a.js"].data, want)
	}
}

// Text goes out compressed to clients that take it, under its own ETag;
// fonts, ranges and other clients get the plain bytes.
func TestHandlerCompressesText(t *testing.T) {
	t.Parallel()
	css, font := AssetURL("css/app.css"), AssetURL("fonts/geist-latin-wght-normal.woff2")
	plain := serve(t, css, nil)
	for _, tc := range []struct {
		name, url string
		headers   map[string]string
		gzipped   bool
	}{
		{"gzip", css, map[string]string{"Accept-Encoding": "br, gzip"}, true},
		{"refused", css, map[string]string{"Accept-Encoding": "gzip;q=0, *"}, false},
		{"none", css, nil, false},
		{"range", css, map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=0-9"}, false},
		{"font", font, map[string]string{"Accept-Encoding": "gzip"}, false},
	} {
		rec := serve(t, tc.url, tc.headers)
		if got := rec.Header().Get("Content-Encoding") == "gzip"; got != tc.gzipped {
			t.Errorf("%s: gzipped %t, want %t", tc.name, got, tc.gzipped)
		}
	}
	rec := serve(t, css, map[string]string{"Accept-Encoding": "gzip"})
	if rec.Header().Get("ETag") == plain.Header().Get("ETag") || rec.Header().Get("Vary") != "Accept-Encoding" {
		t.Errorf("compressed variant is not told apart: %v", rec.Header())
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(zr)
	if err != nil || !bytes.Equal(body, plain.Body.Bytes()) {
		t.Errorf("compressed stylesheet does not match the plain one: %v", err)
	}
	if again := serve(t, css, map[string]string{"Accept-Encoding": "gzip", "If-None-Match": rec.Header().Get("ETag")}); again.Code != http.StatusNotModified {
		t.Errorf("revalidation = %d", again.Code)
	}
}
