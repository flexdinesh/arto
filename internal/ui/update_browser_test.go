package ui

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// A page left open while the server is updated offers to reload when it comes
// back into view. Closing the prompt lasts until a newer build, a server that
// cannot answer properly changes nothing, and the reloaded page is current.
func TestUpdatePromptBrowser(t *testing.T) {
	t.Parallel()
	result := make(chan browserResult, 1)
	pages := template.Must(template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html"))
	bindRender(pages)
	pages = template.Must(pages.Parse(`<!doctype html><html><head><link rel="stylesheet" href="{{asset "css/app.css"}}"></head><body>
{{template "ui-update" (props "site" "arto" "build" .Build)}}
<script type="module">
import { checkForUpdate } from {{asset "js/update.js"}};
const report = (passed, detail) => fetch("/result", { method: "POST", body: JSON.stringify({ passed, detail }) });
const own = document.querySelector("[data-update]").dataset.update;
const panel = document.querySelector("[data-update-panel]");
const deploy = (build) => fetch("/deploy?build=" + build, { method: "POST" });
const see = async (want, what) => { if (panel.hidden === want) { await report(false, what); throw new Error(what); } };
if (own === "cccccccccccc") {
  await checkForUpdate();
  await report(panel.hidden, "the reloaded page still offers a reload");
} else {
  await checkForUpdate();
  await see(false, "prompt on a current page");
  await deploy("bbbbbbbbbbbb");
  await checkForUpdate();
  await see(true, "no prompt after an update");
  panel.querySelector("[data-update-close]").click();
  await see(false, "Close left the prompt open");
  await checkForUpdate();
  await see(false, "the closed prompt came back for the same build");
  await deploy("<html>sign in to this network");
  await checkForUpdate();
  await see(false, "prompt for an answer that is not a build");
  await deploy("cccccccccccc");
  await checkForUpdate();
  await see(true, "no prompt for a newer build");
  panel.querySelector("[data-update-reload]").click();
}
</script></body></html>`))
	var build atomic.Value
	build.Store("aaaaaaaaaaaa")
	current := func() string {
		s, _ := build.Load().(string)
		return s
	}
	mux := http.NewServeMux()
	Register(mux)
	// A deploy replaces the server: each request sees the build of the moment.
	mux.HandleFunc("GET "+BuildPath, func(w http.ResponseWriter, r *http.Request) {
		server := http.NewServeMux()
		RegisterPWA(server, Site{Build: current()}, false)
		server.ServeHTTP(w, r)
	})
	mux.HandleFunc("POST /deploy", func(_ http.ResponseWriter, r *http.Request) { build.Store(r.URL.Query().Get("build")) })
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if err := pages.Execute(w, Site{Build: current()}); err != nil {
			t.Error(err)
		}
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
