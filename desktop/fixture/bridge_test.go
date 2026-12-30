package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnixPageContract(t *testing.T) {
	f, err := newFixture()
	if err != nil {
		t.Fatal(err)
	}
	socket, done, err := f.listen()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(done)
	for name, mode := range map[string]os.FileMode{socket: 0o600, filepath.Dir(socket): 0o700} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Fatalf("%s permissions = %o, want %o", name, info.Mode().Perm(), mode)
		}
	}
	transport := socketTransport(socket)
	t.Cleanup(transport.CloseIdleConnections)
	bridge := schemeBridge(transport, nil)
	for _, tc := range []struct{ method, path, origin, site string }{
		{"POST", "/mcp", appOrigin, "same-origin"},
		{"GET", "/mcp", "", ""},
		{"GET", "/static/../mcp", "", ""},
		{"GET", "/static/%2e%2e/mcp", "", ""},
		{"GET", "/static//../mcp", "", ""},
		{"POST", postPath, appOrigin, ""},
		{"GET", "/login", "", ""},
	} {
		rec := issue(bridge, tc.method, tc.path, tc.origin, tc.site)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d", tc.method, tc.path, rec.Code)
		}
	}
	for _, origin := range []string{"", "null", "https://example.invalid", "mygo://other"} {
		if rec := issue(bridge, "POST", statusPath, origin, ""); rec.Code != http.StatusForbidden {
			t.Errorf("POST Origin=%q = %d", origin, rec.Code)
		}
	}
	if rec := issue(bridge, "POST", statusPath, appOrigin, "cross-site"); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site POST returned %d", rec.Code)
	}
	if rec := issue(bridge, "GET", postPath, "null", ""); rec.Code != http.StatusForbidden {
		t.Errorf("opaque-origin GET returned %d", rec.Code)
	}
	if f.agent.Load() != 0 || f.changes.Load() != 0 {
		t.Fatal("excluded request reached a service handler")
	}

	req := httptest.NewRequest("POST", appOrigin+statusPath, io.NopCloser(strings.NewReader("status=published")))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", appOrigin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	response := httptest.NewRecorder()
	bridge.ServeHTTP(response, req)
	cookies := response.Result().Cookies()
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != appOrigin+postPath ||
		len(cookies) != 1 || cookies[0].Name != flashName || cookies[0].MaxAge != 60 {
		t.Fatalf("POST returned %d %v", response.Code, response.Header())
	}
	get := httptest.NewRequest("GET", appOrigin+postPath, nil)
	get.AddCookie(cookies[0])
	notice := httptest.NewRecorder()
	bridge.ServeHTTP(notice, get)
	cleared := notice.Result().Cookies()
	if notice.Code != http.StatusOK || !strings.Contains(notice.Body.String(), "Artifact published.") ||
		len(cleared) != 1 || cleared[0].Name != flashName || cleared[0].MaxAge != -1 {
		t.Fatalf("notice = %d %v", notice.Code, notice.Header())
	}
	again := issue(bridge, "GET", postPath, "", "")
	if strings.Contains(again.Body.String(), "Artifact published.") || f.notices.Load() != 1 || f.changes.Load() != 1 {
		t.Fatal("expected one mutation and one notice")
	}
	for _, document := range []string{framePath, "/static/interactive.html"} {
		rec := issue(bridge, "GET", document, "", "")
		policy := rec.Header().Get("Content-Security-Policy")
		if rec.Code != http.StatusOK || !strings.Contains(policy, "frame-ancestors 'self'; sandbox allow-scripts") ||
			rec.Header().Get("Referrer-Policy") != "no-referrer" ||
			!strings.Contains(rec.Header().Get("Permissions-Policy"), "camera=()") {
			t.Errorf("document %s = %d %v", document, rec.Code, rec.Header())
		}
	}
}

func issue(bridge http.Handler, method, path, origin, site string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, appOrigin+path, nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if site != "" {
		req.Header.Set("Sec-Fetch-Site", site)
	}
	rec := httptest.NewRecorder()
	bridge.ServeHTTP(rec, req)
	return rec
}

func TestForwardingPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, location string
		status, want   int
	}{
		{"post redirect", postPath, 303, 303},
		{"external redirect", "https://example.invalid" + postPath, 303, 502},
		{"authority redirect", "//localhost" + postPath, 303, 502},
		{"agent redirect", "/mcp", 303, 502},
		{"method preserving redirect", postPath, 307, 502},
		{"duplicate redirects", postPath, 303, 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bridge := schemeBridge(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != originHTTP+statusPath || r.Host != socketHost || r.Header.Get("Origin") != originHTTP ||
					r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" ||
					r.Header.Get("X-Forwarded-Host") != "" {
					t.Errorf("unexpected upstream request %s %s %v", r.URL, r.Host, r.Header)
				}
				h := http.Header{"Location": {tc.location}, "Cache-Control": {"private, no-store"}}
				if tc.name == "duplicate redirects" {
					h.Add("Location", postPath)
				}
				h.Add("Set-Cookie", "arto_session=secret; Path=/; HttpOnly; SameSite=Lax")
				h.Add("Set-Cookie", "arto_flash=value; Domain=example.invalid; Path=/; HttpOnly; SameSite=Lax")
				h.Add("Access-Control-Allow-Origin", "*")
				return &http.Response{StatusCode: tc.status, Header: h, Body: http.NoBody}, nil
			}), nil)
			r := httptest.NewRequest("POST", appOrigin+statusPath, nil)
			r.Host = "example.invalid"
			r.Header.Set("Origin", appOrigin)
			r.Header.Set("Authorization", "Bearer marker")
			r.Header.Set("Cookie", "arto_session=marker")
			r.Header.Set("X-Forwarded-Host", "example.invalid")
			rec := httptest.NewRecorder()
			bridge.ServeHTTP(rec, r)
			if rec.Code != tc.want || rec.Header().Get("Set-Cookie") != "" ||
				rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("got %d %v", rec.Code, rec.Header())
			}
		})
	}
}

func TestHostRedirectCarriesOnlyOneNotice(t *testing.T) {
	f, err := newFixture()
	if err != nil {
		t.Fatal(err)
	}
	socket, done, err := f.listen()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(done)
	transport := socketTransport(socket)
	t.Cleanup(transport.CloseIdleConnections)
	redirects := &hostRedirect{}
	bridge := schemeBridge(transport, redirects)

	req := httptest.NewRequest("POST", appOrigin+statusPath, strings.NewReader("status=published"))
	req.Header.Set("Origin", appOrigin)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res := httptest.NewRecorder()
	bridge.ServeHTTP(res, req)
	if res.Code != http.StatusOK || res.Body.Len() != 0 || res.Header().Get("Location") != "" ||
		len(res.Result().Cookies()) != 0 || f.changes.Load() != 1 {
		t.Fatalf("host redirect staging returned %d %v (%d writes)", res.Code, res.Header(), f.changes.Load())
	}
	destination := redirects.destination()
	if !strings.HasPrefix(destination, appOrigin+postPath+"?_fixture_notice=") || redirects.destination() != "" {
		t.Fatalf("invalid host navigation %q", destination)
	}
	get := func(target string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", target, nil)
		r.AddCookie(&http.Cookie{Name: flashName, Value: flashValue})
		w := httptest.NewRecorder()
		bridge.ServeHTTP(w, r)
		return w
	}
	if strings.Contains(get(appOrigin+postPath+"?_fixture_notice=forged").Body.String(), "Artifact published.") {
		t.Fatal("page-supplied flash cookie or forged ticket was accepted")
	}
	// Even if a navigation is requested twice, only one request receives
	// the private notice held for this window.
	results := make(chan *httptest.ResponseRecorder, 2)
	go func() { results <- get(destination) }()
	go func() { results <- get(destination) }()
	notices := 0
	for range 2 {
		page := <-results
		if page.Code != http.StatusOK || len(page.Result().Cookies()) != 0 {
			t.Fatalf("redirect GET returned %d %v", page.Code, page.Header())
		}
		if strings.Contains(page.Body.String(), "Artifact published.") {
			notices++
		}
	}
	if notices != 1 || f.notices.Load() != 1 {
		t.Fatalf("expected one notice, saw %d in replies and %d at service", notices, f.notices.Load())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
