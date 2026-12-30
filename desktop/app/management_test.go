package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestManagementRoutes(t *testing.T) {
	t.Parallel()
	status := mustOrigin(appOrigin + "/p/abc/status")
	if redirectTarget("POST", status, 303, []string{"/p/doc--abc?group=abc&panel=details"}) == nil ||
		redirectTarget("POST", status, 303, []string{"/p/doc--abc?group=../admin"}) != nil {
		t.Fatal("expected only valid group IDs in status redirects")
	}
	for _, path := range []string{
		"/groups/new?kind=series", "/s/abc?mode=edit", "/c/abc?mode=add",
		"/media/abc/view", "/p/abc/metadata/edit", "/p/abc/add-to",
		"/p/abc/revisions/2", "/p/abc/revisions/2/diff",
	} {
		u := mustOrigin(appOrigin + path)
		if !navigationAllowed(u) || !servedRoute("GET", u) || servedRoute("POST", u) {
			t.Errorf("expected a read-only document at %s", u)
		}
	}
	for _, tc := range []struct {
		resource string
		post     bool
	}{
		{"groups", false}, {"groups/new?kind=collection", true}, {"groups/abc", true},
		{"media?offset=20", false}, {"media/abc", false},
		{"artifacts/abc/details", false}, {"artifacts/title--abc/details", false}, {"artifacts/abc/metadata", true},
		{"artifacts/abc/add-to", true}, {"artifacts/abc/revisions/2", false},
		{"artifacts/abc/revisions/2/diff", false},
	} {
		u := mustOrigin(appOrigin + "/_/api/v1/" + tc.resource)
		if navigationAllowed(u) || !servedRoute("GET", u) || servedRoute("POST", u) != tc.post ||
			servedRoute("HEAD", u) || servedRoute("PUT", u) {
			t.Errorf("unexpected API permissions for %s", u)
		}
	}
	for _, path := range []string{
		"/p/abc/visibility", "/media/abc/view/extra", "/t/team/media/abc/view", "/media/%61bc/view",
		"/p/abc/revisions/0", "/_/api/v1/artifacts/abc/revisions/01", "/_/api/v1/artifacts/abc/visibility",
		"/_/api/v1/artifacts/abc/metadata/edit", "/_/api/v1/media/abc/delete",
		"/_/api/v1/groups/%61bc", "/_/api/v1/groups/abc/edit", "/_/api/v1/groups/../groups/new",
	} {
		u := mustOrigin(appOrigin + path)
		if navigationAllowed(u) || servedRoute("GET", u) || servedRoute("POST", u) {
			t.Errorf("unexpected management route %s", u)
		}
	}
	if redirectTarget("POST", mustOrigin(appOrigin+"/p/abc/status"), 303, []string{"/p/abc/add-to"}) != nil {
		t.Error("Add To treated as a legacy reader redirect")
	}
}

func TestManagementFormBridge(t *testing.T) {
	t.Parallel()
	const path = "/_/api/v1/artifacts/abc/metadata"
	const form = "application/x-www-form-urlencoded;charset=UTF-8"
	const json = "application/json; charset=utf-8"
	const data = "title=New+title"
	const reply = "{\"saved\":true}"
	for _, tc := range []struct {
		origin, contentType string
		status              int
		responseType        string
		want                int
	}{
		{"", form, 0, "", 403},
		{"null", form, 0, "", 403},
		{appOrigin, "text/plain", 0, "", 415},
		{appOrigin, form, 200, json, 200},
		{appOrigin, form, 409, json, 409},
		{appOrigin, form, 200, "text/html", 502},
		{appOrigin, form, 303, json, 502},
	} {
		b := &bridge{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(r.Body)
			if tc.status == 0 || r.Method != "POST" || r.URL.String() != socketOrigin.String()+path ||
				r.Header.Get("Origin") != socketOrigin.String() || r.Header.Get("Cookie") != "" ||
				r.Header.Get("Content-Type") != form || err != nil || string(body) != data {
				t.Fatalf("unexpected upstream form %v, body %q, err %v", r, body, err)
			}
			h := http.Header{
				"Content-Type": {tc.responseType},
				"Set-Cookie":   {"arto_flash=forged; Path=/; Max-Age=60; HttpOnly; SameSite=Lax"},
			}
			if tc.status == 303 {
				h.Set("Location", "/p/title--abc")
			}
			return result(tc.status, reply, h), nil
		})}
		r := httptest.NewRequest("POST", appOrigin+path, strings.NewReader(data))
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		r.Header.Set("Content-Type", tc.contentType)
		r.Header.Set("Cookie", "arto_flash=forged")
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		if _, ok := b.handoff(path); ok || w.Code != tc.want || w.Header().Get("Location") != "" ||
			len(w.Result().Cookies()) != 0 || (w.Body.String() == reply) != (tc.status == tc.want) {
			t.Errorf("%+v: response %d %v %q", tc, w.Code, w.Header(), w.Body.String())
		}
	}
}

func TestRevisionDownloadIntent(t *testing.T) {
	t.Parallel()
	const revision = "/p/abc/revisions/3"
	const original = "/_/files/abc/revisions/3/original"
	const previous = "/_/files/abc/revisions/2/original"
	for _, tc := range []struct {
		page, target string
		allow        bool
	}{
		{revision, original, true},
		{revision + "/diff", original, true},
		{revision + "/diff", previous, true},
		{revision, previous, false},
		{revision + "/diff", "/_/files/abc/revisions/1/original", false},
		{revision + "/diff", "/_/files/abc/revisions/4/original", false},
		{revision, "/_/files/other/revisions/3/original", false},
		{revision, "/_/files/abc/3/original", false},
		{revision, "/_/source/abc", false},
		{revision, original + "?v=4", false},
		{"/p/abc", original, false},
		{"/p/abc/add-to", "/_/source/abc", false},
	} {
		q := url.Values{"from": {tc.page}, "url": {appOrigin + tc.target}, "key": {"window"}}
		u := mustOrigin(appOrigin + downloadPath + "?" + q.Encode())
		action, target := nativeIntent(u, "window", true)
		wantAction, wantTarget := "", ""
		if tc.allow {
			wantAction, wantTarget = downloadPath, tc.target
		}
		if action != wantAction || target != wantTarget {
			t.Errorf("%s → %s: got %q %q", tc.page, tc.target, action, target)
		}
	}
}
