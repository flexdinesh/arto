package mcpserver_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/mcpserver"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

const artifactDocument = `<!doctype html>
<html lang="en" data-arto-kit="v1"><head><title>Estimate</title></head>
<body><main><h1>Estimate</h1><output id="result">1200</output></main>
<script>const sourceonlyquasar = 12;</script></body></html>`

func TestHTMLArtifactRoundTrip(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		p := ok[summary](t, f, "create_artifact", map[string]any{
			"persona": "ana", "title": "Savings estimate", "format": "html",
			"artifact_html": artifactDocument, "body_markdown": "Adjust monthly savings to estimate the yearly amount.",
		})
		if p.Format != "html" || p.Version != 1 || p.URL != baseURL+"/p/savings-estimate--"+p.ID {
			t.Fatalf("created = %+v", p)
		}
		res := f.call(t, "get_artifact", map[string]any{"id": p.ID})
		got := decode[fullPost](t, "get_artifact", res)
		if got.ArtifactHTML != artifactDocument || got.Format != "html" || !strings.Contains(got.BodyMarkdown, "yearly amount") {
			t.Errorf("get_artifact lost HTML source or explanation: %+v", got)
		}
		mustContain(t, text(res), "html (pass expected_version=1", "artifact_html:\n"+artifactDocument)

		replacement := strings.Replace(artifactDocument, "1200", "2400", 1)
		up := ok[summary](t, f, "update_artifact", map[string]any{
			"id": p.ID, "expected_version": 1, "artifact_html": replacement, "edit_note": "Double initial savings",
		})
		if up.Version != 2 {
			t.Fatalf("updated = %+v", up)
		}
		if next := ok[fullPost](t, f, "get_artifact", map[string]any{"id": p.ID}); next.ArtifactHTML != replacement || next.BodyMarkdown != got.BodyMarkdown {
			t.Error("source-only edit failed to preserve explanation")
		}
		mustContain(t, fails(t, f, "update_artifact", map[string]any{
			"id": p.ID, "expected_version": 1, "artifact_html": artifactDocument,
		}), "version conflict", "now at version 2")

		// Lists show the format but never source.
		l := ok[list](t, f, "list_artifacts", map[string]any{})
		if l.Total != 1 || len(l.Items) != 1 || l.Items[0].Format != "html" || l.Items[0].ArtifactHTML != nil {
			t.Errorf("artifact list = %+v", l)
		}

		// Converting cannot silently discard source, and old revisions retain it.
		mustContain(t, fails(t, f, "update_artifact", map[string]any{"id": p.ID, "format": "page"}), "artifact_html")
		page := ok[summary](t, f, "update_artifact", map[string]any{
			"id": p.ID, "expected_version": 2, "format": "page", "artifact_html": "", "edit_note": "Keep the explanation",
		})
		if page.Format != "page" || page.Version != 3 {
			t.Errorf("converted = %+v", page)
		}
		if current := ok[fullPost](t, f, "get_artifact", map[string]any{"id": p.ID}); current.ArtifactHTML != "" || current.BodyMarkdown != got.BodyMarkdown {
			t.Error("conversion did not clear source and preserve explanation")
		}
	})
}

func TestHTMLArtifactMaximumEscapedSourceOverHTTP(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{MaxImageBytes: 1024}, func(t *testing.T, kit *testkit.Env) {
		e := newEnv(t, kit, mcpserver.Options{})
		f := e.user(t, "ana", "ana")
		start, end := "<html><head></head><body><script>", "</script></body></html>"
		source := start + strings.Repeat("<", posts.MaxArtifactHTMLBytes-len(start)-len(end)) + end
		payload, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{
				"name": "create_artifact", "arguments": map[string]any{
					"persona": "ana", "title": "Dashboard", "format": "html", "artifact_html": source,
					"body_markdown": strings.Repeat("<", posts.MaxBodyRunes),
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(payload) < 6*posts.MaxArtifactHTMLBytes {
			t.Fatal("fixture did not exercise JSON escaping at the source limit")
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, e.srv.URL+"/mcp", strings.NewReader(string(payload)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
		req.Header.Set("Authorization", "Bearer "+f.secret)
		response, err := e.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("maximum escaped HTML rejected over HTTP: %d %s", response.StatusCode, body)
		}
		var result struct {
			Result struct {
				IsError           bool    `json:"isError"`
				StructuredContent summary `json:"structuredContent"`
			} `json:"result"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Error) != 0 || result.Result.IsError || result.Result.StructuredContent.Format != "html" {
			t.Fatalf("maximum escaped HTML call failed: %s", body)
		}
	})
}
