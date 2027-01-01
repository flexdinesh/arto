package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/ui"
)

func TestArtifactLink(t *testing.T) {
	t.Parallel()
	for _, scheme := range []string{"arto", "arto-dev"} {
		if got := artifactLink(scheme, scheme+"://artifact/abc234"); got != "/p/abc234" {
			t.Fatalf("%s opens %q", scheme, got)
		}
	}
	for _, bad := range []string{
		"arto-dev://artifact/abc234", "arto://artifact/", "arto://artifact/ABC",
		"arto://artifact/a?view=source", "arto://artifact/a#", "arto://artifact/a/slug",
		"arto://artifact/%61", "arto://artifact/..", "arto://artifact@evil/a",
		"arto://artifact:80/a", "arto:artifact/a", "arto://artifact/" + strings.Repeat("a", 65),
	} {
		if got := artifactLink("arto", bad); got != "" {
			t.Errorf("accepted %q as %q", bad, got)
		}
	}
}

func TestSPAReads(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/c/abc", "/s/def"} {
		u := mustOrigin(appOrigin + path)
		if !servedRoute(http.MethodGet, u) || !navigationAllowed(u) || servedRoute(http.MethodPost, u) {
			t.Errorf("expected a read-only group document at %s", u)
		}
	}
	for _, path := range []string{"/_/thumbs/abc.svg", "/_/images/abc/1/thumbnail"} {
		u := mustOrigin(appOrigin + path)
		if !servedRoute(http.MethodGet, u) || navigationAllowed(u) || servedRoute(http.MethodPost, u) {
			t.Errorf("expected a read-only thumbnail subresource at %s", u)
		}
	}
	for _, path := range []string{"/c/abc/edit", "/s/abc/extra", "/_/images/abc/0/thumbnail", "/_/images/abc/1/other", "/_/thumbs/abc.foo.png"} {
		if servedRoute(http.MethodGet, mustOrigin(appOrigin+path)) {
			t.Errorf("unexpected desktop route %s", path)
		}
	}
	for _, resource := range []string{"session", "library?q=needle", "search", "recent", "artifacts/abc", "artifacts/a-title--abc", "artifacts/abc/source?file_version=2&line=3", "artifacts/a-title--abc/source"} {
		u := mustOrigin(appOrigin + "/_/api/v1/" + resource)
		if !servedRoute(http.MethodGet, u) || servedRoute(http.MethodPost, u) || servedRoute(http.MethodHead, u) || navigationAllowed(u) {
			t.Errorf("expected a GET subresource only for %s", u)
		}
	}
	for _, resource := range []string{"", "teams", "library/", "artifacts/", "artifacts/abc/status", "artifacts/abc/source/extra", "artifacts/ABC", "artifacts/a/b", "artifacts/slug--", "artifacts/%61bc", "artifacts/../session", "artifacts/" + strings.Repeat("a", 65)} {
		u := mustOrigin(appOrigin + "/_/api/v1/" + resource)
		if servedRoute(http.MethodGet, u) {
			t.Errorf("allowed %s", u)
		}
	}
}

func TestLocalSettingsRoutes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path      string
		get, post bool
	}{
		{"/settings", true, false},
		{"/settings/agents", true, false},
		{"/settings/notifications", true, true},
		{"/settings/personas?notice=persona-created", true, true},
		{"/settings/personas/dev_1-test", true, true},
		{"/settings/personas/dev/archive", false, true},
		{"/settings/personas/dev/unarchive", false, true},
		{"/settings/personas/dev/delete", false, true},
		{"/settings/connections", false, false},
		{"/settings/profile", false, false},
		{"/settings/password", false, false},
		{"/settings/notifications/subscription", false, false},
		{"/settings/personas/%64ev", false, false},
		{"/settings/personas/../agents", false, false},
		{"/settings/personas/dev/edit", false, false},
		{"/settings/personas/" + strings.Repeat("a", 65), false, false},
		{"/t/team/settings", false, false},
	} {
		doc := mustOrigin(appOrigin + tc.path)
		if navigationAllowed(doc) != (tc.get || tc.post) || servedRoute("GET", doc) != tc.get ||
			servedRoute("HEAD", doc) != tc.get || servedRoute("POST", doc) != tc.post {
			t.Errorf("unexpected settings document permissions for %s", doc)
		}
		api := mustOrigin(appOrigin + "/_/api/v1" + tc.path)
		if navigationAllowed(api) || servedRoute("GET", api) != (tc.get && tc.path != "/settings") ||
			servedRoute("HEAD", api) || servedRoute("POST", api) {
			t.Errorf("unexpected settings API permissions for %s", api)
		}
	}
}

