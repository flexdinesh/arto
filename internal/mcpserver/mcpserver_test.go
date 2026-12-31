package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/chart"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/mcpserver"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/oauthserver"
	"github.com/flexdinesh/arto/internal/postcomponent"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
)

const baseURL = "https://blog.example.com"

// eachHTTPFixture starts the service clock at wall time so the MCP SDK's
// expiry check can use time.Now.
func eachHTTPFixture(t *testing.T, opts testkit.Options, run func(*testing.T, *testkit.Env)) {
	t.Helper()
	opts.Start = time.Now()
	testkit.EachDeployedWith(t, opts, run)
}

// env composes the HTTP MCP and OAuth servers over a real database.
type env struct {
	srv   *httptest.Server
	kit   *testkit.Env
	posts *posts.Service
	admin identity.User // the first user; zero until one exists
}

// newEnv mounts OAuth authorization and MCP behind the real session middleware.
func newEnv(t *testing.T, kit *testkit.Env, opts mcpserver.Options) *env {
	t.Helper()
	opts.Posts = kit.Posts
	opts.Media = kit.Media
	opts.BaseURL = baseURL + "/"
	opts.Version = "test"
	srv := httptest.NewUnstartedServer(nil)
	t.Cleanup(srv.Close)
	issuer := "http://" + srv.Listener.Addr().String()
	auth := authn.New(kit.Identity, authn.Options{})
	oauth, err := oauthserver.New(t.Context(), oauthserver.Options{
		Identity: kit.Identity, Auth: auth, Site: ui.Site{BaseURL: issuer}, Now: kit.Clock.Now, Teams: opts.Teams != nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	opts.OAuthTokens = oauth.TokenVerifier()
	opts.ResourceMetadataURL = oauth.ResourceMetadataURL()
	mux := http.NewServeMux()
	oauth.Register(mux)
	mux.Handle("/mcp", mcpserver.New(opts))
	srv.Config.Handler = auth.Middleware(mux)
	srv.Start()
	return &env{srv: srv, kit: kit, posts: kit.Posts}
}

// fixture is one user's MCP client session and its OAuth credential.
type fixture struct {
	cs         *mcp.ClientSession
	posts      *posts.Service
	user       string
	actor      posts.Actor // user in the installation team
	account    identity.User
	connection string
	secret     string
}

// user creates an account (the first one is the admin) with the given
// active personas, named "Persona <handle>", and approves an OAuth connection.
func (e *env) user(t *testing.T, name string, personas ...string) fixture {
	t.Helper()
	ctx := context.Background()
	email := name + "@example.com"
	var u identity.User
	if e.admin.ID == "" {
		u = e.kit.Admin(t, email, name)
		e.admin = u
	} else {
		u = e.kit.Member(t, e.admin, email, name)
	}
	for _, h := range personas {
		if _, err := e.posts.CreatePersona(ctx, u.ID, posts.PersonaInput{
			Handle: h, Name: "Persona " + h, Brief: "Writes as " + h + ".\nShort and concrete.",
		}); err != nil {
			t.Fatalf("CreatePersona %s: %v", h, err)
		}
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := url.Parse(e.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(origin, []*http.Cookie{{
		Name: authn.CookieName("session", "", false), Value: e.kit.Session(t, u.ID), Path: "/",
	}})
	browser := &http.Client{
		Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	secret := testkit.OAuthAccess(t, e.srv.URL, browser)
	connections, err := e.kit.Identity.OAuthConnections(ctx, u.ID)
	if err != nil || len(connections) != 1 {
		t.Fatalf("OAuth connections: %v, %v", connections, err)
	}
	return fixture{cs: e.connect(t, secret), posts: e.posts, user: u.ID, actor: e.kit.Actor(u.ID), account: u, connection: connections[0].ID, secret: secret}
}

// bearer adds an Authorization header to every request.
type bearer struct {
	secret string
	base   http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.secret)
	return b.base.RoundTrip(r)
}

func (e *env) connect(t *testing.T, secret string) *mcp.ClientSession {
	t.Helper()
	client := &http.Client{Transport: bearer{secret: secret, base: e.srv.Client().Transport}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: e.srv.URL + "/mcp", HTTPClient: client, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// newFixture returns user "ana" with personas ana, bob and release-bot.
func newFixture(t *testing.T, kit *testkit.Env) fixture {
	t.Helper()
	return newEnv(t, kit, mcpserver.Options{}).user(t, "ana", "ana", "bob", "release-bot")
}

// memFixture connects to NewServer in memory: no HTTP and no token, so only
// caller-independent features work.
func memFixture(t *testing.T, kit *testkit.Env, opts mcpserver.Options) fixture {
	t.Helper()
	opts.Posts = kit.Posts
	opts.Media = kit.Media
	opts.BaseURL = baseURL + "/"
	opts.Version = "test"
	srv := mcpserver.NewServer(opts)
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return fixture{cs: cs}
}

func (f fixture) call(t *testing.T, name string, args any) *mcp.CallToolResult {
	t.Helper()
	res, err := f.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	return res
}

// ok calls a tool, requires success and decodes its structured output.
func ok[T any](t *testing.T, f fixture, name string, args any) T {
	t.Helper()
	return decode[T](t, name, f.call(t, name, args))
}

// decode requires a successful result and decodes its structured output.
func decode[T any](t *testing.T, name string, res *mcp.CallToolResult) T {
	t.Helper()
	if res.IsError {
		t.Fatalf("%s: unexpected tool error: %s", name, text(res))
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("%s: marshal structured content: %v", name, err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: decode structured content %s: %v", name, raw, err)
	}
	return out
}

// fails calls a tool, requires a tool error and returns its text.
func fails(t *testing.T, f fixture, name string, args any) string {
	t.Helper()
	res := f.call(t, name, args)
	if !res.IsError {
		t.Fatalf("%s: expected tool error, got %s", name, text(res))
	}
	return text(res)
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func mustContain(t *testing.T, s string, subs ...string) {
	t.Helper()
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			t.Errorf("%q does not contain %q", s, sub)
		}
	}
}

type summary struct {
	ID             string `json:"id"`
	URL            string `json:"url"`
	AdminURL       string `json:"admin_url"`
	Slug           string `json:"slug"`
	Title          string `json:"title"`
	Status         string `json:"status"`
	Visibility     string `json:"visibility"`
	Format         string `json:"format"`
	Version        int    `json:"version"`
	PublishedAt    string `json:"published_at"`
	WordCount      int    `json:"word_count"`
	ReadingMinutes int    `json:"reading_minutes"`
}

type personaRef struct {
	Handle string `json:"handle"`
	Name   string `json:"name"`
}

type fullPost struct {
	summary
	Summary       string     `json:"summary"`
	BodyMarkdown  string     `json:"body_markdown"`
	ArtifactHTML  string     `json:"artifact_html"`
	Persona       personaRef `json:"persona"`
	CoverImageURL string     `json:"cover_image_url"`
	CanonicalURL  string     `json:"canonical_url"`
	CreatedAt     string     `json:"created_at"`
	UpdatedAt     string     `json:"updated_at"`
}

type list struct {
	Items []struct {
		ID           string     `json:"id"`
		Status       string     `json:"status"`
		Visibility   string     `json:"visibility"`
		Format       string     `json:"format"`
		Persona      personaRef `json:"persona"`
		BodyMarkdown *string    `json:"body_markdown"`
		ArtifactHTML *string    `json:"artifact_html"`
	} `json:"items"`
	Total      int `json:"total"`
	NextOffset int `json:"next_offset"`
}

type personaList struct {
	Personas []struct {
		Handle    string `json:"handle"`
		Name      string `json:"name"`
		Brief     string `json:"brief"`
		PostCount int    `json:"post_count"`
	} `json:"personas"`
}

func (l personaList) handles() []string {
	out := make([]string, 0, len(l.Personas))
	for _, p := range l.Personas {
		out = append(out, p.Handle)
	}
	return out
}

func ids(l list) []string {
	out := make([]string, 0, len(l.Items))
	for _, it := range l.Items {
		out = append(out, it.ID)
	}
	slices.Sort(out)
	return out
}

type agentContract struct {
	Tools map[string]struct {
		Input    []string `json:"input"`
		Required []string `json:"required"`
		Output   []string `json:"output"`
	} `json:"tools"`
	Resources map[string]struct {
		Name     string `json:"name"`
		MIMEType string `json:"mime_type"`
	} `json:"resources"`
}

func readAgentContract(t *testing.T) agentContract {
	t.Helper()
	data, err := os.ReadFile("testdata/agent-contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture agentContract
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

type toolSchema struct {
	Type        json.RawMessage       `json:"type"`
	Required    []string              `json:"required"`
	Properties  map[string]toolSchema `json:"properties"`
	Items       *toolSchema           `json:"items"`
	Description string                `json:"description"`
	Enum        []any                 `json:"enum"`
}

func (s toolSchema) fields(prefix string) []string {
	var fields []string
	for name, prop := range s.Properties {
		path := prefix + name
		fields = append(fields, path)
		fields = append(fields, prop.fields(path+".")...)
	}
	if s.Items != nil {
		fields = append(fields, s.Items.fields(strings.TrimSuffix(prefix, ".")+"[].")...)
	}
	return fields
}

func TestToolsList(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, kit *testkit.Env) {
		f := memFixture(t, kit, mcpserver.Options{})
		contract := readAgentContract(t)
		res, err := f.cs.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		byName := map[string]*mcp.Tool{}
		for _, tool := range res.Tools {
			byName[tool.Name] = tool
			if tool.Description == "" {
				t.Errorf("%s: no description", tool.Name)
			}
		}
		if got, want := slices.Sorted(maps.Keys(byName)), slices.Sorted(maps.Keys(contract.Tools)); !slices.Equal(got, want) {
			t.Fatalf("tools = %v, want %v", got, want)
		}
		decode := func(v any) toolSchema {
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var s toolSchema
			if err := json.Unmarshal(raw, &s); err != nil {
				t.Fatal(err)
			}
			return s
		}
		checkFields := func(tool, part string, got, want []string) {
			t.Helper()
			got, want = slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))
			if !slices.Equal(got, want) {
				t.Errorf("%s: %s fields %v, want %v", tool, part, got, want)
			}
		}
		for name, want := range contract.Tools {
			tool := byName[name]
			s := decode(tool.InputSchema)
			if string(s.Type) != `"object"` {
				t.Errorf("%s: input type %s", name, s.Type)
			}
			checkFields(name, "input", s.fields(""), want.Input)
			checkFields(name, "required input", s.Required, want.Required)
			if (tool.OutputSchema == nil) != (want.Output == nil) {
				t.Errorf("%s: output schema presence differs from fixture", name)
			}
			checkFields(name, "output", decode(tool.OutputSchema).fields(""), want.Output)
		}
		if got, want := decode(byName["begin_artifact_upload"].InputSchema).Properties["format"].Enum,
			[]any{"txt", "log", "json", "csv", "image"}; !slices.Equal(got, want) {
			t.Errorf("begin_artifact_upload format enum = %v, want %v", got, want)
		}
		for name, compatibility := range map[string][]any{
			"check_artifact":  {""},
			"create_artifact": {""},
			"update_artifact": {nil},
			"list_artifacts":  nil,
		} {
			want := append([]any{"page", "markdown", "mermaid", "slides", "html", "design", "txt", "log", "json", "csv", "image"}, compatibility...)
			if got := decode(byName[name].InputSchema).Properties["format"].Enum; !slices.Equal(got, want) {
				t.Errorf("%s format enum = %v, want %v", name, got, want)
			}
		}
		// Agents are told how to choose a persona.
		mustContain(t, decode(byName["create_artifact"].InputSchema).Properties["persona"].Description, "list_personas", "brief")
		// Limits in input descriptions are the domain's.
		limits := []struct{ tool, prop, want string }{
			{"check_artifact", "title", fmt.Sprintf("max %d Unicode characters", posts.MaxTitleRunes)},
			{"check_artifact", "body_markdown", fmt.Sprintf("1-%d chars", posts.MaxBodyRunes)},
			{"check_artifact", "artifact_html", fmt.Sprintf("max %d bytes", posts.MaxArtifactHTMLBytes)},
			{"check_artifact", "format", fmt.Sprintf("max %d slides", posts.MaxSlides)},
			{"create_artifact", "title", fmt.Sprintf("max %d Unicode characters", posts.MaxTitleRunes)},
			{"create_artifact", "summary", fmt.Sprintf("max %d chars", posts.MaxSummaryRunes)},
			{"create_artifact", "body_markdown", fmt.Sprintf("1-%d chars", posts.MaxBodyRunes)},
			{"create_artifact", "body_markdown", fmt.Sprintf("max %d arto-interactive/arto-svg/arto-chart", postcomponent.MaxPerPost)},
			{"update_artifact", "body_markdown", fmt.Sprintf("1-%d chars", posts.MaxBodyRunes)},
			{"create_artifact", "artifact_html", fmt.Sprintf("max %d bytes", posts.MaxArtifactHTMLBytes)},
			{"update_artifact", "artifact_html", fmt.Sprintf("max %d bytes", posts.MaxArtifactHTMLBytes)},
			{"update_artifact", "body_markdown", fmt.Sprintf("max %d arto-interactive/arto-svg/arto-chart", postcomponent.MaxPerPost)},
			{"update_artifact", "title", fmt.Sprintf("max %d Unicode characters", posts.MaxTitleRunes)},
			{"update_artifact", "summary", fmt.Sprintf("max %d chars", posts.MaxSummaryRunes)},
			{"update_artifact", "edit_note", fmt.Sprintf("max %d chars", posts.MaxEditNoteRunes)},
			{"upload_image", "alt", fmt.Sprintf("max %d chars", media.MaxAltRunes)},
			{"create_artifact", "format", fmt.Sprintf("max %d slides", posts.MaxSlides)},
			{"update_artifact", "format", fmt.Sprintf("max %d slides", posts.MaxSlides)},
		}
		for _, l := range limits {
			if desc := decode(byName[l.tool].InputSchema).Properties[l.prop].Description; !strings.Contains(desc, l.want) {
				t.Errorf("%s.%s description %s does not state %q", l.tool, l.prop, desc, l.want)
			}
		}
		for _, name := range []string{"get_artifact", "list_artifacts", "list_personas", "get_artifact_guide", "check_artifact", "read_artifact_file"} {
			if !byName[name].Annotations.ReadOnlyHint {
				t.Errorf("%s: not read-only", name)
			}
		}
		if byName["create_artifact"].Annotations.ReadOnlyHint {
			t.Error("create_artifact is read-only")
		}
	})
}

func TestInstructionsAndGuide(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, kit *testkit.Env) {
		f := memFixture(t, kit, mcpserver.Options{})
		ctx := context.Background()

		init := f.cs.InitializeResult()
		if init.ServerInfo.Name != "arto" || init.ServerInfo.Version != "test" {
			t.Errorf("server info = %+v", init.ServerInfo)
		}
		mustContain(t, init.Instructions, "list_personas", "brief", "persona", "get_artifact_guide", "arto://guide",
			"upload_image", "check_artifact", "create_artifact", "get_artifact", "update_artifact", "expected_version", "##",
			postcomponent.Interactive, postcomponent.SVG, postcomponent.Chart, "fallback_markdown", "reduced motion", "theme variables", "SVG palette")
		if strings.Contains(strings.ToLower(init.Instructions), "tags") {
			t.Errorf("instructions still mention tags: %q", init.Instructions)
		}
		if n := strings.Count(init.Instructions, "\n") + 1; n > 15 {
			t.Errorf("instructions are %d lines, want <= 15", n)
		}
		if strings.Index(init.Instructions, "list_personas") > strings.Index(init.Instructions, "create_artifact") {
			t.Error("instructions do not start the workflow with list_personas")
		}

		resources, err := f.cs.ListResources(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantResources := readAgentContract(t).Resources
		if len(resources.Resources) != len(wantResources) {
			t.Fatalf("resources = %+v", resources.Resources)
		}
		for _, r := range resources.Resources {
			if want := wantResources[r.URI]; r.Name != want.Name || r.MIMEType != want.MIMEType {
				t.Errorf("resource %s = %s, %s; want %s, %s", r.URI, r.Name, r.MIMEType, want.Name, want.MIMEType)
			}
		}
		read, err := f.cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "arto://guide"})
		if err != nil {
			t.Fatal(err)
		}
		if len(read.Contents) != 1 || read.Contents[0].MIMEType != "text/markdown" {
			t.Fatalf("contents = %+v", read.Contents)
		}
		guide := read.Contents[0].Text
		_, draft, _ := strings.Cut(guide, "**Page**")
		_, draft, _ = strings.Cut(draft, "```json")
		example, _, _ := strings.Cut(draft, "```")
		var page agentops.CreatePostInput
		if err := json.Unmarshal([]byte(example), &page); err != nil || page.Format != "page" || page.BodyMarkdown == "" {
			t.Fatalf("invalid page example: %s (%v)", example, err)
		}
		// Limits stated in the guide must match internal/posts and internal/media.
		mustContain(t, guide, "# Arto artifact guide", "## Personas", "`list_personas`", "`persona`", "Settings > Personas",
			fmt.Sprintf("max %d Unicode characters", posts.MaxTitleRunes), fmt.Sprintf("max %d chars", posts.MaxSummaryRunes),
			fmt.Sprintf("1–%d,%03d chars", posts.MaxBodyRunes/1000, posts.MaxBodyRunes%1000), fmt.Sprintf("max %d chars", posts.MaxEditNoteRunes),
			fmt.Sprintf("max %d MiB", media.DefaultMaxBytes>>20), fmt.Sprintf("Max %d chars", media.MaxAltRunes),
			fmt.Sprintf("max %d chars", posts.MaxSlugLen), "Raw HTML is stripped", "expected_version", "`visibility`", "anyone with the link",
			postcomponent.Interactive, postcomponent.SVG, fmt.Sprintf("at most %d component fences", postcomponent.MaxPerPost),
			fmt.Sprintf("`version: %d`", postcomponent.Version), fmt.Sprintf("1–%d characters", postcomponent.MaxTitleRunes),
			postcomponent.Chart, fmt.Sprintf("1–%d rows", chart.MaxRows), fmt.Sprintf("at most %d series", chart.MaxSeries),
			fmt.Sprintf("at most %d fields", chart.MaxFieldsPerRow), fmt.Sprintf("1–%d characters", chart.MaxTitleRunes),
			fmt.Sprintf("max %d characters", chart.MaxDescriptionRunes),
			"## Markdown format", "`check_artifact`", "## Slides", fmt.Sprintf("max %d slides", posts.MaxSlides),
			"## HTML artifacts", "`artifact_html`", fmt.Sprintf("max %d bytes", posts.MaxArtifactHTMLBytes))
		if strings.Index(guide, "`list_personas`") > strings.Index(guide, "`create_artifact`") {
			t.Error("guide workflow does not start with list_personas")
		}
		for _, gone := range []string{"`list_tags`", "`tags`", "## Tags"} {
			if strings.Contains(guide, gone) {
				t.Errorf("guide still mentions %s", gone)
			}
		}
		for _, doc := range []string{guide, init.Instructions} {
			if strings.Contains(doc, "author_handle") || strings.Contains(doc, "\u2014") {
				t.Error("guide or instructions mention author_handle or contain an em dash")
			}
		}

		res := f.call(t, "get_artifact_guide", map[string]any{})
		if res.IsError || text(res) != guide {
			t.Errorf("get_artifact_guide differs from resource (error=%v)", res.IsError)
		}
	})
}

// Without a token (NewServer in memory) every user-scoped tool and resource
// refuses to run.
func TestNoCallerIsUnauthenticated(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, kit *testkit.Env) {
		f := memFixture(t, kit, mcpserver.Options{})
		calls := map[string]map[string]any{
			"create_artifact":  {"persona": "ana", "body_markdown": "x"},
			"update_artifact":  {"id": "x", "title": "x"},
			"archive_artifact": {"id": "x", "archived": true},
			"get_artifact":     {"id": "x"},
			"list_artifacts":   {},
			"list_groups":      {},
			"get_group":        {"id": "x"},
			"change_group":     {"action": "delete", "id": "x", "expected_version": 1},
			"list_personas":    {},
			"upload_image":     {"data_base64": base64.StdEncoding.EncodeToString(pngBytes(t, 1, 1)), "alt": "x"},
		}
		for name, args := range calls {
			mustContain(t, fails(t, f, name, args), "unauthenticated")
		}
		if _, err := f.cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "arto://personas"}); err == nil ||
			!strings.Contains(err.Error(), "unauthenticated") {
			t.Errorf("read personas without token: %v", err)
		}
		// A verified token must name its connection's team.
		if _, err := mcpserver.Caller(&mcp.RequestExtra{TokenInfo: &auth.TokenInfo{UserID: "u", Extra: map[string]any{"via": "oauth:c"}}}); err == nil {
			t.Error("token without team authenticated")
		}
	})
}

