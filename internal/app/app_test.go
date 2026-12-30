package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/testkit"
)

// TestEndToEnd composes the real application, publishes a post through MCP
// over HTTP and reads it back through the public site, search, feed and admin.
func TestEndToEnd(t *testing.T) {
	testEndToEnd(t, sqliteData(t))
}

func testEndToEnd(t *testing.T, data config.Data) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + ln.Addr().String()
	cfg := deployedConfigOn(t, ln.Addr().String(), data, base, "arto-test")
	cfg.LogLevel = "error"
	var logs lockedBuffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))

	ctx, cancel := context.WithCancel(context.Background())
	a, err := New(ctx, cfg, "test", logger)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	// With no account yet, the log carries the one-time setup URL.
	setupURL := loggedSetupURL(t, logs.String())
	if !strings.HasPrefix(setupURL, base+"/setup?token=") {
		t.Fatalf("setup url = %q, want %s/setup?token=…", setupURL, base)
	}
	done := make(chan error, 1)
	go func() { done <- a.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not shut down")
		}
	})

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	get := func(path string, wantStatus int) string {
		t.Helper()
		resp, err := client.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != wantStatus {
			t.Fatalf("GET %s = %d, want %d", path, resp.StatusCode, wantStatus)
		}
		return string(body)
	}

	get("/healthz", http.StatusOK)
	get("/readyz", http.StatusOK)

	// Signed out, Admin sends you to log in; setup without its token and a
	// bad set-password link find nothing.
	for _, path := range []string{"/admin", "/admin/users", "/admin/no-such-page", "/does-not-exist"} {
		if body := get(path, http.StatusOK); !strings.Contains(body, `<h1 class="auth__title">Log in</h1>`) ||
			!strings.Contains(body, `action="/login"`) {
			t.Errorf("anonymous %s does not land on the login page", path)
		}
	}
	get("/setup", http.StatusNotFound)
	get("/setup?token=wrong", http.StatusNotFound)
	get("/set-password?token=x", http.StatusGone)

	// The logged URL opens setup, which makes the first admin, signs them in
	// and lands on Admin.
	if body := get(strings.TrimPrefix(setupURL, base), http.StatusOK); !strings.Contains(body, "Set up arto-test") {
		t.Error("setup page missing its heading")
	}
	token := strings.TrimPrefix(setupURL, base+"/setup?token=")
	resp, err := client.PostForm(base+"/setup", url.Values{
		"token": {token}, "email": {"admin@example.com"}, "display_name": {"Admin"}, "password": {"correct horse battery"},
		"team_name": {"Acme"},
	})
	if err != nil {
		t.Fatalf("POST /setup: %v", err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/admin" || !strings.Contains(string(page), `id="root"`) {
		t.Fatalf("setup landed on %s with %d", resp.Request.URL.Path, resp.StatusCode)
	}
	get(strings.TrimPrefix(setupURL, base), http.StatusNotFound) // used up
	kit := deployedKit(t, data, a.backends, testkit.Options{Start: time.Now()})

	// Without a token /mcp refuses the connection.
	if _, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "v0"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", MaxRetries: -1}, nil); err == nil {
		t.Fatal("mcp connect without a token succeeded")
	}

	// Approving access lets an MCP client post as the admin.
	oauthBrowser := &http.Client{
		Jar: client.Jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	access := testkit.OAuthAccess(t, base, oauthBrowser)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "v0"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint:   base + "/mcp",
			MaxRetries: -1,
			HTTPClient: &http.Client{Transport: bearer{token: access, next: http.DefaultTransport}},
		}, nil)
	if err != nil {
		t.Fatalf("mcp connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	personas, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_personas", Arguments: map[string]any{}})
	if err != nil || personas.IsError {
		t.Fatalf("list_personas: %v %+v", err, personas)
	}
	if raw, _ := json.Marshal(personas.StructuredContent); !strings.Contains(string(raw), `"handle":"admin"`) {
		t.Errorf("default persona missing from %s", raw)
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "create_artifact", Arguments: map[string]any{
		"persona":       "admin",
		"title":         "Zebrafish allocators",
		"summary":       "An end-to-end post.",
		"visibility":    "link",
		"body_markdown": "## Setup\n\nRun `go test`.\n\n```go\nfmt.Println(\"hi\")\n```\n",
	}})
	if err != nil || res.IsError {
		t.Fatalf("create_artifact: %v %+v", err, res)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var created struct{ ID, URL string }
	if err := json.Unmarshal(raw, &created); err != nil || created.ID == "" {
		t.Fatalf("decode create result %s: %v", raw, err)
	}
	if created.URL != base+"/p/zebrafish-allocators--"+created.ID {
		t.Errorf("url = %q", created.URL)
	}

	if body := get("/_/api/v1/library", http.StatusOK); !strings.Contains(body, "Zebrafish allocators") {
		t.Error("feed does not show the new post")
	}
	get(strings.TrimPrefix(created.URL, base), http.StatusOK)
	if body := get("/_/api/v1/artifacts/"+created.ID, http.StatusOK); !strings.Contains(body, `class=\"chroma\"`) {
		t.Errorf("post lacks highlighted code: %s", body)
	} else if !strings.Contains(body, "Written by Admin’s agent using ") {
		t.Error("post lacks the byline")
	}
	if body := get("/_/api/v1/library?q=zebrafish", http.StatusOK); !strings.Contains(body, "Zebrafish allocators") {
		t.Error("search does not find the post")
	}
	get("/tags/go", http.StatusNotFound)
	// Owners filter by persona in the library; there are no profiles (ADR 0026).
	get("/personas/admin", http.StatusNotFound)
	get("/u/admin", http.StatusNotFound)
	get("/feed.xml", http.StatusNotFound)
	if body := get("/_/source/"+created.ID, http.StatusOK); !strings.Contains(body, "## Setup") {
		t.Error("admin artifact page lacks markdown source")
	}
	// An image uploaded over MCP is served to its owner's session.
	up, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "upload_image", Arguments: map[string]any{
		"data_base64": base64.StdEncoding.EncodeToString(testkit.PNG(t, 3, 2)), "alt": "Three dots",
	}})
	if err != nil || up.IsError {
		t.Fatalf("upload_image: %v %+v", err, up)
	}
	raw, err = json.Marshal(up.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var uploaded struct{ Path string }
	if err := json.Unmarshal(raw, &uploaded); err != nil || !strings.HasPrefix(uploaded.Path, "/media/") {
		t.Fatalf("decode upload result %s: %v", raw, err)
	}
	get(uploaded.Path, http.StatusOK)

	get("/media", http.StatusOK)
	get("/settings", http.StatusOK)
	get("/does-not-exist", http.StatusNotFound)
	// The admin opens Admin from the user menu on every web page; setup is
	// gone for good.
	for _, path := range []string{"/admin", "/admin/users", "/admin/invites", "/admin/settings"} {
		get(path, http.StatusOK)
	}
	get("/admin/no-such-page", http.StatusNotFound)
	get("/setup", http.StatusNotFound)
	if body := get("/_/api/v1/session", http.StatusOK); !strings.Contains(body, `"admin":true`) {
		t.Errorf("session does not offer Admin: %s", body)
	}

	// Another user sees none of it in their own library or owner pages; the public
	// post and its media are readable by link until the post goes private.
	otherJar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	other := &http.Client{Jar: otherJar}
	// Members join by invite with Google; the Google round trip is the
	// account package's to test, so Bob is made through the services on the
	// app's database and given a session cookie.
	admin, err := kit.Identity.FirstAdmin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bob := kit.Member(t, admin, "bob@example.com", "Bob")
	baseURL, _ := url.Parse(base)
	otherJar.SetCookies(baseURL, []*http.Cookie{{Name: "arto_session", Value: kit.Session(t, bob.ID)}})
	// A member finds no Admin: its pages and actions are 404s that change
	// nothing.
	resp, err = other.PostForm(base+"/admin/users/"+admin.ID+"/disable", url.Values{})
	if err != nil {
		t.Fatalf("POST disable: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("member POST disable = %d, want 404", resp.StatusCode)
	}
	if u, err := kit.Identity.User(ctx, admin.ID); err != nil || u.Disabled {
		t.Errorf("member disabled the admin: %+v, %v", u, err)
	}
	otherGet := func(path string) (int, string) {
		t.Helper()
		resp, err := other.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(body)
	}
	for path, want := range map[string]int{
		"/_/api/v1/library":                 http.StatusOK,
		"/p/" + created.ID + "/revisions/1": http.StatusNotFound,
		"/_/api/v1/library?q=zebrafish":     http.StatusOK,
		"/admin":                            http.StatusNotFound,
		"/admin/users":                      http.StatusNotFound,
	} {
		if code, body := otherGet(path); code != want || strings.Contains(body, "Zebrafish allocators") {
			t.Errorf("other user GET %s = %d (want %d) or leaked the post", path, code, want)
		}
	}
	if code, body := otherGet("/p/" + created.ID); code != http.StatusOK || !strings.Contains(body, "Zebrafish allocators") {
		t.Errorf("other user GET public post = %d, want 200 with the post", code)
	}
	if code, _ := otherGet(uploaded.Path); code != http.StatusOK {
		t.Errorf("other user GET %s = %d, want 200", uploaded.Path, code)
	}
	priv, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "update_artifact", Arguments: map[string]any{
		"id": created.ID, "visibility": "private",
	}})
	if err != nil || priv.IsError {
		t.Fatalf("update_artifact visibility: %v %+v", err, priv)
	}
	if code, body := otherGet("/p/" + created.ID); code != http.StatusNotFound || strings.Contains(body, "Zebrafish allocators") {
		t.Errorf("other user GET private post = %d (want 404) or leaked the post", code)
	}
	if body := get(strings.TrimPrefix(created.URL, base), http.StatusOK); !strings.Contains(body, "Zebrafish allocators") {
		t.Error("owner lost access to their private post")
	}
}

