package ui

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/appicon"
)

func pwaMux(t *testing.T, site Site) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	Register(mux)
	RegisterPWA(mux, site, false)
	return mux
}

func get(t *testing.T, h http.Handler, method, url string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, url, nil))
	return rec
}

func decodeIcon(t *testing.T, name string) image.Image {
	t.Helper()
	rec := serve(t, AssetURL(name), nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("GET %s = %d %q", AssetURL(name), rec.Code, rec.Header().Get("Content-Type"))
	}
	img, err := png.Decode(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return img
}

func nrgba(c color.Color) color.NRGBA {
	n, ok := color.NRGBAModel.Convert(c).(color.NRGBA)
	if !ok {
		return color.NRGBA{}
	}
	return n
}

// Icon colours are token primitives: a token change must reach the icons.
func TestAppIconColoursMatchTokens(t *testing.T) {
	t.Parallel()
	vars := loadTokens(t)
	for token, got := range map[string]string{
		"--pine-950": iconGround, "--lime-400": iconStem, "--pine-25": iconBowl,
		// Arto Dev's desktop icon (internal/appicon).
		"--yellow-400": appicon.DevGround, "--ink-950": appicon.DevMark,
	} {
		if want := vars[token]; !strings.EqualFold(want, got) {
			t.Errorf("icon colour %s, but tokens.css %s is %s", got, token, want)
		}
	}
}

func TestAppIconsArePNGsAtTheirSizes(t *testing.T) {
	t.Parallel()
	ground, err := hexColour(iconGround)
	if err != nil {
		t.Fatal(err)
	}
	stem, err := hexColour(iconStem)
	if err != nil {
		t.Fatal(err)
	}
	bowl, err := hexColour(iconBowl)
	if err != nil {
		t.Fatal(err)
	}
	for _, ic := range appIcons {
		img := decodeIcon(t, ic.name)
		if b := img.Bounds(); b.Dx() != ic.size || b.Dy() != ic.size {
			t.Errorf("%s is %dx%d, want %dx%d", ic.name, b.Dx(), b.Dy(), ic.size, ic.size)
			continue
		}
		s := ic.size
		corners := []image.Point{{0, 0}, {s - 1, 0}, {0, s - 1}, {s - 1, s - 1}}
		// Sample the stem's middle and the bowl's centre on the 32-unit grid.
		k := ic.mark * float64(s) / 22
		at := func(u float64) int { return int(float64(s)/2 + (u-16)*k) }
		stemPx, bowlPx := nrgba(img.At(at(27), at(16))), nrgba(img.At(at(13), at(16)))
		if ic.mono {
			for _, p := range corners {
				if a := nrgba(img.At(p.X, p.Y)).A; a != 0 {
					t.Errorf("%s: corner %v alpha %d, want transparent", ic.name, p, a)
				}
			}
			white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			if stemPx != white || bowlPx != white {
				t.Errorf("%s: mark is %v / %v, want white", ic.name, stemPx, bowlPx)
			}
			continue
		}
		for _, p := range corners {
			if c := nrgba(img.At(p.X, p.Y)); c != ground {
				t.Errorf("%s: corner %v is %v, want opaque ground %v", ic.name, p, c, ground)
			}
		}
		if stemPx != stem || bowlPx != bowl {
			t.Errorf("%s: stem %v bowl %v, want %v %v", ic.name, stemPx, bowlPx, stem, bowl)
		}
	}
}

func TestServiceWorker(t *testing.T) {
	t.Parallel()
	mux := pwaMux(t, Site{Name: "arto"})
	rec := get(t, mux, http.MethodGet, ServiceWorkerPath)
	h := rec.Header()
	if rec.Code != http.StatusOK || h.Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("sw.js = %d %q", rec.Code, h.Get("Content-Type"))
	}
	if h.Get("Cache-Control") != "no-cache" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("sw.js Cache-Control %q nosniff %q", h.Get("Cache-Control"), h.Get("X-Content-Type-Options"))
	}
	body := rec.Body.String()
	if !strings.HasPrefix(body, `const CACHE = "arto-`) {
		t.Errorf("sw.js does not start with its versioned cache name:\n%.200s", body)
	}
	// Every precached URL is served, so install's addAll cannot fail.
	start := strings.Index(body, "const PRECACHE = ")
	end := strings.Index(body[start:], ";\n")
	var precache []string
	if start < 0 || end < 0 {
		t.Fatal("sw.js lacks PRECACHE")
	}
	if err := json.Unmarshal([]byte(body[start+len("const PRECACHE = "):start+end]), &precache); err != nil {
		t.Fatal(err)
	}
	if len(precache) == 0 || precache[0] != OfflinePath {
		t.Errorf("PRECACHE = %v, want the offline page first", precache)
	}
	for _, url := range precache {
		if res := get(t, mux, http.MethodGet, url); res.Code != http.StatusOK {
			t.Errorf("precached %s = %d", url, res.Code)
		}
	}
	// The offline page's stylesheet and the fonts it loads are all precached.
	for _, name := range []string{
		"css/app.css",
		"fonts/geist-latin-wght-normal.woff2",
		"fonts/geist-latin-ext-wght-normal.woff2",
		"fonts/geist-mono-latin-wght-normal.woff2",
		"js/theme.js",
		"js/launch.js",
	} {
		found := false
		for _, url := range precache {
			found = found || url == AssetURL(name)
		}
		if !found {
			t.Errorf("PRECACHE lacks %s", AssetURL(name))
		}
	}
}

func TestOfflinePage(t *testing.T) {
	t.Parallel()
	mux := pwaMux(t, Site{Name: "notes"})
	rec := get(t, mux, http.MethodGet, OfflinePath)
	h := rec.Header()
	if rec.Code != http.StatusOK || h.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("offline = %d %q", rec.Code, h.Get("Content-Type"))
	}
	if h.Get("Cache-Control") != "no-cache" || h.Get("X-Robots-Tag") != "noindex" {
		t.Errorf("offline Cache-Control %q X-Robots-Tag %q", h.Get("Cache-Control"), h.Get("X-Robots-Tag"))
	}
	csp := h.Get("Content-Security-Policy")
	for _, d := range []string{"default-src 'none'", "style-src 'self'", "font-src 'self'", "script-src 'self'", "manifest-src 'self'"} {
		if !strings.Contains(csp, d) {
			t.Errorf("offline CSP lacks %q: %s", d, csp)
		}
	}
	if head := get(t, mux, http.MethodHead, OfflinePath); head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Errorf("HEAD offline = %d with %d bytes", head.Code, head.Body.Len())
	}
}

// Pages compare their build with this answer, so it must never be cached, and
// a release or an asset change must give a new one.
func TestBuild(t *testing.T) {
	t.Parallel()
	build := BuildID("1.0.0")
	if build != BuildID("1.0.0") || build == BuildID("1.0.1") {
		t.Error("BuildID does not follow the version")
	}
	rec := get(t, pwaMux(t, Site{Build: build}), http.MethodGet, BuildPath)
	if rec.Code != http.StatusOK || rec.Body.String() != build {
		t.Errorf("%s = %d %q, want %q", BuildPath, rec.Code, rec.Body, build)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("%s Cache-Control %q, want no-store", BuildPath, cc)
	}
}
