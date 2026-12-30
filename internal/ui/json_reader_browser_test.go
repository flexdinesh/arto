package ui

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestJSONReaderBrowser(t *testing.T) {
	t.Parallel()
	const integer = "9007199254740993"
	source := "{\"size\": " + integer + ", \"data\":[\"" + strings.Repeat("a", 320<<10) +
		"\",{\"~late/key\":false,\"__proto__\":\"<img src=bad>\"}]}\r\n"
	arrayStart := strings.IndexByte(source, '[')
	arrayEnd := strings.LastIndexByte(source, ']') + 1
	first := map[string]any{"kind": "number", "key": `"size"`, "index": 0, "start": 9, "end": 25, "entry": 1,
		"keyStart": 1, "keyEnd": 7, "preview": integer}
	second := map[string]any{"kind": "array", "key": `"data"`, "index": 1, "count": 2,
		"start": arrayStart, "end": arrayEnd, "entry": 27, "keyStart": 27, "keyEnd": 33}
	root := map[string]any{"kind": "object", "index": 0, "count": 2, "start": 0, "end": len(source) - 2}
	initial, err := json.Marshal(map[string]any{"root": root, "rows": []map[string]any{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	set := template.Must(template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html"))
	template.Must(set.Parse(`{{define "json-fixture"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="{{asset "css/app.css"}}"><title>JSON fixture</title></head>
<body><main style="width: min(100%, 320px)">{{template "ui-json-file" .}}
<section id="source" data-json-reader data-view="original" data-source="/original" data-size="{{.Descriptor.SizeBytes}}" data-worker="{{asset "js/json-worker.js"}}">
{{template "ui-json-views"}}<span data-json-status></span><progress data-json-progress hidden></progress>
<div data-json-protected><div data-json-panel="original"></div>{{template "ui-json-transform"}}</div></section></main>
<script type="module" src="/exercise.js"></script></body></html>{{end}}`))
	exercise, err := os.ReadFile("testdata/json-reader-browser.js")
	if err != nil {
		t.Fatal(err)
	}
	var response atomic.Int32
	results := make(chan browserResult, 1)
	mux := http.NewServeMux()
	mux.Handle("GET /static/", Handler())
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		input := map[string]any{
			"Descriptor": map[string]any{"Name": strings.Repeat("sample", 28) + ".json", "SizeBytes": int64(len(source)), "JSON": nil},
			"JSON":       map[string]any{"Initial": string(initial), "Root": map[string]any{"Kind": "object", "Count": 2}, "Rows": []map[string]any{}, "Next": nil},
			"JSONView":   "tree", "Action": "/", "OriginalURL": "/original", "TreeURL": "/", "SourceURL": "/?json_view=original",
			"ReloadURL": "/", "LineField": "line", "OffsetField": "offset",
		}
		if err := set.ExecuteTemplate(w, "json-fixture", input); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("GET /original", func(w http.ResponseWriter, r *http.Request) {
		if code := response.Load(); code != 0 {
			w.WriteHeader(int(code))
			return
		}
		http.ServeContent(w, r, "sample.json", time.Time{}, strings.NewReader(source))
	})
	mux.HandleFunc("POST /failure/{code}", func(w http.ResponseWriter, r *http.Request) {
		code, _ := strconv.Atoi(r.PathValue("code"))
		response.Store(int32(code))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /exercise.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(exercise)
	})
	mux.HandleFunc("POST /result", func(w http.ResponseWriter, r *http.Request) {
		var result browserResult
		if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
			http.Error(w, "Invalid result", http.StatusBadRequest)
			return
		}
		results <- result
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	if result := runArtifactTLSBrowser(t, server, results, artifactBrowserOptions{touch: true}); !result.Passed {
		t.Fatal(result.Detail)
	}
}