func TestCreateGetUpdateConflict(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		ctx := context.Background()

		created := ok[summary](t, f, "create_artifact", map[string]any{
			"persona":       "@Release-Bot",
			"title":         "Faster SQLite writes with WAL",
			"summary":       "Why WAL mode matters.",
			"body_markdown": "## Setup\n\nEnable WAL:\n\n```sql\nPRAGMA journal_mode=WAL;\n```\n",
		})
		if created.Status != "published" || created.Version != 1 || created.PublishedAt == "" {
			t.Errorf("created = %+v", created)
		}
		if created.Slug != "faster-sqlite-writes-with-wal" || created.URL != baseURL+"/p/"+created.Slug+"--"+created.ID {
			t.Errorf("slug/url = %q %q", created.Slug, created.URL)
		}
		if created.AdminURL != baseURL+"/p/"+created.ID {
			t.Errorf("admin url = %q", created.AdminURL)
		}
		if created.WordCount == 0 || created.ReadingMinutes != 1 {
			t.Errorf("counts = %d words %d min", created.WordCount, created.ReadingMinutes)
		}

		getRes := f.call(t, "get_artifact", map[string]any{"id": created.ID})
		mustContain(t, text(getRes), "version 1", "PRAGMA journal_mode=WAL;", "expected_version=1", "persona: release-bot (Persona release-bot)")
		got := ok[fullPost](t, f, "get_artifact", map[string]any{"id": created.ID})
		if got.Persona != (personaRef{Handle: "release-bot", Name: "Persona release-bot"}) || got.Version != 1 ||
			!strings.Contains(got.BodyMarkdown, "PRAGMA") || got.Summary != "Why WAL mode matters." || got.CreatedAt == "" {
			t.Errorf("get_artifact = %+v", got)
		}

		updated := ok[summary](t, f, "update_artifact", map[string]any{
			"id": created.ID, "expected_version": 1, "title": "WAL mode in SQLite", "edit_note": "Shorter title",
		})
		if updated.Version != 2 || updated.Title != "WAL mode in SQLite" || updated.Slug != "wal-mode-in-sqlite" ||
			updated.URL != baseURL+"/p/wal-mode-in-sqlite--"+created.ID || updated.AdminURL != created.AdminURL {
			t.Errorf("updated = %+v", updated)
		}

		msg := fails(t, f, "update_artifact", map[string]any{"id": created.ID, "expected_version": 1, "summary": "stale"})
		mustContain(t, msg, "conflict", "version 2", "get_artifact", "expected_version")
		if p, err := f.posts.Get(ctx, f.actor, created.ID); err != nil || p.Summary != "Why WAL mode matters." || p.Version != 2 {
			t.Errorf("conflicting update was applied: %+v %v", p, err)
		}

		draft := ok[summary](t, f, "update_artifact", map[string]any{"id": created.ID, "expected_version": 2, "status": "draft"})
		if draft.Status != "draft" || draft.Version != 3 || draft.PublishedAt == "" || draft.URL != "" {
			t.Errorf("unpublished = %+v", draft)
		}

		mustContain(t, fails(t, f, "get_artifact", map[string]any{"id": "nope"}), `"nope" not found`, "list_artifacts")
		mustContain(t, fails(t, f, "update_artifact", map[string]any{"id": "nope", "title": "x"}), `"nope" not found`)

		// Every revision records the OAuth connection that made it.
		revs, err := f.posts.Revisions(ctx, f.actor, created.ID)
		if err != nil || len(revs) != 3 {
			t.Fatalf("revisions = %+v, %v", revs, err)
		}
		for _, r := range revs {
			if want := "oauth:" + f.connection; r.Via != want {
				t.Errorf("revision %d via = %q, want %q", r.Version, r.Via, want)
			}
		}
	})
}