// loggedSetupURL returns the url of the setup line in a JSON log.
func loggedSetupURL(t *testing.T, logs string) string {
	t.Helper()
	for line := range strings.Lines(logs) {
		var rec struct{ Msg, URL string }
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Msg == "no accounts yet; open this URL to create the first admin" {
			return rec.URL
		}
	}
	t.Fatalf("no setup URL in the log:\n%s", logs)
	return ""
}

// TestMediaIsPublicByURL checks the real wiring of the media handler: anyone
// with an image's URL gets it, with or without a session.
func TestMediaIsPublicByURL(t *testing.T) {
	t.Parallel()
	testMediaIsPublicByURL(t, sqliteData(t))
}

func testMediaIsPublicByURL(t *testing.T, data config.Data) {
	ctx := context.Background()
	cfg := deployedConfigOn(t, "127.0.0.1:0", data, "http://localhost", "t")
	cfg.LogLevel = "error"
	a, err := New(ctx, cfg, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { a.Close() })
	// The app runs on the real clock, so sessions must start now. Uploads
	// go to the app's own blob store.
	kit := deployedKit(t, data, a.backends, testkit.Options{Start: time.Now()})
	owner := kit.Admin(t, "ada@example.com", "Ada")
	img := kit.Image(t, kit.MediaOwner(owner.ID), 2, 2, "Dots")

	for _, tc := range []struct {
		name, cookie string
		want         int
	}{
		{"owner", kit.Session(t, owner.ID), http.StatusOK},
		{"anonymous", "", http.StatusOK},
		{"bad cookie", "not-a-session", http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://localhost"+img.Path(), nil)
		if tc.cookie != "" {
			req.AddCookie(&http.Cookie{Name: "arto_session", Value: tc.cookie})
		}
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: GET %s = %d, want %d", tc.name, img.Path(), rec.Code, tc.want)
		}
	}
}

// bearer adds an Authorization header to every request.
type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

// lockedBuffer is a log sink safe for the server's concurrent writes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
