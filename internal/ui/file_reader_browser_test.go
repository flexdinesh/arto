package ui

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTXTReaderBrowser(t *testing.T) {
	t.Parallel()
	const first = "<sample> needle"
	const second = "  tabs\tand spaces"
	const last = "NEEDLE <img src=never>"
	start := first + "\r\n" + second + "\r"
	prefix := start + strings.Repeat("w", 1024*1024+8) + "\n"
	source := prefix + last
	type row struct {
		Line      int    `json:"line"`
		Offset    int    `json:"offset"`
		Text      string `json:"text"`
		Continued bool   `json:"continued"`
	}
	initial := []row{{1, 0, first, false}, {2, len(first) + 2, second, false}, {3, len(start), strings.Repeat("w", 2048), false}}
	final := []row{{4, len(prefix), last, false}}
	set := template.Must(template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html"))
	template.Must(set.Parse(`{{define "fixture"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="{{asset "css/app.css"}}"><title>TXT reader fixture</title></head>
<body><main style="width: min(100%, 320px)">{{template "ui-txt-file" .}}</main>
<script type="module" src="/exercise.js"></script></body></html>{{end}}`))
	exercise, err := os.ReadFile("testdata/file-reader-browser.js")
	if err != nil {
		t.Fatal(err)
	}

	var state atomic.Int32
	var startedOnce, stoppedOnce sync.Once
	started, stopped := make(chan struct{}), make(chan struct{})
	results := make(chan browserResult, 1)
	mux := http.NewServeMux()
	document, page, original := new(readerBrowserTraffic), new(readerBrowserTraffic), new(readerBrowserTraffic)
	serveReaderBudget(mux, map[string]*readerBrowserTraffic{"document": document, "page": page, "original": original})
	mux.Handle("GET /static/", Handler())
	mux.HandleFunc("GET /{$}", document.measure(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'")
		data := map[string]any{
			"Descriptor": map[string]any{
				"Name": strings.Repeat("a", 140) + ".txt", "SizeBytes": int64(len(source)), "Lines": 4,
			},
			"Rows": initial, "OriginalURL": "/original/2", "PageURL": "/page/2", "ReloadURL": "/",
			"Action": "/", "LineField": "line", "Params": url.Values{"file_version": {"2"}},
			"NextURL": "/?file_version=2&offset=" + strconv.Itoa(len(prefix)), "Continues": true,
		}
		if r.URL.Query().Get("line") == "4" || r.URL.Query().Get("offset") == strconv.Itoa(len(prefix)) {
			data["Rows"], data["PreviousURL"], data["NextURL"], data["Continues"] = final, "/?file_version=2&offset=0", "", false
		}
		if err := set.ExecuteTemplate(w, "fixture", data); err != nil {
			t.Error(err)
		}
	}))
	mux.HandleFunc("GET /exercise.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(exercise)
	})
	mux.HandleFunc("GET /original/2", original.measure(func(w http.ResponseWriter, r *http.Request) {
		switch state.Load() {
		case 1:
			startedOnce.Do(func() { close(started) })
			<-r.Context().Done()
			stoppedOnce.Do(func() { close(stopped) })
		case 2:
			http.NotFound(w, r)
		default:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Content-Disposition", "attachment; filename=fixture.txt")
			w.Header().Set("Cache-Control", "private, no-store")
			http.ServeContent(w, r, "fixture.txt", time.Time{}, strings.NewReader(source))
		}
	}))
	mux.HandleFunc("GET /page/2", page.measure(func(w http.ResponseWriter, r *http.Request) {
		if state.Load() == 2 {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		rows := initial
		out := map[string]any{"continues": true, "next": map[string]int{"line": 4, "offset": len(prefix)}}
		switch {
		case q.Get("line") == "4" || q.Get("offset") == strconv.Itoa(len(prefix)):
			rows = final
			out = map[string]any{"previous": map[string]int{"line": 1, "offset": 0}}
		case q.Get("offset") == strconv.Itoa(strings.Index(first, "needle")):
			offset := strings.Index(first, "needle")
			rows = []row{{1, offset, first[offset:], true}}
		}
		out["rows"] = rows
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}))
	mux.HandleFunc("POST /hold", func(w http.ResponseWriter, _ *http.Request) {
		state.Store(1)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /revoke", func(w http.ResponseWriter, _ *http.Request) {
		state.Store(2)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /retry", func(w http.ResponseWriter, _ *http.Request) {
		state.Store(0)
		w.WriteHeader(http.StatusNoContent)
	})
	for path, signal := range map[string]<-chan struct{}{"GET /started": started, "GET /stopped": stopped} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-signal:
				w.WriteHeader(http.StatusNoContent)
			case <-r.Context().Done():
			}
		})
	}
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
	if result := runArtifactTLSBrowser(t, server, results, artifactBrowserOptions{touch: true}); !result.Passed {
		t.Fatal(result.Detail)
	} else {
		t.Log(result.Detail)
	}
}