func TestValidationErrors(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		base := func(over ...map[string]any) map[string]any {
			m := map[string]any{"persona": "ana", "title": "Hello", "body_markdown": "Hello."}
			for _, o := range over {
				maps.Copy(m, o)
			}
			return m
		}
		// One representative per mapping: SDK schema errors name the field,
		// domain validation and its sentinels reach the agent as complete text.
		cases := []struct {
			name string
			args map[string]any
			want []string
		}{
			{"missing persona", map[string]any{"body_markdown": "Hello."}, []string{"persona"}},
			{"unknown persona", base(map[string]any{"persona": "nobody"}), []string{`invalid persona: unknown persona "nobody"; use one of: ana, bob, release-bot`}},
			{"title too long", base(map[string]any{"title": strings.Repeat("x", posts.MaxTitleRunes+1)}), []string{fmt.Sprintf("invalid title: must be at most %d characters", posts.MaxTitleRunes)}},
			{"visibility", base(map[string]any{"visibility": "public"}), []string{"invalid visibility: " + posts.VisibilityMessage(kit.Posts.SettableVisibilities()), "create_artifact"}},
			{"retired format", base(map[string]any{"format": "article"}), []string{"format", "article", "page"}},
			{"format", base(map[string]any{"format": "deck"}), []string{"format", "deck", "markdown"}},
			{"unknown field", base(map[string]any{"body": "x"}), []string{"body"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				mustContain(t, fails(t, f, "create_artifact", tc.args), tc.want...)
			})
		}
		p := ok[summary](t, f, "create_artifact", base())
		mustContain(t, fails(t, f, "update_artifact", map[string]any{"id": p.ID}), "nothing to update", "visibility")
		mustContain(t, fails(t, f, "update_artifact", map[string]any{"id": " ", "title": "x"}), "invalid id: required")
		mustContain(t, fails(t, f, "update_artifact", map[string]any{"id": p.ID, "persona": "nobody"}),
			`invalid persona: unknown persona "nobody"; use one of: ana, bob, release-bot`, "update_artifact")
	})
}

