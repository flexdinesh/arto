package ui

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// Source opens over the artifact and closing it returns to the same place.
func TestSourceViewerBrowser(t *testing.T) {
	t.Parallel()
	set := template.Must(template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html"))
	template.Must(set.Parse(`{{define "page"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="{{asset "css/app.css"}}"><title>{{if .Source}}Source{{else}}Artifact{{end}}</title>
<script type="module" src="{{asset "js/source-viewer.js"}}"></script></head>
<body><main id="main">
{{if .Source}}<section class="viewer source" data-source-viewer aria-labelledby="source-title">
<header class="viewer__bar"><h1 id="source-title">Notes</h1>
<div class="viewer__actions"><a href="/" data-source-close>Close source</a></div></header>
<div class="source__body">{{template "ui-source" (props "label" "Page source" "lines" .Source)}}
<a href="/?view=source&amp;line=2" data-source-step>Next page</a></div></section>
{{else}}<div style="height: 3000px">Artifact</div>
<details data-menu style="position: fixed; top: 0"><summary>More</summary><div class="pick__panel">
<a href="/?view=source" data-source-open>View source</a>
<button type="button" data-copy-file="/file" hidden><span data-copy-label>Copy file</span></button></div></details>{{end}}
</main>{{if not .Source}}<script type="module" src="/exercise.js"></script>{{end}}</body></html>{{end}}`))
	exercise, err := os.ReadFile("testdata/source-viewer-browser.js")
	if err != nil {
		t.Fatal(err)
	}
	type line struct {
		Number int
		HTML   template.HTML
	}
	results := make(chan browserResult, 1)
	mux := http.NewServeMux()
	mux.Handle("GET /static/", Handler())
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		var source []line
		if q := r.URL.Query(); q.Get("line") == "2" {
			source = []line{{2, "second"}}
		} else if q.Get("view") == "source" {
			source = []line{{1, "&lt;b&gt;first&lt;/b&gt;"}}
		}
		if err := set.ExecuteTemplate(w, "page", map[string]any{"Source": source}); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("GET /file", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=notes.txt")
		_, _ = w.Write([]byte("<b>first</b>\r\nsecond"))
	})
	mux.HandleFunc("GET /exercise.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(exercise)
	})
	mux.HandleFunc("POST /result", func(w http.ResponseWriter, r *http.Request) {
		var result browserResult
		if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		results <- result
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	if result := runArtifactTLSBrowser(t, server, results); !result.Passed {
		t.Fatal(result.Detail)
	}
}
