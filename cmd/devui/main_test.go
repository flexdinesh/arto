package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

const tokensSource = "../../internal/ui/css/tokens.css"

func TestCatalogPagesRender(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(newHandler(tokensSource, slog.New(slog.DiscardHandler)))
	t.Cleanup(srv.Close)
	for _, path := range []string{"/", "/tokens", "/examples/auth-shell", "/devui.css", "/static/css/app.css", "/artifacts/kit-v1"} {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d\n%s", path, res.StatusCode, body)
		}
		// html/template's marker for a value it refused to emit.
		if strings.Contains(string(body), "ZgotmplZ") {
			t.Errorf("GET %s: a template value was filtered (ZgotmplZ)", path)
		}
	}
}

// Every component partial has at least one example (or, for the page-level
// confirm dialog, sits in the catalog layout), so a new partial shows up in
// the catalog.
func TestEveryComponentHasAnExample(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("../../internal/ui/templates/components.html")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := os.ReadFile("templates/components.html")
	if err != nil {
		t.Fatal(err)
	}
	sections, err := examples(string(catalog))
	if err != nil {
		t.Fatal(err)
	}
	layout, err := os.ReadFile("templates/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	var shown strings.Builder
	shown.Write(layout)
	for _, s := range sections {
		for _, e := range s.Examples {
			shown.WriteString(e.Source)
		}
	}
	for _, m := range regexp.MustCompile(`\{\{define "(ui-[a-z-]+)"`).FindAllStringSubmatch(string(src), -1) {
		name := m[1]
		// Internal pieces of other partials.
		if strings.HasSuffix(name, "-body") || strings.HasSuffix(name, "-aria") {
			continue
		}
		if !strings.Contains(shown.String(), `template "`+name+`"`) {
			t.Errorf("component %s has no example in cmd/devui/templates/components.html", name)
		}
	}
}

// The real file parses and every token declared in it is shown.
func TestParseTokensSource(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(tokensSource)
	if err != nil {
		t.Fatal(err)
	}
	tiers, err := parseTokens(string(data))
	if err != nil {
		t.Fatal(err)
	}
	shown := map[string]bool{}
	for _, tier := range tiers {
		for _, g := range tier.Groups {
			for _, tok := range g.Tokens {
				shown[tok.Name] = true
				for _, sub := range []string{tok.LineHeight, tok.Tracking} {
					if sub != "" {
						shown[sub] = true
					}
				}
			}
		}
	}
	src := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(data), "")
	// Declarations outside nested rules: the top-level :root and @theme blocks.
	for _, m := range regexp.MustCompile(`(?m)^  (--[a-z0-9-]+):`).FindAllStringSubmatch(src, -1) {
		if !shown[m[1]] {
			t.Errorf("%s is declared in tokens.css but missing from the catalog", m[1])
		}
	}
	if len(shown) < 100 {
		t.Errorf("only %d tokens parsed", len(shown))
	}
}