func TestUpdatePartial(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		p := ok[summary](t, f, "create_artifact", map[string]any{
			"persona":         "ana",
			"title":           "Original title",
			"summary":         "Original summary.",
			"body_markdown":   "Original body.",
			"cover_image_url": "https://img.example.com/c.png",
			"canonical_url":   "https://ana.dev/post",
		})
		get := func() fullPost { return ok[fullPost](t, f, "get_artifact", map[string]any{"id": p.ID}) }

		// Omitted and null fields stay unchanged.
		ok[summary](t, f, "update_artifact", map[string]any{"id": p.ID, "body_markdown": "New body.", "title": nil, "format": nil})
		got := get()
		if got.BodyMarkdown != "New body." || got.Title != "Original title" || got.Summary != "Original summary." ||
			got.CoverImageURL != "https://img.example.com/c.png" || got.CanonicalURL != "https://ana.dev/post" ||
			got.Slug != "original-title" || got.Persona.Handle != "ana" || got.Format != "page" {
			t.Errorf("after body update: %+v", got)
		}

		// Explicit empty strings clear optional fields.
		ok[summary](t, f, "update_artifact", map[string]any{
			"id": p.ID, "summary": "", "cover_image_url": "", "canonical_url": "",
		})
		got = get()
		if got.Summary != "" || got.CoverImageURL != "" || got.CanonicalURL != "" ||
			got.Title != "Original title" || got.BodyMarkdown != "New body." {
			t.Errorf("after clearing: %+v", got)
		}

		// Clearing a title is rejected without a write; explicit slug still wins.
		mustContain(t, fails(t, f, "update_artifact", map[string]any{"id": p.ID, "title": ""}), "invalid title")
		if got = get(); got.Title != "Original title" || got.Slug != "original-title" || got.Version != 3 {
			t.Errorf("after clearing title: title %q slug %q version %d", got.Title, got.Slug, got.Version)
		}
		ok[summary](t, f, "update_artifact", map[string]any{"id": p.ID, "slug": "Custom Slug"})
		if got = get(); got.Slug != "custom-slug" || got.Version != 4 {
			t.Errorf("after slug: slug %q version %d", got.Slug, got.Version)
		}

		// persona alone is an update: it moves the post.
		ok[summary](t, f, "update_artifact", map[string]any{"id": p.ID, "persona": "bob"})
		if got = get(); got.Persona.Handle != "bob" || got.Version != 5 || got.BodyMarkdown != "New body." {
			t.Errorf("after persona move: %+v", got)
		}
	})
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{uint8(x * 37), uint8(y * 91), uint8(x ^ y), 255})
		}
	}
	return encodePNG(t, img)
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type upload struct {
	ID          string `json:"id"`
	URL         string `json:"url"`
	Path        string `json:"path"`
	Markdown    string `json:"markdown"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Created     bool   `json:"created"`
}

func TestUploadImage(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		data := pngBytes(t, 3, 2)
		b64 := base64.StdEncoding.EncodeToString(data)

		firstRes := f.call(t, "upload_image", map[string]any{"data_base64": b64, "alt": "Tiny [test] image", "filename": "tiny.png"})
		mustContain(t, text(firstRes), "Uploaded image/png 3x2")
		up := decode[upload](t, "upload_image", firstRes)
		if up.Width != 3 || up.Height != 2 || up.ContentType != "image/png" || !up.Created || up.SizeBytes != int64(len(data)) {
			t.Errorf("upload = %+v", up)
		}
		if !strings.HasPrefix(up.Path, "/media/") || !strings.HasSuffix(up.Path, ".png") || up.URL != baseURL+up.Path {
			t.Errorf("path/url = %q %q", up.Path, up.URL)
		}
		if up.Markdown != `![Tiny \[test\] image](`+up.Path+")" {
			t.Errorf("markdown = %q", up.Markdown)
		}

		// The same bytes as a wrapped data URI are de-duplicated; the original
		// alt text is kept.
		wrapped := b64[:10] + "\n" + b64[10:]
		againRes := f.call(t, "upload_image", map[string]any{"data_base64": "data:image/png;base64," + wrapped, "alt": "Again"})
		mustContain(t, text(againRes), "already uploaded this image", "reusing it")
		if again := decode[upload](t, "upload_image", againRes); again.ID != up.ID || again.Created {
			t.Errorf("data URI upload = %+v, want existing %s", again, up.ID)
		}

		// The uploaded path is accepted in posts.
		p := ok[summary](t, f, "create_artifact", map[string]any{
			"persona": "ana", "title": "Uploaded image", "body_markdown": "Look:\n\n" + up.Markdown, "cover_image_url": up.Path,
		})
		if p.ID == "" {
			t.Fatal("no post")
		}

		svg := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><script>alert(1)</script></svg>`))
		mustContain(t, fails(t, f, "upload_image", map[string]any{"data_base64": svg, "alt": "Logo", "filename": "logo.svg"}),
			`invalid image "logo.svg"`, "script")
		mustContain(t, fails(t, f, "upload_image", map[string]any{"data_base64": b64, "alt": "  "}), "invalid alt: required")
		mustContain(t, fails(t, f, "upload_image", map[string]any{"data_base64": "%%%not base64%%%", "alt": "x"}), "not valid base64")
		mustContain(t, fails(t, f, "upload_image", map[string]any{"data_base64": "data:image/png,abc", "alt": "x"}), "data URI")
		mustContain(t, fails(t, f, "upload_image", map[string]any{"data_base64": "", "alt": "x"}), "empty")
	})
}