func TestBridgeDesktopHeader(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		method, path, want string
	}{
		{"GET", "/settings/notifications", "1"},
		{"POST", "/settings/notifications", "1"},
		{"GET", "/_/api/v1/settings/notifications", "1"},
		{"GET", "/settings/agents", ""},
		{"GET", "/_/api/v1/settings/personas/notifications", ""},
		{"POST", "/settings/personas", ""},
	} {
		b := &bridge{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if got := r.Header.Get(localservice.DesktopHeader); got != tc.want {
				t.Errorf("%s %s: desktop header %q, want %q", tc.method, tc.path, got, tc.want)
			}
			return result(200, "", nil), nil
		})}
		r := httptest.NewRequest(tc.method, appOrigin+tc.path, nil)
		r.Header.Set("Origin", appOrigin)
		r.Header.Set(localservice.DesktopHeader, "forged")
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Errorf("%s %s: status %d", tc.method, tc.path, w.Code)
		}
	}
}

func TestSafeExternal(t *testing.T) {
	t.Parallel()
	for _, good := range []string{"https://example.org/a%20b?q=one%26two#part", "http://example.org:8080/"} {
		if got, ok := safeExternal(good); !ok || got.String() != good {
			t.Errorf("rejected or rewrote %q: %v", good, got)
		}
	}
	for _, bad := range []string{
		"https://user@example.org/", "https:///example.org", "https://arto.local./",
		"http://agent.arto.local/_/agent/cli", "file:///etc/hosts", "mailto:user@example.org",
		"https://example.org\\@elsewhere.invalid", "https://example.org/a\nb", "javascript:alert(1)",
	} {
		if _, ok := safeExternal(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func result(status int, body string, hdr http.Header) *http.Response {
	return &http.Response{StatusCode: status, Header: hdr, Body: io.NopCloser(strings.NewReader(body))}
}

func TestBridgeRejectsNonUIRequests(t *testing.T) {
	t.Parallel()
	b := &bridge{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected Unix request: %s %s", r.Method, r.URL)
		return nil, errors.New("unexpected request")
	})}
	for _, tc := range []struct {
		method, target, origin, site string
		want                         int
	}{
		{"POST", appOrigin + "/_/agent/cli", appOrigin, "", 404},
		{"GET", appOrigin + "/_/agent/mcp", "", "", 404},
		{"GET", appOrigin + "/_/api/v1/session", "", "cross-site", 403},
		{"GET", appOrigin + "/_/api/v1/settings/notifications", "null", "", 403},
		{"POST", appOrigin + "/settings/notifications", "", "", 403},
		{"POST", appOrigin + "/_/api/v1/library", appOrigin, "", 404},
		{"POST", appOrigin + "/mcp", appOrigin, "", 404},
		{"GET", appOrigin + "/admin", "", "", 404},
		{"GET", appOrigin + "/static/../settings", "", "", 404},
		{"GET", appOrigin + "/static/%2e%2e/settings", "", "", 404},
		{"GET", appOrigin + openPath, appOrigin, "", 404},
		{"GET", appOrigin + downloadPath, appOrigin, "", 404},
		{"GET", appOrigin + "/_/files/abc/2/original", "null", "", 403},
		{"GET", appOrigin + "/_/source/abc", "https://example.org", "", 403},
		{"GET", appOrigin + "/_/api/v1/artifacts/abc/source", "", "cross-site", 403},
		{"GET", "mygo://localhost:80/", "", "", 404},
		{"POST", appOrigin + "/p/abc/status", "", "", 403},
		{"POST", appOrigin + "/p/abc/status", "null", "", 403},
		{"GET", appOrigin + "/p/abc", "", "cross-site", 403},
		{"POST", appOrigin + "/p/abc/status?" + ticketKey + "=spoofed", appOrigin, "", 400},
	} {
		r := httptest.NewRequest(tc.method, tc.target, nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if tc.site != "" {
			r.Header.Set("Sec-Fetch-Site", tc.site)
		}
		w := httptest.NewRecorder()
		w.Header().Set("Access-Control-Allow-Origin", "*")
		b.ServeHTTP(w, r)
		if w.Code != tc.want || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s %s: code=%d headers=%v", tc.method, tc.target, w.Code, w.Header())
		}
	}
}

func TestBridgeFormAndSingleUseNotice(t *testing.T) {
	t.Parallel()
	var writes atomic.Int32
	var notices atomic.Int32
	b := &bridge{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Host != socketOrigin.Host || r.URL.Host != socketOrigin.Host || r.URL.Scheme != "http" ||
			r.Header.Get("Authorization") != "" || r.Header.Get("Forwarded") != "" || r.URL.Query().Has(ticketKey) {
			t.Errorf("forwarded unsafe request: %v", r)
		}
		if r.Method == http.MethodPost {
			writes.Add(1)
			body, _ := io.ReadAll(r.Body)
			if string(body) != "status=published" || r.ContentLength != -1 ||
				r.Header.Get("Origin") != socketOrigin.String() || r.Header.Get("Cookie") != "" {
				t.Errorf("forwarded form: %q %#v", body, r)
			}
			return result(303, "do not expose redirects", http.Header{
				"Location": {"/p/read-me--abc?view=source"},
				"Set-Cookie": {
					"session=skip; Path=/; HttpOnly",
					"arto_flash=published; Path=/; Max-Age=60; HttpOnly; SameSite=Lax",
				},
			}), nil
		}
		if c, err := r.Cookie(flashName); err == nil {
			if c.Value != "published" || r.URL.RequestURI() != "/p/read-me--abc?view=source" {
				t.Errorf("notice reached %s or was changed: %v", r.URL, c)
			}
			notices.Add(1)
		}
		return result(200, "artifact", http.Header{
			"Content-Security-Policy": {"default-src 'self'"},
			"Set-Cookie":              {"session=skip"},
		}), nil
	})}
	r := httptest.NewRequest("POST", appOrigin+"/p/abc/status", strings.NewReader("status=published"))
	r.ContentLength = 0
	r.Header.Set("Origin", appOrigin)
	r.Header.Set("Cookie", "arto_flash=forged")
	r.Header.Set("Authorization", "Bearer browser")
	r.Header.Set("Forwarded", "host=evil")
	w := httptest.NewRecorder()
	b.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Location") != "" || len(w.Result().Cookies()) != 0 {
		t.Fatalf("form handoff exposed transport state: %d %v %q", w.Code, w.Header(), w.Body.String())
	}
	if _, ok := b.handoff("/p/other/status"); ok {
		t.Fatal("handoff claimed from a different page")
	}
	nav, ok := b.handoff("/p/abc/status")
	if !ok || nav.target == "" {
		t.Fatal("missing form handoff")
	}
	if _, ok := b.handoff("/p/abc/status"); ok {
		t.Fatal("handoff claimed twice")
	}
	for _, rewritten := range []string{
		strings.Replace(nav.target, "view=source", "view=html", 1),
		strings.Replace(nav.target, "--abc", "--other", 1),
	} {
		b.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", rewritten, nil))
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", nav.target, nil)
			r.Header.Set("Cookie", "arto_flash=forged")
			b.ServeHTTP(w, r)
			if w.Code != 200 || w.Header().Get("Content-Security-Policy") != "default-src 'self'" ||
				len(w.Result().Cookies()) != 0 || w.Body.String() != "artifact" {
				t.Errorf("bad GET response: %d %v %q", w.Code, w.Header(), w.Body.String())
			}
		})
	}
	wg.Wait()
	if writes.Load() != 1 || notices.Load() != 1 {
		t.Fatalf("writes=%d notices=%d", writes.Load(), notices.Load())
	}
}

func TestRedirectPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		method, from, to string
		code             int
		want             bool
	}{
		{"GET", "/p/abc", "/p/slug--abc", 301, true},
		{"GET", "/p/abc", "/_/api/v1/artifacts/slug--abc", 301, false},
		{"GET", "/p/abc?panel=details", "/p/abc/slug?panel=details", 301, true},
		{"GET", "/p/abc/old-slug?panel=details", "/p/slug--abc?panel=details", 301, true},
		{"GET", "/p/old-slug--abc", "/p/slug--another", 301, false},
		{"GET", "/p/abc", "/p/slug--abc?panel=details", 301, false},
		{"POST", "/p/abc/status", "/p/abc/status", 303, true},
		{"POST", "/p/abc/status", "/p/slug--abc?panel=details&view=source", 303, true},
		{"POST", "/p/abc/status", "/p/slug--abc?panel=details&view=html&view=source", 303, false},
		{"POST", "/p/abc/delete", "/", 303, true},
		{"POST", "/p/abc/delete", "/?q=note&type=page&type=markdown&sort=title&offset=30", 303, true},
		{"POST", "/p/abc/delete", "/?sort=title&sort=created", 303, false},
		{"POST", "/p/abc/delete", "/?type=unexpected", 303, false},
		{"POST", "/p/abc/delete", "/?next=evil", 303, false},
		{"POST", "/p/abc/status", "/p/slug--abc?from=type%3Dpage%26type%3Dmarkdown%26view%3Dgrid&panel=details", 303, true},
		{"POST", "/p/abc/status", "/p/slug--abc?from=_arto_navigation%3Dspoofed", 303, false},
		{"POST", "/p/abc/status", "/p/slug--abc?from=from%3Dq%253Dname", 303, false},
		{"POST", "/p/abc/delete", "/p/abc/slug", 303, false},
		{"POST", "/media/abc/delete", "/media", 303, true},
		{"POST", "/settings/notifications", "/settings/notifications", 303, true},
		{"POST", "/settings/notifications", "/_/api/v1/settings/notifications", 303, false},
		{"POST", "/settings/personas", "/_/api/v1/settings/personas?notice=persona-created", 303, false},
		{"POST", "/settings/personas/old", "/settings/personas/new?notice=persona-saved", 303, true},
		{"POST", "/settings/personas", "/settings/personas?notice=persona-created", 303, true},
		{"POST", "/p/abc/status", "//malicious.test/p/abc/slug", 303, false},
		{"POST", "/p/abc/status", "mygo://localhost/p/abc/slug", 303, false},
		{"POST", "/p/abc/status", "/p/abc/%73lug", 303, false},
		{"POST", "/p/abc/status", "/p/abc/slug#" + ticketKey, 303, false},
		{"POST", "/p/abc/status", "/p/abc/slug?" + ticketKey + "=forged", 303, false},
		{"POST", "/p/abc/status", "/p/abc/slug", 307, false},
	} {
		t.Run(fmt.Sprintf("%s_%d_%s_%s", tc.method, tc.code, tc.from, tc.to), func(t *testing.T) {
			from, err := url.Parse(tc.from)
			if err != nil {
				t.Fatal(err)
			}
			if got := redirectTarget(tc.method, from, tc.code, []string{tc.to}); (got != nil) != tc.want {
				t.Fatalf("redirect from %s to %s = %v", tc.from, tc.to, got)
			}
		})
	}
}

// Before the service answers, the window shows the shell's own launch page:
// its assets come from this binary and nothing else is served.
func TestBridgeLaunchesWithoutTheService(t *testing.T) {
	t.Parallel()
	launch, err := ui.LocalLaunch(ui.Site{Name: "Arto"})
	if err != nil {
		t.Fatal(err)
	}
	b := &bridge{launch: launch}
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		b.ServeHTTP(w, httptest.NewRequest(http.MethodGet, appOrigin+path, nil))
		return w
	}
	page := get(launchPath)
	if page.Code != http.StatusOK || strings.Contains(page.Body.String(), "js/launch.js") {
		t.Fatalf("launch page: %d, or it navigates by itself", page.Code)
	}
	css := ui.AssetURL("css/app.css")
	if !strings.Contains(page.Body.String(), css) {
		t.Fatalf("launch page does not use %s", css)
	}
	if got := get(css).Code; got != http.StatusOK {
		t.Errorf("stylesheet before the service: %d", got)
	}
	if got := get("/").Code; got != http.StatusServiceUnavailable {
		t.Errorf("library before the service: %d", got)
	}
}
