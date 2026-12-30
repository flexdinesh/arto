package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

// A cold start on a slow server shows the launch page, then the library the
// worker was waiting for, at a clean address. The library sees a referrer
// only when the launch page asked for it: the cold start sends none.
func TestLaunchBrowser(t *testing.T) {
	t.Parallel()
	result := make(chan browserResult, 1)
	var slow atomic.Bool
	launched := make(chan struct{})
	var once sync.Once
	mux := http.NewServeMux()
	Register(mux)
	RegisterPWA(mux, Site{Name: "arto"}, false)
	page := func(w http.ResponseWriter, attrs, script string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<!doctype html><html><body %s><script type="module">import %q;%s</script></body></html>`,
			attrs, AssetURL("js/pwa.js"), script)
	}
	// setup registers the worker as signed in, then opens "/" without a
	// referrer, as an app icon does.
	mux.HandleFunc("GET /setup", func(w http.ResponseWriter, _ *http.Request) {
		page(w, "data-signed-in", `
const registration = await navigator.serviceWorker.ready;
const name = (await caches.keys()).find((key) => key.startsWith("arto-"));
while (!(await (await caches.open(name)).match("/launch?signed-in")) || !navigator.serviceWorker.controller)
  await new Promise((resolve) => setTimeout(resolve, 20));
await fetch("/slow", {method: "POST"});
const link = document.createElement("a");
link.href = "/"; link.rel = "noreferrer";
document.body.append(link); link.click();`)
	})
	mux.HandleFunc("POST /slow", func(w http.ResponseWriter, _ *http.Request) { slow.Store(true) })
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if !slow.Load() {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		// The library answers only once the launch page has asked for it (the
		// browser preloads that request), however slow this machine is.
		if r.URL.Query().Has("launched") {
			once.Do(func() { close(launched) })
		}
		select {
		case <-launched:
		case <-r.Context().Done():
			return
		}
		page(w, "", fmt.Sprintf(`
await fetch("/result", {method: "POST", body: JSON.stringify({
  passed: %t && location.href === location.origin + "/" && new URL(document.referrer).search === "",
  detail: "address " + location.href + ", from " + document.referrer + ", served %s"})});`,
			!r.URL.Query().Has("launched"), r.URL.RequestURI()))
	})
	mux.HandleFunc("POST /result", func(w http.ResponseWriter, r *http.Request) {
		var got browserResult
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case result <- got:
		default:
		}
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	if got := runArtifactTLSBrowser(t, server, result); !got.Passed {
		t.Fatal(got.Detail)
	}
}
