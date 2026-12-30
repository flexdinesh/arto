package main

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"text/template/parse"
	"time"

	"github.com/flexdinesh/arto/internal/markdown"
	"github.com/flexdinesh/arto/internal/ui"
)

//go:embed templates/*.html devui.css examples/*.json examples/*.html examples/*.md examples/image-stage.svg
var files embed.FS

// Section is one component on the catalog page; each example is a
// {{define "ex/<Section>/<Label>"}} in templates/components.html, rendered
// live and shown with its template source.
type Section struct {
	ID, Title string
	Examples  []Example
}

type Example struct {
	Template, Label, Source string
}

// page is the data every catalog page gets. Now and Never feed examples
// that need handler-shaped values (times).
type page struct {
	Title          string
	Nav            string
	Sections       []Section
	Tiers          []Tier
	Icons          []string
	Now            time.Time
	Never          time.Time // zero: a fact that renders "never"
	PostSections   template.HTML
	Markdown       template.HTML
	MarkdownSource []sourceLine
	Diagram        template.HTML
	ArtifactSource string
	TXT            map[string]any
	Log            map[string]any
	JSON           map[string]any
	CSV            map[string]any
	Image          map[string]any
}

const logSample = "2026-12-18T02:15:00Z [INFO] Backup started\n{\"severity\":\"warning\",\"message\":\"Retrying sample upload\"}\nERROR Example upload timed out\n\tat example.backup.Upload(backup.go:42)\n"

const txtSample = "Synthetic release handover\n\n\t<check> Verify the backup\n\t→ Restore to a rehearsal directory\n"

func sampleImage(size int) map[string]any {
	return map[string]any{"Image": map[string]any{
		"Descriptor": map[string]any{"Name": "sample-packet-route.svg", "Width": 960, "Height": 480, "SizeBytes": int64(size),
			"Image": map[string]any{"Animated": true}},
		"Alt":         "Three stages of a packet route. A blue packet moves from Capture through Relay to Archive.",
		"OriginalURL": "/examples/image-stage/original", "PreviewURL": "/examples/image-stage/preview",
		"DetailURL": "/examples/image-stage/detail", "AnimationURL": "/examples/image-stage/animation",
	}}
}

func sampleTXT() map[string]any {
	var rows []map[string]any
	offset := 0
	for line, text := range strings.Split(strings.TrimSuffix(txtSample, "\n"), "\n") {
		rows = append(rows, map[string]any{"Line": line + 1, "Offset": offset, "Text": text, "Continued": false})
		offset += len(text) + 1
	}
	return map[string]any{
		"LineField": "txt-example", "Rows": rows, "Action": "", "Message": "", "PageURL": "", "StartsInsideLine": false,
		"OriginalURL": "/examples/handover.txt",
		"Descriptor":  map[string]any{"Name": "release-handover.txt", "SizeBytes": int64(len(txtSample)), "Lines": len(rows)},
	}
}

func sampleLog() map[string]any {
	labels := []string{"INFO", "WARN", "ERROR", "Unknown"}
	levels := []int{3, 4, 5, 0}
	var rows []map[string]any
	offset := 0
	for line, text := range strings.Split(strings.TrimSuffix(logSample, "\n"), "\n") {
		rows = append(rows, map[string]any{
			"Line": line + 1, "Offset": offset, "Text": text, "Continued": false,
			"Level": levels[line], "LevelLabel": labels[line],
		})
		offset += len(text) + 1
	}
	return map[string]any{
		"LineField": "log-example", "Rows": rows, "StartsInsideLine": false,
		"OriginalURL": "/examples/snapshot.log",
		"Descriptor":  map[string]any{"Format": "log", "Name": "backup-snapshot.log", "SizeBytes": int64(len(logSample)), "Lines": len(rows)},
	}
}

const jsonSample = `{"run":9007199254740993,"flags":[false,null],"labels":{"a/b":"Example"}}`

