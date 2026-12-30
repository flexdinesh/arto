package ui

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLogReaderBrowser(t *testing.T) {
	t.Parallel()
	type logRow struct {
		Line       int    `json:"line"`
		Offset     int    `json:"offset"`
		Level      int    `json:"level"`
		LevelLabel string `json:"-"`
		Text       string `json:"text"`
		Continued  bool   `json:"continued"`
	}
	const first, last = "ERROR <img src=bad> Needle", "ERROR NEEDLE at EOF\u202E"
	var source strings.Builder
	var rows []logRow
	var index [8192]byte
	for i := 1; i <= 19; i++ {
		row := logRow{Line: i, Offset: source.Len(), LevelLabel: "Unknown", Text: "\tat sample.frame()"}
		switch i {
		case 1:
			row.Level, row.LevelLabel, row.Text = 5, "ERROR", first
		case 2:
			row.Level, row.LevelLabel, row.Text = 3, "INFO", "INFO needle"
		case 19:
			row.Level, row.LevelLabel, row.Text = 5, "ERROR", last
		}
		index[(i-1)/2] |= byte(row.Level) << (4 * ((i - 1) % 2))
		source.WriteString(row.Text + "\r\n")
		rows = append(rows, row)
	}
	data := source.String()
	set := template.Must(template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html"))
	template.Must(set.Parse(`{{define "log-fixture"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="{{asset "css/app.css"}}"><title>Log snapshot fixture</title></head>
<body><main style="width: min(100%, 320px)">{{template "ui-txt-file" .}}</main>
<script type="module" src="/exercise.js"></script></body></html>{{end}}`))
	exercise, err := os.ReadFile("testdata/log-reader-browser.js")
	if err != nil {
		t.Fatal(err)
	}
	var status atomic.Int32
	results := make(chan browserResult, 1)
	mux := http.NewServeMux()
	mux.Handle("GET /static/", Handler())
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		input := map[string]any{
			"Descriptor": map[string]any{
				"Format": "log", "Name": strings.Repeat("backup", 24) + ".log", "SizeBytes": int64(len(data)), "Lines": len(rows),
				"LogCounts": map[string]any{"Entries": []map[string]any{
					{"ID": 0, "Label": "Unknown", "Count": 16}, {"ID": 3, "Label": "INFO", "Count": 1}, {"ID": 5, "Label": "ERROR", "Count": 2},
				}},
			},
			"Rows": rows[:3], "OriginalURL": "/original", "PageURL": "/page", "LevelsURL": "/levels", "ReloadURL": "/",
			"Action": "/", "LineField": "line", "Params": url.Values{"file_version": {"1"}}, "NextURL": "/?line=4",
			"StartURL": "/?line=1", "EndURL": "/?tail=1",
		}
		if err := set.ExecuteTemplate(w, "log-fixture", input); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("GET /original", func(w http.ResponseWriter, r *http.Request) {
		if code := status.Load(); code != 0 {
			w.WriteHeader(int(code))
			return
		}
		http.ServeContent(w, r, "sample.log", time.Time{}, strings.NewReader(data))
	})
	mux.HandleFunc("GET /levels", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(index[:])
	})
	mux.HandleFunc("GET /page", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		out := map[string]any{}
		var selected []logRow
		if bounds := q.Get("bounds"); bounds == "1,2" {
			_ = json.NewEncoder(w).Encode(map[string]int{"start": 0, "end": rows[2].Offset})
			return
		}
		if raw := q.Get("select"); raw != "" {
			for _, s := range strings.Split(raw, ",") {
				i, _ := strconv.Atoi(s)
				if i >= 1 && i <= len(rows) {
					selected = append(selected, rows[i-1])
				}
			}
		} else {
			line, _ := strconv.Atoi(q.Get("line"))
			through, _ := strconv.Atoi(q.Get("through"))
			first, end := max(1, line), len(rows)
			if through > 0 {
				end = min(through, end)
			}
			if q.Get("tail") == "1" {
				first = len(rows)
			}
			if raw := q.Get("offset"); raw != "" {
				offset, _ := strconv.Atoi(raw)
				for _, row := range rows {
					if row.Offset == offset {
						first = row.Line
						break
					}
				}
			}
			selected = rows[first-1 : end]
		}
		out["rows"] = selected
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("POST /failure/{code}", func(w http.ResponseWriter, r *http.Request) {
		code, _ := strconv.Atoi(r.PathValue("code"))
		status.Store(int32(code))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /exercise.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(exercise)
	})
	mux.HandleFunc("POST /result", func(w http.ResponseWriter, r *http.Request) {
		var result browserResult
		if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
			http.Error(w, fmt.Sprint(err), http.StatusBadRequest)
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