func TestUploadImageOversize(t *testing.T) {
	t.Parallel()
	const limit = 2048
	eachHTTPFixture(t, testkit.Options{MaxImageBytes: limit}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		big := noisePNG(t, 40, 40)
		if len(big) <= limit {
			t.Fatalf("test image only %d bytes", len(big))
		}
		mustContain(t, fails(t, f, "upload_image", map[string]any{"data_base64": base64.StdEncoding.EncodeToString(big), "alt": "Big"}),
			"exceeds", "MiB limit", "compress")
		// Far beyond the bound: rejected before decoding, even if not valid base64.
		mustContain(t, fails(t, f, "upload_image", map[string]any{"data_base64": strings.Repeat("!", 10*limit), "alt": "Big"}), "exceeds")
		ok[upload](t, f, "upload_image", map[string]any{"data_base64": base64.StdEncoding.EncodeToString(pngBytes(t, 2, 2)), "alt": "Small"})
	})
}

func TestListPosts(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		mk := func(persona, status, format, body string) string {
			return ok[summary](t, f, "create_artifact", map[string]any{
				"persona": persona, "title": "Search fixture", "status": status, "format": format, "body_markdown": body,
			}).ID
		}
		a := mk("ana", "published", "markdown", "Goroutine channels explained.")
		b := mk("ana", "draft", "markdown", "Draft about channels.")
		c := mk("bob", "published", "", "Rust lifetimes primer.")

		all := ok[list](t, f, "list_artifacts", map[string]any{})
		if all.Total != 3 || len(all.Items) != 3 || all.NextOffset != 0 {
			t.Errorf("all = %+v", all)
		}
		for _, it := range all.Items {
			if it.BodyMarkdown != nil {
				t.Error("list items include body")
			}
			if want := map[string]string{a: "ana", b: "ana", c: "bob"}[it.ID]; it.Persona != (personaRef{Handle: want, Name: "Persona " + want}) {
				t.Errorf("item %s persona = %+v, want %s", it.ID, it.Persona, want)
			}
		}
		checks := []struct {
			args map[string]any
			want []string
		}{
			{map[string]any{"status": "draft"}, []string{b}},
			{map[string]any{"query": "lifetimes"}, []string{c}},
			{map[string]any{"persona": "ana", "status": "published"}, []string{a}},
			{map[string]any{"format": "page"}, []string{c}},
			{map[string]any{"format": "markdown", "query": "channels", "persona": "ana", "status": "draft"}, []string{b}},
			{map[string]any{"format": "markdown", "query": "lifetimes"}, nil},
		}
		for _, ch := range checks {
			if got := ids(ok[list](t, f, "list_artifacts", ch.args)); !slices.Equal(got, ch.want) {
				t.Errorf("list_artifacts %v = %v, want %v", ch.args, got, ch.want)
			}
		}

		page := ok[list](t, f, "list_artifacts", map[string]any{"format": "markdown", "limit": 1})
		if len(page.Items) != 1 || page.Total != 2 || page.NextOffset != 1 {
			t.Errorf("page 1 = %+v", page)
		}
		page2 := ok[list](t, f, "list_artifacts", map[string]any{"format": "markdown", "limit": 1, "offset": 1})
		if len(page2.Items) != 1 || page2.Total != 2 || page2.NextOffset != 0 {
			t.Errorf("page 2 = %+v", page2)
		}
		mustContain(t, text(f.call(t, "list_artifacts", map[string]any{"limit": 2})), "2 of 3", "next page: offset 2")
		mustContain(t, fails(t, f, "list_artifacts", map[string]any{"status": "archived"}), "draft, published or all")
	})
}

