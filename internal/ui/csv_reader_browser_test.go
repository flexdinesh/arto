package ui

import (
	"encoding/csv"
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

func TestCSVReaderBrowser(t *testing.T) {
	t.Parallel()
	var source strings.Builder
	writer := csv.NewWriter(&source)
	writer.UseCRLF = true
	headings := []string{"Run", "Region", "Note", "State", "E", "F", "G", "H", "I", "J", "K", "L", "M", "Tail"}
	if err := writer.Write(headings); err != nil {
		t.Fatal(err)
	}
	const dataRows = 49
	for i := range dataRows {
		cells := make([]string, len(headings))
		cells[0], cells[1], cells[2], cells[3] = strconv.Itoa(50+i), "west", "sample", "ready"
		for j := 4; j < len(cells); j++ {
			cells[j] = headings[j] + strconv.Itoa(i)
		}
		switch i {
		case 0:
			cells[0], cells[2] = "0010", "=123\tquoted\nline"
		case 1:
			cells[0] = "0002"
		case 2:
			cells[0] = "2.0"
		case 45:
			cells[0] = "invalid"
		case 46:
			cells[0] = ""
		case 47:
			cells[1], cells[3] = "east", "late-only"
		case 48:
			cells[1], cells[2], cells[12] = "east", strings.Repeat("雪", 360_000)+"end-of-cell", "late-finder"
		}
		if err := writer.Write(cells); err != nil {
			t.Fatal(err)
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		t.Fatal(err)
	}
	original := source.String()
	set := template.Must(template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html"))
	template.Must(set.Parse(`{{define "csv-fixture"}}<!doctype html>
<html lang="en" data-theme="light"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="{{asset "css/app.css"}}"><title>CSV synthetic fixture</title></head>
<body><main style="width: min(100%, 320px)">{{range .}}{{template "ui-csv-file" .}}{{end}}</main>
<script type="module" src="/exercise.js"></script></body></html>{{end}}`))
	exercise, err := os.ReadFile("testdata/csv-reader-browser.js")
	if err != nil {
		t.Fatal(err)
	}
	var response atomic.Int32
	results := make(chan browserResult, 1)
	mux := http.NewServeMux()
	document, data := new(readerBrowserTraffic), new(readerBrowserTraffic)
	serveReaderBudget(mux, map[string]*readerBrowserTraffic{"document": document, "original": data})
	mux.Handle("GET /static/", Handler())
	mux.HandleFunc("GET /{$}", document.measure(func(w http.ResponseWriter, _ *http.Request) {
		input := make([]map[string]any, 0, 2)
		for _, id := range []string{"sheet", "unavailable"} {
			head := make([]map[string]any, 0, 12)
			cells := make([]map[string]any, 0, 12)
			for i, label := range headings[:12] {
				head = append(head, map[string]any{"Letter": string(rune('A' + i)), "Label": label, "Number": i + 1, "InspectURL": "/?inspect=1"})
				cells = append(cells, map[string]any{"Text": "preview", "Column": i + 1, "InspectURL": "/?inspect=2"})
			}
			input = append(input, map[string]any{
				"LineField": id, "OriginalURL": "/original", "ReloadURL": "/", "CSV": map[string]any{
					"Mode": "sheet", "HasHeader": true, "Total": dataRows, "RowStart": 0, "ColumnStart": 0,
					"Columns": head, "FirstColumn": "A", "LastColumn": "L", "SheetURL": "/", "SourceURL": "/?csv_view=source",
					"ToggleHeaderURL": "/?csv_header=0", "NextRows": "/?csv_row=32", "NextColumns": "/?csv_column=12",
					"ContinueURL": "/?csv_continue=1",
					"Records":     []map[string]any{{"Number": 2, "Position": 0, "Cells": cells}},
				},
				"Descriptor": map[string]any{"Name": strings.Repeat("sample", 28) + ".csv", "SizeBytes": int64(len(original)),
					"CSV": map[string]any{"Records": dataRows + 1, "MaxColumns": len(headings), "FormulaCells": 1}},
			})
		}
		if err := set.ExecuteTemplate(w, "csv-fixture", input); err != nil {
			t.Error(err)
		}
	}))
	mux.HandleFunc("GET /original", data.measure(func(w http.ResponseWriter, r *http.Request) {
		if code := response.Load(); code != 0 {
			w.WriteHeader(int(code))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "sample.csv", time.Time{}, strings.NewReader(original))
	}))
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
	if result := runArtifactTLSBrowser(t, server, results, artifactBrowserOptions{touch: true, clipboard: true}); !result.Passed {
		t.Fatal(result.Detail)
	} else {
		t.Log(result.Detail)
	}
}
