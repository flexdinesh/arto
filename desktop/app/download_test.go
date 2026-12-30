package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeIntent(t *testing.T) {
	t.Parallel()
	const source = appOrigin + "/_/source/abc"
	const external = "https://example.org/a%20b#part"
	for _, tc := range []struct {
		action, from, target, key string
		gesture                   bool
		want                      string
	}{
		{openPath, "", external, "window", true, external},
		{openPath, "", source, "window", true, ""},
		{downloadPath, "/p/title--abc", source, "window", true, "/_/source/abc"},
		{downloadPath, "/p/abc", appOrigin + "/_/files/abc/1/original", "window", true, "/_/files/abc/1/original"},
		{downloadPath, "/p/abc", source, "wrong", true, ""},
		{downloadPath, "/p/abc", source, "window", false, ""},
		{downloadPath, "/p/other", source, "window", true, ""},
		{downloadPath, "/_/artifacts/abc", source, "window", true, ""},
		{downloadPath, "/p/abc", source + "?next=evil", "window", true, ""},
		{downloadPath, "/p/abc", appOrigin + "/_/files/abc/1/page", "window", true, ""},
		{downloadPath, "/p/abc", appOrigin + "/_/agent/cli", "window", true, ""},
		{downloadPath, "/p/abc", "mygo://other/_/source/abc", "window", true, ""},
		{downloadPath, "/p/abc", external, "window", true, ""},
	} {
		q := url.Values{"key": {tc.key}, "url": {tc.target}}
		if tc.from != "" {
			q.Set("from", tc.from)
		}
		u := mustOrigin(appOrigin + tc.action + "?" + q.Encode())
		action, target := nativeIntent(u, "window", tc.gesture)
		if target != tc.want || target != "" && action != tc.action || target == "" && action != "" {
			t.Errorf("%s gesture=%v: got %q %q", u, tc.gesture, action, target)
		}
	}
}

func TestSaveOriginal(t *testing.T) {
	t.Parallel()
	const path = "/_/files/abc/3/original"
	const data = "\x00\xff\r\n\xef\xbb\xbf"
	const disposition = "attachment; filename*=utf-8''r%C3%A9sum%C3%A9.png"
	for _, tc := range []struct {
		name        string
		status      int
		disposition string
		length      int64
	}{
		{"complete", 200, disposition, int64(len(data))},
		{"cancel", 200, disposition, int64(len(data))},
		{"truncated", 200, disposition, int64(len(data)) + 1},
		{"partial", 206, disposition, int64(len(data))},
		{"stale", 409, disposition, int64(len(data))},
		{"redirect", 302, disposition, int64(len(data))},
		{"inline", 200, "inline; filename=original.png", int64(len(data))},
		{"changed", 200, "attachment; filename=other.png", int64(len(data))},
		{"unsafe", 200, "attachment; filename=\"../bad.png\"", int64(len(data))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, "chosen.png")
			if err := os.WriteFile(dest, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			var asked, fetched bool
			b := &bridge{transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != socketOrigin.String()+path || r.Host != socketOrigin.Host || len(r.Header) != 0 {
					t.Fatalf("unexpected native request %v", r)
				}
				if r.Method == "HEAD" && !asked {
					h := http.Header{"Content-Disposition": {disposition}}
					if tc.name == "unsafe" {
						h.Set("Content-Disposition", tc.disposition)
					}
					return result(200, "", h), nil
				}
				if r.Method != "GET" || !asked || fetched {
					t.Fatalf("unexpected %s", r.Method)
				}
				fetched = true
				res := result(tc.status, data, http.Header{"Content-Disposition": {tc.disposition}, "Location": {"https://example.org/"}})
				res.ContentLength = tc.length
				return res, nil
			})}
			err := b.saveOriginal(t.Context(), path, func(name string) (string, error) {
				if name != "résumé.png" || asked {
					t.Fatalf("suggested name %q", name)
				}
				asked = true
				if tc.name == "cancel" {
					return "", nil
				}
				return dest, nil
			})
			want := "old"
			if tc.name == "complete" {
				want = data
			}
			if (err == nil) != (tc.name == "complete" || tc.name == "cancel") || asked != (tc.name != "unsafe") || fetched != (asked && tc.name != "cancel") {
				t.Fatalf("asked=%v fetched=%v err=%v", asked, fetched, err)
			}
			got, readErr := os.ReadFile(dest)
			if readErr != nil || string(got) != want {
				t.Fatalf("saved %q err=%v", got, readErr)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
				t.Fatalf("unexpected files %v err=%v", files, err)
			}
		})
	}
}