// Two users with their own tokens and personas see only their own data
// while agent team reads are off: every tool given another user's post
// answers "not found" and leaks nothing. A token acts in its connection's
// team, so neither the caller's own post in another team nor a teammate's
// link post is listed or found.
func TestOwnerScoping(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{Teams: true}, func(t *testing.T, kit *testkit.Env) {
		ctx := context.Background()
		e := newEnv(t, kit, mcpserver.Options{})
		a := e.user(t, "ana", "ana", "shared")
		b := e.user(t, "bea", "bea", "shared")

		pa := ok[summary](t, a, "create_artifact", map[string]any{"persona": "ana", "title": "Goroutines", "body_markdown": "Ana on goroutines."})
		html := ok[summary](t, a, "create_artifact", map[string]any{"persona": "ana", "title": "Dashboard", "format": "html",
			"artifact_html": artifactDocument, "body_markdown": "Readable explanation."})
		pb := ok[summary](t, b, "create_artifact", map[string]any{"persona": "shared", "title": "Lifetimes", "body_markdown": "Bea on lifetimes.", "visibility": "link"})

		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{"get_artifact", map[string]any{"id": pa.ID}},
			{"get_artifact", map[string]any{"id": html.ID}},
			{"update_artifact", map[string]any{"id": pa.ID, "title": "hijack"}},
			{"update_artifact", map[string]any{"id": pa.ID, "expected_version": 1, "title": "hijack"}},
			{"update_artifact", map[string]any{"id": pa.ID, "visibility": "link"}},
			{"update_artifact", map[string]any{"id": pa.ID, "format": "slides"}},
			{"update_artifact", map[string]any{"id": html.ID, "artifact_html": artifactDocument}},
		} {
			msg := fails(t, b, tc.tool, tc.args)
			mustContain(t, msg, "not found")
			for _, leak := range []string{"goroutines", "sourceonlyquasar", "Readable explanation"} {
				if strings.Contains(msg, leak) {
					t.Errorf("%s %v leaked %q: %s", tc.tool, tc.args, leak, msg)
				}
			}
		}
		for _, id := range []string{pa.ID, html.ID} {
			if p, err := a.posts.Get(ctx, a.actor, id); err != nil || p.Version != 1 || p.Visibility != posts.VisibilityPrivate {
				t.Errorf("A's post changed: %+v %v", p, err)
			}
		}

		design := kit.SharedTeam(t, e.admin, "Design", a.account)
		elsewhere := kit.Post(t, posts.CreateInput{
			Actor: posts.Actor{UserID: a.user, TeamID: design.ID}, Persona: "ana", BodyMarkdown: "Ana on channels.",
			Status: posts.StatusPublished, Visibility: posts.VisibilityLink,
		})
		for name, id := range map[string]string{
			"same user's post in another team": elsewhere.ID,
			"teammate's link post":             pb.ID,
		} {
			msg := fails(t, a, "get_artifact", map[string]any{"id": id})
			mustContain(t, msg, "not found")
			for _, leak := range []string{"channels", "lifetimes"} {
				if strings.Contains(msg, leak) {
					t.Errorf("%s leaked %q: %s", name, leak, msg)
				}
			}
		}

		// B cannot write as A's persona.
		mustContain(t, fails(t, b, "create_artifact", map[string]any{"persona": "ana", "title": "Fixture artifact", "body_markdown": "x"}),
			`unknown persona "ana"; use one of: bea, shared`)

		for _, tc := range []struct {
			f           fixture
			posts       []string
			personas    []string
			queryHidden string
			otherName   string
		}{
			{a, []string{pa.ID, html.ID}, []string{"ana", "shared"}, "lifetimes", "Persona bea"},
			{b, []string{pb.ID}, []string{"bea", "shared"}, "goroutines", "Persona ana"},
		} {
			read, err := tc.f.cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "arto://personas"})
			if err != nil {
				t.Fatalf("read personas resource: %v", err)
			}
			if body := read.Contents[0].Text; !strings.Contains(body, "Persona shared") || strings.Contains(body, tc.otherName) {
				t.Errorf("personas resource = %q, want own personas only", body)
			}
			if got, want := ids(ok[list](t, tc.f, "list_artifacts", nil)), slices.Sorted(slices.Values(tc.posts)); !slices.Equal(got, want) {
				t.Errorf("list_artifacts = %v, want %v", got, want)
			}
			if got := ok[list](t, tc.f, "list_artifacts", map[string]any{"query": tc.queryHidden}); got.Total != 0 {
				t.Errorf("search found another user's post: %+v", got)
			}
			if got := ok[personaList](t, tc.f, "list_personas", nil).handles(); !slices.Equal(got, tc.personas) {
				t.Errorf("list_personas = %v, want %v", got, tc.personas)
			}
		}
		if got := ok[list](t, a, "list_artifacts", map[string]any{"query": "channels"}); got.Total != 0 {
			t.Errorf("search found A's post in another team: %+v", got)
		}
		// Filters never reach another user's posts.
		if got := ok[list](t, a, "list_artifacts", map[string]any{"persona": "shared"}); got.Total != 0 {
			t.Errorf("A sees B's shared-persona posts: %+v", got)
		}
		if got := ok[list](t, b, "list_artifacts", map[string]any{"visibility": "private"}); got.Total != 0 {
			t.Errorf("B sees A's private posts: %+v", got)
		}
		if got := ok[list](t, b, "list_artifacts", map[string]any{"format": "html"}); got.Total != 0 {
			t.Errorf("B sees A's HTML artifact: %+v", got)
		}
		// Images: the same bytes are new for B, already uploaded for A.
		img := map[string]any{"data_base64": base64.StdEncoding.EncodeToString(pngBytes(t, 2, 3)), "alt": "Dots"}
		if up := ok[upload](t, a, "upload_image", img); !up.Created {
			t.Errorf("A first upload = %+v", up)
		}
		if up := ok[upload](t, b, "upload_image", img); !up.Created {
			t.Errorf("B upload of A's bytes = %+v, want created", up)
		}
		if up := ok[upload](t, a, "upload_image", img); up.Created {
			t.Errorf("A re-upload = %+v, want existing", up)
		}
	})
}

