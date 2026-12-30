package ui

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestImageReaderBrowser(t *testing.T) {
	t.Parallel()
	set := template.Must(template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html"))
	template.Must(set.Parse(`{{define "fixture"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="{{asset "css/app.css"}}"><style>[data-image-stage] { block-size: 200px; }</style><title>Image stage fixture</title></head>
<body><main style="width: min(100%, 340px)">{{range .}}{{template "ui-image-file" .}}{{end}}</main>
<script type="module" src="/exercise.js"></script></body></html>{{end}}`))
	exercise, err := os.ReadFile("testdata/image-reader-browser.js")
	if err != nil {
		t.Fatal(err)
	}
	fixture := func(name string, width, height int, animation string) map[string]any {
		return map[string]any{"Image": map[string]any{
			"Descriptor": map[string]any{"Name": name, "Width": width, "Height": height, "SizeBytes": int64(220),
				"Image": map[string]any{"Animated": animation != ""}},
			"Alt": "A blue rectangle", "PreviewURL": "/poster", "DetailURL": "/detail", "OriginalURL": "/original",
			"AnimationURL": animation,
		}}
	}
	results := make(chan browserResult, 1)
	mux := http.NewServeMux()
	mux.Handle("GET /static/", Handler())
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'")
		images := []map[string]any{
			fixture("wide-sample.svg", 960, 480, "/animation"),
			fixture("small-sample.svg", 24, 12, ""),
			fixture("portrait-sample.svg", 480, 960, ""),
		}
		if err := set.ExecuteTemplate(w, "fixture", images); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("GET /exercise.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(exercise)
	})
	mux.HandleFunc("GET /{variant}", func(w http.ResponseWriter, r *http.Request) {
		const poster = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="12"><rect width="24" height="12" fill="#328ac7"/></svg>`
		data := poster
		switch r.PathValue("variant") {
		case "poster", "detail":
		case "animation":
			data = strings.Replace(poster, `fill="#328ac7"/>`, `fill="#328ac7"><animate attributeName="width" values="12;24" dur="1s" repeatCount="indefinite"/></rect>`, 1)
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(data))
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
	if got := runArtifactTLSBrowser(t, server, results, artifactBrowserOptions{touch: true}); !got.Passed {
		t.Fatal(got.Detail)
	}
}