func sampleJSON(original bool) map[string]any {
	view := "tree"
	if original {
		view = "original"
	}
	return map[string]any{
		"LineField": "json-example", "OriginalURL": "/examples/sample.json", "JSONView": view,
		"Action": "/", "OffsetField": "offset", "TreeURL": "/#file-json-example",
		"SourceURL": "/?json_source=1#file-json-example", "ReloadURL": "/#file-json-example",
		"Descriptor": map[string]any{"Name": "sample-results.json", "SizeBytes": int64(len(jsonSample)),
			"JSON": map[string]any{"Depth": 2, "Root": map[string]any{"Type": "object", "Count": 3, "Container": true}}},
		"Rows": []map[string]any{{"Line": 1, "Text": jsonSample}},
		"JSON": map[string]any{
			"Initial": `{"root":{"kind":"object","index":0,"start":0,"end":72,"entry":0,"count":3},"rows":[{"kind":"number","index":0,"start":7,"end":23,"entry":1,"keyStart":1,"keyEnd":6,"key":"\"run\"","preview":"9007199254740993"},{"kind":"array","index":1,"start":32,"end":44,"entry":24,"keyStart":24,"keyEnd":31,"key":"\"flags\"","count":2},{"kind":"object","index":2,"start":54,"end":71,"entry":45,"keyStart":45,"keyEnd":53,"key":"\"labels\"","count":1}]}`,
			"Root":    map[string]any{"Kind": "object", "Count": 3},
			"Rows": []map[string]any{
				{"Kind": "number", "Key": `"run"`, "Preview": "9007199254740993"},
				{"Kind": "array", "Key": `"flags"`, "Count": 2},
				{"Kind": "object", "Key": `"labels"`, "Count": 1},
			},
		},
	}
}

// libraryFormatFixture exercises a longer selection independently of the live format registry.
const csvSample = "Run,Region,Duration,Note\r\n0017,Melbourne,9.2,Ready\r\n0021,Sydney,12.5,Retry scheduled\r\n0025,Hobart,2.7,\r\n0026,Perth,3.1\r\n"

func sampleCSV(q url.Values) map[string]any {
	hasHeader := q.Get("csv_header") != "0"
	view := "sheet"
	if q.Get("csv_source") == "1" {
		view = "source"
	}
	link := func(query url.Values, anchor string, header bool) string {
		if !header {
			query.Set("csv_header", "0")
		}
		if len(query) == 0 {
			return "/#file-csv-example" + anchor
		}
		return "/?" + query.Encode() + "#file-csv-example" + anchor
	}
	cellURL := func(record, col int) string {
		return link(url.Values{"csv_record": {strconv.Itoa(record)}, "csv_field": {strconv.Itoa(col)}}, "-cell", hasHeader)
	}
	lines := strings.Split(strings.TrimSuffix(csvSample, "\r\n"), "\r\n")
	rows := make([]map[string]any, 0, len(lines))
	records := make([]map[string]any, 0, len(lines))
	columns := make([]map[string]any, 0, 4)
	headings := strings.Split(lines[0], ",")
	for i, heading := range headings {
		column := map[string]any{"Letter": string(rune('A' + i)), "Number": i + 1}
		if hasHeader {
			column["Label"], column["InspectURL"] = heading, cellURL(1, i+1)
		}
		columns = append(columns, column)
	}
	first := 0
	if hasHeader {
		first = 1
	}
	for i, line := range lines {
		rows = append(rows, map[string]any{"Line": i + 1, "Text": line})
		if i < first {
			continue
		}
		values := strings.Split(line, ",")
		cells := make([]map[string]any, 0, len(columns))
		for j := range columns {
			cell := map[string]any{"Column": j + 1, "Missing": j >= len(values), "InspectURL": cellURL(i+1, j+1)}
			if j < len(values) {
				cell["Text"] = values[j]
			}
			cells = append(cells, cell)
		}
		records = append(records, map[string]any{"Number": i + 1, "Position": i - first, "Cells": cells})
	}
	var inspect map[string]any
	record, _ := strconv.Atoi(q.Get("csv_record"))
	column, _ := strconv.Atoi(q.Get("csv_field"))
	if record >= 1 && record <= len(lines) && column >= 1 && column <= len(columns) {
		values := strings.Split(lines[record-1], ",")
		inspect = map[string]any{"Heading": fmt.Sprintf("Record %d · %c", record, 'A'+column-1), "Missing": column > len(values)}
		if column <= len(values) {
			inspect["Text"] = values[column-1]
		}
	}
	base := link(url.Values{}, "", hasHeader)
	return map[string]any{
		"LineField": "csv-example", "OriginalURL": "/examples/sample.csv", "ReloadURL": base, "Rows": rows,
		"Descriptor": map[string]any{"Name": "sample-deployments.csv", "SizeBytes": int64(len(csvSample)),
			"CSV": map[string]any{"Records": len(lines), "MaxColumns": len(columns), "RaggedRecords": 1}},
		"CSV": map[string]any{"Mode": view, "HasHeader": hasHeader, "Total": len(records), "RowStart": 0, "ColumnStart": 0,
			"FirstColumn": "A", "LastColumn": "D", "Columns": columns, "Records": records, "SheetURL": base, "Inspector": inspect,
			"SourceURL": link(url.Values{"csv_source": {"1"}}, "", hasHeader), "ToggleHeaderURL": link(url.Values{}, "", !hasHeader)},
	}
}