// visibility passes through create_artifact, update_artifact and the list_artifacts
// filter; defaults and preferences are the domain's (posts TestPreferences).
func TestVisibility(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		pub := ok[summary](t, f, "create_artifact", map[string]any{"persona": "ana", "title": "Shared", "body_markdown": "Shared by link.", "visibility": "link"})
		priv := ok[summary](t, f, "create_artifact", map[string]any{"persona": "ana", "title": "Private", "body_markdown": "Private by default."})
		if pub.Visibility != "link" || priv.Visibility != "private" {
			t.Errorf("visibilities = %q, %q; want link, private", pub.Visibility, priv.Visibility)
		}
		up := ok[summary](t, f, "update_artifact", map[string]any{"id": priv.ID, "expected_version": 1, "visibility": "link"})
		if up.Visibility != "link" || up.Version != 2 {
			t.Errorf("updated = %+v", up)
		}
		ok[summary](t, f, "update_artifact", map[string]any{"id": pub.ID, "visibility": "private"})
		if got := ids(ok[list](t, f, "list_artifacts", map[string]any{"visibility": "private"})); !slices.Equal(got, []string{pub.ID}) {
			t.Errorf("list_artifacts visibility=private = %v, want %v", got, pub.ID)
		}
		mustContain(t, fails(t, f, "list_artifacts", map[string]any{"visibility": "public"}), "invalid visibility: "+agentops.VisibilityFilterMessage(kit.Posts.Visibilities()))
	})
}
