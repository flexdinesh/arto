package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exercise the composition boundary: browser login/consent must produce a
// credential usable by the actual MCP transport, with owner isolation and
// provenance, and revocation through settings must stop an existing session.
func TestOAuthMCPAndSettingsEndToEnd(t *testing.T) {
	t.Parallel()
	testOAuthMCPAndSettingsEndToEnd(t, sqliteData(t))
}

func testOAuthMCPAndSettingsEndToEnd(t *testing.T, data config.Data) {
	ctx := context.Background()
	srv := httptest.NewUnstartedServer(nil)
	base := "http://" + srv.Listener.Addr().String()
	a, err := New(ctx, deployedConfigOn(t, "127.0.0.1:0", data, base, "OAuth test"), "test", slog.New(slog.DiscardHandler))
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	srv.Config.Handler = a.Handler()
	srv.Start()
	t.Cleanup(srv.Close)
	kit := deployedKit(t, data, a.backends, testkit.Options{Start: time.Now()})
	owner := kit.Admin(t, "owner@example.com", "Owner")
	other := kit.Member(t, owner, "other@example.com", "Other")
	kit.Persona(t, owner.ID, "owner", "Owner")
	kit.Persona(t, other.ID, "other", "Other")
	private := kit.Post(t, posts.CreateInput{Actor: kit.Actor(other.ID), Persona: "other", Title: "Other private", Status: posts.StatusDraft, Visibility: posts.VisibilityPrivate})
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	post := func(path string, form url.Values, want int) []byte {
		t.Helper()
		res, err := browser.PostForm(base+path, form)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("POST %s: %d %s", path, res.StatusCode, body)
		}
		return body
	}
	post("/login", url.Values{"email": {owner.Email}, "password": {testkit.Password}}, http.StatusSeeOther)
	access := testkit.OAuthAccess(t, base, browser)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "OAuth test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", MaxRetries: -1, HTTPClient: &http.Client{Transport: bearer{token: access, next: http.DefaultTransport}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	created, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "create_artifact", Arguments: map[string]any{"persona": "owner", "title": "OAuth post", "body_markdown": "Created through OAuth", "status": "draft"}})
	if err != nil || created.IsError {
		t.Fatalf("create: %v %+v", err, created)
	}
	encoded, err := json.Marshal(created.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var made struct{ ID string }
	if err := json.Unmarshal(encoded, &made); err != nil || made.ID == "" {
		t.Fatalf("created ID: %v", err)
	}
	connections, err := kit.Identity.OAuthConnections(ctx, owner.ID)
	if err != nil || len(connections) != 1 {
		t.Fatalf("connections: %v %v", connections, err)
	}
	revisions, err := kit.Posts.Revisions(ctx, kit.Actor(owner.ID), made.ID)
	if err != nil || len(revisions) != 1 || revisions[0].Via != "oauth:"+connections[0].ID {
		t.Fatalf("provenance: %+v %v", revisions, err)
	}
	read, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_artifact", Arguments: map[string]any{"id": private.ID}})
	if err != nil || !read.IsError {
		t.Fatalf("other user's draft visible: %+v %v", read, err)
	}
	post("/settings/connections/"+connections[0].ID+"/revoke", nil, http.StatusSeeOther)
	if result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_personas", Arguments: map[string]any{}}); err == nil && !result.IsError {
		t.Fatal("existing MCP client retained revoked OAuth access")
	}
}