// sourceLine is a row of ui-source.
type sourceLine struct {
	Number int
	HTML   template.HTML
}

var exampleDefine = regexp.MustCompile(`\{\{-?\s*define "(ex/([^/"]+)/([^"]+))"`)

// examples lists the example templates in source order, grouped by section.
func examples(src string) ([]Section, error) {
	trees := map[string]*parse.Tree{}
	t := parse.New("components")
	t.Mode = parse.SkipFuncCheck
	if _, err := t.Parse(src, "", "", trees); err != nil {
		return nil, err
	}
	var out []Section
	for _, m := range exampleDefine.FindAllStringSubmatch(src, -1) {
		name, section, label := m[1], m[2], m[3]
		tree := trees[name]
		if tree == nil {
			return nil, fmt.Errorf("example %q did not parse", name)
		}
		if len(out) == 0 || out[len(out)-1].Title != section {
			out = append(out, Section{ID: slug(section), Title: section})
		}
		s := &out[len(out)-1]
		s.Examples = append(s.Examples, Example{Template: name, Label: label, Source: strings.TrimSpace(tree.Root.String())})
	}
	return out, nil
}

func slug(s string) string {
	return strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(s), "-"), "-")
}

func newHandler(tokensPath string, log *slog.Logger) http.Handler {
	src, err := fs.ReadFile(files, "templates/components.html")
	if err != nil {
		panic(err)
	}
	sections, err := examples(string(src))
	if err != nil {
		panic(fmt.Sprintf("devui: examples: %v", err))
	}
	pages := ui.MustParsePages(files, "templates", nil, "templates/layout.html")
	var sectionsHTML strings.Builder
	for _, sample := range []struct{ file, kind string }{{"indexing", "arto-interactive"}, {"loop", "arto-svg"}, {"chart", "arto-chart"}} {
		data, err := files.ReadFile("examples/" + sample.file + ".json")
		if err != nil {
			panic(err)
		}
		source := "```" + sample.kind + "\n" + string(data) + "\n```\n"
		if err := markdown.ValidateComponents(source); err != nil {
			panic(err)
		}
		rendered, err := markdown.Render(source)
		if err != nil {
			panic(err)
		}
		sectionsHTML.WriteString(rendered.HTML)
	}
	mdSource, err := files.ReadFile("examples/runbook.md")
	if err != nil {
		panic(err)
	}
	doc, err := markdown.RenderMarkdown(string(mdSource), false)
	if err != nil {
		panic(err)
	}
	var source []sourceLine
	for i, line := range markdown.SourceLines("markdown", string(mdSource)) {
		source = append(source, sourceLine{i + 1, template.HTML(line)}) // Escaped by the production highlighter.
	}
	diagram, err := markdown.Render("```mermaid\nflowchart LR\n  Client --> Gateway --> Arto\n```\n")
	if err != nil {
		panic(err)
	}
	css, err := fs.ReadFile(files, "devui.css")
	if err != nil {
		panic(err)
	}
	artifact, err := files.ReadFile("examples/artifact-kit-v1.html")
	if err != nil {
		panic(err)
	}

	render := func(w http.ResponseWriter, r *http.Request, name string, p page) {
		if err := pages.Render(w, r, http.StatusOK, name, p); err != nil {
			if ui.ClientGone(r, err) {
				return
			}
			log.Error("render", "page", name, "err", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}
	mux := http.NewServeMux()
	ui.Register(mux)
	image, err := fs.ReadFile(files, "examples/image-stage.svg")
	if err != nil {
		panic(err)
	}
	animation := strings.Replace(string(image), `fill="#2279c9"/>`, `fill="#2279c9"><animate attributeName="cx" values="192;480;768" dur="4s" repeatCount="indefinite"/></circle>`, 1)
	mux.HandleFunc("GET /examples/image-stage/{variant}", func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", "no-store")
		hd.Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Content-Type", "image/svg+xml")
		source := string(image)
		switch r.PathValue("variant") {
		case "preview", "detail":
		case "animation":
			source = animation
		case "original":
			source = animation
			hd.Set("Content-Type", "application/octet-stream")
			hd.Set("Content-Disposition", `attachment; filename="sample-packet-route.svg"`)
		default:
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "sample-packet-route.svg", time.Time{}, strings.NewReader(source))
	})
	mux.HandleFunc("GET /artifacts/kit-v1", func(w http.ResponseWriter, r *http.Request) {
		if err := ui.RenderArtifact(w, r, string(artifact)); err != nil && !ui.ClientGone(r, err) {
			log.Error("render artifact example", "err", err)
			http.Error(w, "Example unavailable", http.StatusInternalServerError)
		}
	})
	mux.HandleFunc("GET /devui.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(css)
	})
	mux.HandleFunc("GET /examples/handover.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="release-handover.txt"`)
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "release-handover.txt", time.Time{}, strings.NewReader(txtSample))
	})
	mux.HandleFunc("GET /examples/sample.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="sample-results.json"`)
		http.ServeContent(w, r, "sample-results.json", time.Time{}, strings.NewReader(jsonSample))
	})
	mux.HandleFunc("GET /examples/sample.csv", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="sample-deployments.csv"`)
		http.ServeContent(w, r, "sample-deployments.csv", time.Time{}, strings.NewReader(csvSample))
	})
	mux.HandleFunc("GET /examples/snapshot.log", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="backup-snapshot.log"`)
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, "backup-snapshot.log", time.Time{}, strings.NewReader(logSample))
	})
	mux.HandleFunc("GET /examples/auth-shell", func(w http.ResponseWriter, r *http.Request) {
		render(w, r, "auth-shell", page{Title: "Sign-in shell", Nav: "auth-shell"})
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		render(w, r, "components", page{
			Title:          "Components",
			Nav:            "components",
			Sections:       sections,
			Icons:          ui.IconNames(),
			Now:            time.Now(),
			PostSections:   template.HTML(sectionsHTML.String()), // Rendered through the production sanitizer and component validator.
			Markdown:       template.HTML(doc.HTML),              // Rendered through the production sanitizer.
			MarkdownSource: source,
			Diagram:        template.HTML(diagram.HTML), // Rendered through the production sanitizer.
			ArtifactSource: string(artifact),
			TXT:            sampleTXT(),
			Log:            sampleLog(),
			JSON:           sampleJSON(r.URL.Query().Get("json_source") == "1"),
			CSV:            sampleCSV(r.URL.Query()),
			Image:          sampleImage(len(animation)),
		})
	})
	// Destructive examples post here; nothing happens.
	mux.HandleFunc("GET /tokens", func(w http.ResponseWriter, r *http.Request) {
		// Re-read on every request so token edits show on reload.
		data, err := os.ReadFile(tokensPath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		tiers, err := parseTokens(string(data))
		if err != nil {
			http.Error(w, fmt.Sprintf("%s: %v", tokensPath, err), http.StatusInternalServerError)
			return
		}
		render(w, r, "tokens", page{Title: "Tokens", Nav: "tokens", Tiers: tiers})
	})
	return mux
}
