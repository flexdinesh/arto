package e2e

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

const (
	api = "/_/api/v1"
	// An installation that chose the removed Go interface still starts.
	// Append to the storage tables, after the root and server settings.
	retiredUI = "\n[ui]\nreact = false\n"
)

var reactModule = regexp.MustCompile(`<script type="module" src="(/static/spa/[^"]+\.js)"`)

// Exercise the document and its data separately. A 200 from the shell
// alone cannot establish that a deep link loads the right record.
func reactDocument(t *testing.T, c *http.Client, target string) string {
	t.Helper()
	body := expect(t, c, target, http.StatusOK)
	if !strings.Contains(body, `id="root"`) || !reactModule.MatchString(body) {
		t.Fatalf("GET %s did not load the React app", target)
	}
	return body
}

func checkReactEntry(t *testing.T, c *http.Client, base, body string) {
	t.Helper()
	match := reactModule.FindStringSubmatch(body)
	if match == nil {
		t.Fatal("missing React entry")
	}
	r := get(t, c, base+match[1])
	r.wantStatus(t, "GET "+match[1], http.StatusOK)
	if r.body == "" || !strings.Contains(r.header.Get("Content-Type"), "javascript") {
		t.Fatalf("missing embedded module %s", match[1])
	}
}

func readAPI(t *testing.T, c *http.Client, target string, dst any) string {
	t.Helper()
	r := get(t, c, target)
	r.wantStatus(t, "GET "+target, http.StatusOK)
	if !strings.HasPrefix(r.header.Get("Content-Type"), "application/json") || r.header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("GET %s did not return private, non-cacheable JSON", target)
	}
	if err := json.Unmarshal([]byte(r.body), dst); err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	return r.body
}

type libraryItem struct{ ID, Title, Path string }

type libraryResult struct {
	Items []libraryItem
	Total int
	raw   string
}

func (l libraryResult) contains(path string) bool {
	for _, item := range l.Items {
		if item.Path == path {
			return true
		}
	}
	return false
}

// base includes the team prefix when teams are enabled.
func reactLibrary(t *testing.T, c *http.Client, base, query string) libraryResult {
	t.Helper()
	suffix := ""
	if query != "" {
		suffix = "?q=" + url.QueryEscape(query)
	}
	body := reactDocument(t, c, base+"/"+suffix)
	var l libraryResult
	l.raw = body + readAPI(t, c, base+api+"/library"+suffix, &l)
	if l.Items == nil || l.Total < len(l.Items) || l.Total > 0 && len(l.Items) == 0 {
		t.Fatalf("invalid library response from %s", base)
	}
	return l
}
