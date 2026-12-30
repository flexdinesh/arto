package ui

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// The combobox replaces the native select, so a form must still submit what
// the keyboard or pointer chose.
func TestComboboxBrowser(t *testing.T) {
	t.Parallel()
	set := template.Must(template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html"))
	template.Must(set.Parse(`{{define "fixture"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><link rel="stylesheet" href="{{asset "css/app.css"}}"><title>Combobox fixture</title></head>
<body><main><form>{{template "ui-field" (props "id" "team" "label" "Team" "control" "select" "name" "team" "selected" "b" "options" .)}}</form></main>
<script type="module" src="{{asset "js/menu.js"}}"></script><script type="module" src="{{asset "js/combobox.js"}}"></script>
<script type="module" src="/exercise.js"></script></body></html>{{end}}`))
	exercise, err := os.ReadFile("testdata/combobox-browser.js")
	if err != nil {
		t.Fatal(err)
	}
	var options []Option
	for _, v := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		options = append(options, Option{Value: v, Label: "Team " + v, Hint: "Hint " + v})
	}
	results := make(chan browserResult, 1)
	mux := http.NewServeMux()
	mux.Handle("GET /static/", Handler())
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		if err := set.ExecuteTemplate(w, "fixture", options); err != nil {
			t.Error(err)
		}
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
	if got := runArtifactTLSBrowser(t, server, results); !got.Passed {
		t.Fatal(got.Detail)
	}
}
