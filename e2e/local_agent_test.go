package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type validationReceipt struct {
	Valid       bool   `json:"valid"`
	ID          string `json:"id"`
	Version     int    `json:"version"`
	Title       string `json:"title"`
	TitleOrigin string `json:"title_origin"`
	SourceState string `json:"source_state"`
}

type agentArtifact struct {
	Validation   validationReceipt `json:"validation"`
	ID           string            `json:"id"`
	URL          string            `json:"url"`
	AdminURL     string            `json:"admin_url"`
	Title        string            `json:"title"`
	Summary      string            `json:"summary"`
	Format       string            `json:"format"`
	Status       string            `json:"status"`
	Visibility   string            `json:"visibility"`
	Version      int               `json:"version"`
	BodyMarkdown string            `json:"body_markdown"`
	ArtifactHTML string            `json:"artifact_html"`
}

func TestLocalAgentTransports(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		t.Skip("isolated foreground Unix service requires a regular Linux user")
	}
	home := t.TempDir()
	runDir, err := os.MkdirTemp("", "arto-agent-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(runDir) })
	// No display, credentials, user bus, or inherited Arto configuration.
	env := []string{"HOME=" + home, "XDG_RUNTIME_DIR=" + runDir}
	installed := filepath.Join(home, "arto")
	if err := os.Symlink(webBinary, installed); err != nil {
		t.Fatal(err)
	}
	service := startLocalProcess(t, env)
	socket := filepath.Join(runDir, "arto", "arto.sock")
	unix := &http.Client{
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}},
		Timeout: 5 * time.Second,
	}
	t.Cleanup(unix.CloseIdleConnections)
	waitLocalReady(t, unix)

	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	command := func(input string, args ...string) ([]byte, string, error) {
		cmd := exec.CommandContext(ctx, installed, args...)
		cmd.Env = env
		cmd.Stdin = strings.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return out, stderr.String(), err
	}
	cli := func(dst any, input string, args ...string) string {
		t.Helper()
		out, stderr, err := command(input, args...)
		if err != nil || stderr != "" {
			t.Fatalf("arto %v: %v\nstdout: %s\nstderr: %s", args, err, out, stderr)
		}
		if dst != nil && !json.Valid(out) {
			t.Fatalf("arto %v: expected exactly one JSON response: %s", args, out)
		}
		if dst != nil {
			if err := json.Unmarshal(out, dst); err != nil {
				t.Fatalf("arto %v: %v", args, err)
			}
		}
		return string(out)
	}
	failCLI := func(want, input string, args ...string) {
		t.Helper()
		out, stderr, err := command(input, args...)
		if err == nil || len(out) != 0 || !strings.Contains(stderr, want) {
			t.Fatalf("arto %v: wanted failure with %q, got %v\nstdout: %s\nstderr: %s", args, want, err, out, stderr)
		}
	}

	var personas struct{ Personas []struct{ Handle string } }
	cli(&personas, "", "persona", "list", "--json")
	if len(personas.Personas) != 1 || personas.Personas[0].Handle != "personal" {
		t.Fatalf("unexpected bootstrapped personas: %+v", personas)
	}
	var guide struct{ Markdown string }
	cli(&guide, "", "guide", "--json")
	if guide.Markdown != cli(nil, "", "guide") || !strings.Contains(guide.Markdown, "this machine") {
		t.Fatal("CLI guide did not return the local artifact guide")
	}
	failCLI("page", "", "artifact", "list", "--format", "article")
	var seed struct{ Items []agentArtifact }
	cli(&seed, "", "artifact", "list", "--limit", "5", "--json")
	if len(seed.Items) != 1 || seed.Items[0].Title != "Welcome to Arto" {
		t.Fatalf("clean-home library: %+v", seed)
	}
	reactDocument(t, unix, localOrigin+"/p/welcome-to-arto--"+seed.Items[0].ID)
	var welcome struct{ BodyHTML string }
	readAPI(t, unix, localOrigin+api+"/artifacts/"+seed.Items[0].ID, &welcome)
	for _, example := range []string{"arto guide", "arto persona list --json", "arto artifact list --limit 5 --json", "arto mcp"} {
		if !strings.Contains(welcome.BodyHTML, example) {
			t.Errorf("welcome page missing example %q", example)
		}
	}
	for _, help := range []struct {
		args []string
		want string
	}{
		{[]string{"guide", "--help"}, "-json"},
		{[]string{"persona", "list", "--help"}, "-json"},
		{[]string{"artifact", "check", "--help"}, "-filename"},
		{[]string{"artifact", "list", "--help"}, "-limit"},
		{[]string{"mcp", "--help"}, "stdio"},
	} {
		out, stderr, err := command("", help.args...)
		if err != nil || len(out) != 0 || !strings.Contains(stderr, help.want) {
			t.Fatalf("help %v: %v %s %s", help.args, err, out, stderr)
		}
	}

	sdk := mcp.NewClient(&mcp.Implementation{Name: "local-e2e", Version: "test"}, nil)
	cmd := exec.CommandContext(ctx, installed, "mcp")
	cmd.Env = env
	var mcpStderr lockedBuffer
	cmd.Stderr = &mcpStderr
	session, err := sdk.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("stdio initialization: %v\n%s", err, mcpStderr.String())
	}
	t.Cleanup(func() { _ = session.Close() })
	init := session.InitializeResult()
	if init.ServerInfo.Name != "arto" || !strings.Contains(init.Instructions, "desktop links") {
		t.Fatalf("unexpected initialize result: %+v", init)
	}
	var tools []string
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		tools = append(tools, tool.Name)
		// The local contract is personal-only: no team audiences.
		for _, schema := range []any{tool.InputSchema, tool.OutputSchema} {
			raw, err := json.Marshal(schema)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), `"team"`) || strings.Contains(tool.Description, "team") {
				t.Errorf("local %s mentions team audiences", tool.Name)
			}
		}
	}
	if strings.Contains(init.Instructions, "team") || strings.Contains(guide.Markdown, "Team: the user shared") {
		t.Error("local instructions or guide describe team audiences")
	}
	slices.Sort(tools)
	if !slices.Equal(tools, []string{"abort_artifact_upload", "archive_artifact", "begin_artifact_upload", "change_group", "check_artifact", "create_artifact",
		"get_artifact", "get_artifact_guide", "get_group", "list_artifacts", "list_groups", "list_personas",
		"put_artifact_chunk", "read_artifact_file", "update_artifact", "upload_image"}) {
		t.Fatalf("stdio tools = %v", tools)
	}
	var uris []string
	for resource, err := range session.Resources(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		res, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: resource.URI})
		if err != nil || len(res.Contents) != 1 {
			t.Fatalf("read %s: %+v %v", resource.URI, res, err)
		}
		page := res.Contents[0]
		if page.MIMEType != "text/markdown" || page.URI != resource.URI ||
			resource.URI == "arto://guide" && page.Text != guide.Markdown ||
			resource.URI == "arto://personas" && !strings.Contains(page.Text, "personal") {
			t.Errorf("unexpected %s resource", resource.URI)
		}
		uris = append(uris, resource.URI)
	}
	slices.Sort(uris)
	if !slices.Equal(uris, []string{"arto://guide", "arto://personas"}) {
		t.Fatalf("stdio resources = %v", uris)
	}
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("tool call %s: %v", name, err)
		}
		return res
	}
	if res := call("get_artifact_guide", nil); res.IsError || agentToolText(res) != guide.Markdown {
		t.Fatal("stdio guide tool differs from guide resource")
	}
	if res := call("get_posting_guide", nil); res.IsError || agentToolText(res) != guide.Markdown {
		t.Fatal("stdio legacy guide call differs from guide resource")
	}

	var group struct {
		ID, URL, Visibility string
		Version             int
		Items               []struct{ ID string }
	}
	cli(&group, "", "group", "create", "--kind", "collection", "--title", "Reading list")
	cli(&group, "", "group", "add", "--id", group.ID, "--expected-version", strconv.Itoa(group.Version), "--artifact-id", seed.Items[0].ID)
	group.Items = nil
	readAgentResult(t, call("get_group", map[string]any{"id": group.ID}), &group)
	if group.Visibility != "private" || len(group.Items) != 1 || group.Items[0].ID != seed.Items[0].ID || group.URL != "/c/"+group.ID {
		t.Fatalf("stdio read of CLI collection: %+v", group)
	}
	reactDocument(t, unix, localOrigin+group.URL)
	var collection struct {
		Path  string
		Count int
	}
	readAPI(t, unix, localOrigin+api+"/groups/"+group.ID, &collection)
	if collection.Path != group.URL || collection.Count != 1 {
		t.Fatal("local collection deep link lost its saved item")
	}

	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"><circle cx="12" cy="12" r="8" fill="blue"/></svg>`
	imageFile := filepath.Join(home, "dot.svg")
	if err := os.WriteFile(imageFile, []byte(svg), 0o600); err != nil {
		t.Fatal(err)
	}
	var image struct {
		ID, URL, Path, Markdown string
		Created                 bool
	}
	cli(&image, "", "image", "upload", "--file", imageFile, "--alt", "Blue dot", "--json")
	if !image.Created || image.ID == "" || image.URL != image.Path ||
		!strings.HasPrefix(image.Path, "/media/") || image.Markdown != "![Blue dot]("+image.Path+")" {
		t.Fatalf("image result: %+v", image)
	}
	get(t, unix, localOrigin+image.Path).wantStatus(t, "uploaded image", http.StatusOK)
	res := call("upload_image", map[string]any{"data_base64": base64.StdEncoding.EncodeToString([]byte(svg)), "alt": "Replacement"})
	readAgentResult(t, res, &image)
	if image.Created || !strings.Contains(image.Markdown, "Blue dot") {
		t.Fatalf("duplicate image: %+v", image)
	}

	var page agentArtifact
	readAgentResult(t, call("create_artifact", map[string]any{
		"persona": "personal", "title": "Rollout notes", "body_markdown": "## Release\n\n" + image.Markdown,
	}), &page)
	var current agentArtifact
	cli(&current, "", "artifact", "get", "--id", page.ID, "--json")
	if current.ID != page.ID || current.Format != "page" || current.Status != "published" ||
		current.Version != 1 || !strings.Contains(current.BodyMarkdown, image.Markdown) {
		t.Fatalf("CLI read MCP page: %+v", current)
	}
	cli(&page, "## New rollout", "artifact", "update", "--id", page.ID, "--expected-version", "1",
		"--body-file", "-", "--edit-note", "Clarify the rollout", "--json")
	if page.Title != "Rollout notes" || page.Validation.SourceState != "checked" || page.Validation.Version != 2 {
		t.Fatalf("source replacement receipt: %+v", page)
	}
	var localCheck struct{ Validation validationReceipt }
	cli(&localCheck, "lead with prose", "artifact", "check", "--filename", "report.md", "--body-file", "-", "--json")
	if v := localCheck.Validation; !v.Valid || v.Title != "report.md" || v.TitleOrigin != "filename" || v.ID != "" {
		t.Fatalf("local basename check: %+v", v)
	}
	for version, via := range []string{"mcp", "cli"} {
		path := page.ID + "/revisions/" + strconv.Itoa(version+1)
		reactDocument(t, unix, localOrigin+"/p/"+path)
		var revision struct{ Via string }
		readAPI(t, unix, localOrigin+api+"/artifacts/"+path, &revision)
		if revision.Via != via {
			t.Errorf("revision %d did not record source %q", version+1, via)
		}
	}
	failCLI("version conflict", "", "artifact", "update", "--id", page.ID, "--expected-version", "1", "--title", "Stale")

	const html = `<!doctype html><html><head><title>Demo</title></head><body><main>Hello</main></body></html>`
	explanation := filepath.Join(home, "dashboard.md")
	if err := os.WriteFile(explanation, []byte("A searchable ferret dashboard."), 0o600); err != nil {
		t.Fatal(err)
	}
	var dashboard agentArtifact
	cli(&dashboard, html, "artifact", "create", "--persona", "personal", "--status", "draft",
		"--format", "html", "--title", "Dashboard", "--body-file", explanation, "--html-file", "-")
	link := "arto://artifact/" + dashboard.ID
	if dashboard.Status != "draft" || dashboard.URL != link || dashboard.AdminURL != link {
		t.Fatalf("draft link: %+v", dashboard)
	}
	readAgentResult(t, call("get_artifact", map[string]any{"id": dashboard.ID}), &current)
	if current.ArtifactHTML != html || current.Format != "html" || !strings.Contains(current.BodyMarkdown, "ferret") {
		t.Fatalf("MCP read CLI HTML: %+v", current)
	}
	var slides agentArtifact
	cli(&slides, "## First\n\nHello\n\n---\n\n## Second\n\nGoodbye", "artifact", "create",
		"--persona", "personal", "--format", "slides", "--title", "Demo", "--body-file", "-")
	if slides.Format != "slides" {
		t.Fatalf("slide result: %+v", slides)
	}
	var editedSlides agentArtifact
	readAgentResult(t, call("update_artifact", map[string]any{
		"id": slides.ID, "expected_version": slides.Version, "body_markdown": "## Revised first\n\n---\n\n## Revised second",
	}), &editedSlides)
	var cliSlides, reopenedSlides agentArtifact
	cli(&cliSlides, "", "artifact", "get", "--id", slides.ID)
	readAgentResult(t, call("get_artifact", map[string]any{"id": slides.ID}), &reopenedSlides)
	if editedSlides.Version != 2 || reopenedSlides != cliSlides || cliSlides.Format != "slides" ||
		cliSlides.Version != 2 || !strings.Contains(cliSlides.BodyMarkdown, "Revised second") {
		t.Fatalf("slide edit version %d, CLI read %+v, MCP read %+v", editedSlides.Version, cliSlides, reopenedSlides)
	}
	var filtered struct {
		Items []agentArtifact
		Total int
	}
	cli(&filtered, "", "artifact", "list", "--query", "ferret", "--status", "draft",
		"--visibility", "private", "--persona", "personal", "--limit", "1")
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].ID != dashboard.ID {
		t.Fatalf("list filters: %+v", filtered)
	}
	readAgentResult(t, call("list_artifacts", map[string]any{"query": "ferret", "status": "draft", "offset": 1}), &filtered)
	if filtered.Total != 1 || len(filtered.Items) != 0 {
		t.Fatalf("MCP list offset: %+v", filtered)
	}

	const runbook = "# Restart runbook\n\nUse the maintenance window to restart the service."
	var checked struct{ Valid bool }
	readAgentResult(t, call("check_artifact", map[string]any{"format": "markdown", "body_markdown": runbook}), &checked)
	if !checked.Valid {
		t.Fatal("MCP rejected the Markdown runbook")
	}
	var document agentArtifact
	readAgentResult(t, call("create_artifact", map[string]any{
		"format": "markdown", "body_markdown": runbook, "persona": "personal", "status": "draft",
	}), &document)
	readAgentResult(t, call("list_artifacts", map[string]any{"format": "markdown"}), &filtered)
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].ID != document.ID || document.Format != "markdown" {
		t.Fatalf("MCP Markdown list: artifact %+v, results %+v", document, filtered)
	}

	readAgentResult(t, call("update_artifact", map[string]any{
		"id": dashboard.ID, "expected_version": dashboard.Version, "status": "published",
		"artifact_html": strings.ReplaceAll(html, "Hello", "Updated dashboard"),
	}), &current)
	if current.Version != 2 || current.URL != link || current.Status != "published" {
		t.Fatalf("published link: %+v", current)
	}
	var cliHTML, reopenedHTML agentArtifact
	cli(&cliHTML, "", "artifact", "get", "--id", dashboard.ID)
	readAgentResult(t, call("get_artifact", map[string]any{"id": dashboard.ID}), &reopenedHTML)
	if cliHTML != reopenedHTML || cliHTML.Version != 2 || !strings.Contains(cliHTML.ArtifactHTML, "Updated dashboard") {
		t.Fatalf("HTML edit CLI read %+v, MCP read %+v", cliHTML, reopenedHTML)
	}

	// An exact original crosses the first base64 part in the middle of a rune.
	// CLI stdin uses the same upload path over the socket that stdio exposes.
	const partSize = 256 << 10
	txt := strings.Repeat("x", partSize-1) + "\U00010348\r\n" + strings.Repeat("\tline\r", partSize/16) + "last line"
	var checkedTXT txtArtifact
	cli(&checkedTXT, txt, "artifact", "check", "--format", "txt", "--file", "-", "--file-name", "Runbook.txt")
	checkedTXT.requireReceipt(t, txt)
	if checkedTXT.ID != "" {
		t.Fatal("preflight returned a committed ID")
	}
	var savedTXT txtArtifact
	cli(&savedTXT, txt, "artifact", "create", "--format", "txt", "--persona", "personal", "--file", "-", "--file-name", "Runbook.txt")
	savedTXT.requireReceipt(t, txt)
	if savedTXT.ID == "" || savedTXT.Version != 1 || savedTXT.Title != "Runbook.txt" {
		t.Fatalf("unexpected TXT commit %+v", savedTXT)
	}
	readAgentResult(t, call("get_artifact", map[string]any{"id": savedTXT.ID}), &savedTXT)
	if savedTXT.File.Name != "Runbook.txt" || savedTXT.File.ByteCount != len(txt) {
		t.Fatalf("unexpected TXT metadata: %+v", savedTXT)
	}
	var read struct {
		DataBase64 string `json:"data_base64"`
		EOF        bool   `json:"eof"`
	}
	readAgentResult(t, call("read_artifact_file", map[string]any{
		"id": savedTXT.ID, "version": 1, "offset": len(txt) - len("last line"), "limit": partSize,
	}), &read)
	last, err := base64.StdEncoding.DecodeString(read.DataBase64)
	if err != nil || string(last) != "last line" || !read.EOF {
		t.Fatalf("stdio last range: %q, EOF %v, %v", last, read.EOF, err)
	}
	destination := filepath.Join(home, "download.txt")
	var savedMetadata txtArtifact
	output := cli(&savedMetadata, "", "artifact", "get", "--id", savedTXT.ID, "--output", destination)
	if strings.Contains(output, "last line") || savedMetadata.File.SHA256 != savedTXT.File.SHA256 {
		t.Fatal("unexpected source or digest in download metadata")
	}
	requireTXTDownload(t, destination, txt)
	failCLI("already exists", "", "artifact", "get", "--id", savedTXT.ID, "--output", destination)
	requireTXTDownload(t, destination, txt)
	failCLI("nul_byte", "bad\x00file", "artifact", "update", "--id", savedTXT.ID, "--expected-version", "1", "--file", "-")
	var replaced txtArtifact
	cli(&replaced, "", "artifact", "update", "--id", savedTXT.ID, "--expected-version", "1", "--file", "-")
	replaced.requireReceipt(t, "")
	if replaced.Version != 2 || replaced.Title != "Runbook.txt" {
		t.Fatalf("replacement changed title or revision: %+v", replaced)
	}
	empty := filepath.Join(home, "empty.txt")
	cli(&replaced, "", "artifact", "get", "--id", savedTXT.ID, "--output", empty)
	requireTXTDownload(t, empty, "")
	if res := call("read_artifact_file", map[string]any{"id": savedTXT.ID, "version": 1, "offset": 0, "limit": partSize}); !res.IsError {
		t.Fatal("stdio accepted a stale read")
	}
	var progress struct {
		ID         string `json:"upload_id"`
		NextOffset int    `json:"next_offset"`
	}
	readAgentResult(t, call("begin_artifact_upload", map[string]any{
		"format": "txt", "size_bytes": len(txt), "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(txt))),
	}), &progress)
	for offset := 0; offset < len(txt); {
		end := min(offset+partSize, len(txt))
		readAgentResult(t, call("put_artifact_chunk", map[string]any{
			"upload_id": progress.ID, "offset": offset, "data_base64": base64.StdEncoding.EncodeToString([]byte(txt[offset:end])),
		}), &progress)
		if progress.NextOffset != end {
			t.Fatalf("stdio upload acknowledged byte %d, want %d", progress.NextOffset, end)
		}
		offset = end
	}
	var stagedTXT txtArtifact
	readAgentResult(t, call("create_artifact", map[string]any{
		"persona": "personal", "format": "txt", "file": map[string]any{"upload_id": progress.ID, "name": "Stdio.txt"},
	}), &stagedTXT)
	stagedTXT.requireReceipt(t, txt)
	stdioOutput := filepath.Join(home, "stdio.txt")
	cli(&savedMetadata, "", "artifact", "get", "--id", stagedTXT.ID, "--output", stdioOutput)
	requireTXTDownload(t, stdioOutput, txt)

	cli(&dashboard, "", "artifact", "update", "--id", dashboard.ID, "--expected-version", "2",
		"--format", "page", "--html-file", "")
	var converted agentArtifact
	readAgentResult(t, call("get_artifact", map[string]any{"id": dashboard.ID}), &converted)
	if converted.Version != 3 || converted.Format != "page" ||
		converted.ArtifactHTML != "" || !strings.Contains(converted.BodyMarkdown, "ferret") {
		t.Fatalf("HTML conversion: %+v", converted)
	}

	failCLI("cannot both read stdin", "", "artifact", "create", "--persona", "personal",
		"--body-file", "-", "--html-file", "-")
	failCLI("UTF-8", "\xff", "artifact", "update", "--id", page.ID, "--body-file", "-")
	failCLI("limit", strings.Repeat("x", (5<<20)+1), "image", "upload", "--file", "-", "--alt", "Oversize")
	failCLI("invalid", "not an image", "image", "upload", "--file", "-", "--alt", "Invalid")
	cli(&image, svg, "image", "upload", "--file", "-", "--alt", "Duplicate")
	if image.Created {
		t.Fatal("stdin duplicate created a second image")
	}
	for _, args := range []map[string]any{
		{"id": page.ID, "expected_version": "two", "title": "Bad version"},
		{"id": page.ID, "expected_version": 1, "title": "Stale MCP"},
	} {
		if res := call("update_artifact", args); !res.IsError {
			t.Fatalf("malformed or stale update accepted: %+v", res)
		}
	}
	// A forwarded UI request and a browser-origin request cannot reach RPC.
	for _, tc := range []struct{ host, origin string }{
		{host: "arto.local"},
		{host: "agent.arto.local", origin: "http://arto.local"},
	} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, localOrigin+"/_/agent/mcp", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		do(t, unix, req).wantStatus(t, "webview agent RPC", http.StatusNotFound)
	}

	var winnerCLI, winnerMCP bool
	t.Run("two clients race one expected version", func(t *testing.T) {
		t.Run("CLI", func(t *testing.T) {
			t.Parallel()
			out, stderr, err := command("", "artifact", "update", "--id", page.ID, "--expected-version", "2", "--title", "CLI wins")
			winnerCLI = err == nil
			if winnerCLI && !json.Valid(out) || !winnerCLI && !strings.Contains(stderr, "version conflict") {
				t.Errorf("race result: %v %s %s", err, out, stderr)
			}
		})
		t.Run("MCP", func(t *testing.T) {
			t.Parallel()
			res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "update_artifact", Arguments: map[string]any{
				"id": page.ID, "expected_version": 2, "title": "MCP wins",
			}})
			if err != nil {
				t.Fatal(err)
			}
			winnerMCP = !res.IsError
			if res.IsError && !strings.Contains(agentToolText(res), "version conflict") {
				t.Errorf("race result: %s", agentToolText(res))
			}
		})
	})
	cli(&current, "", "artifact", "get", "--id", page.ID)
	if winnerCLI == winnerMCP || current.Version != 3 ||
		winnerCLI && current.Title != "CLI wins" || winnerMCP && current.Title != "MCP wins" {
		t.Fatalf("CLI success=%v MCP success=%v current=%+v", winnerCLI, winnerMCP, current)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if stderr := mcpStderr.String(); stderr != "" {
		t.Fatalf("unexpected stdio diagnostics: %s", stderr)
	}
	service.stop(t)
}

type txtArtifact struct {
	ID, Title, Format string
	Version           int
	File              struct {
		Name      string
		ByteCount int    `json:"byte_count"`
		SHA256    string `json:"sha256"`
	}
	FileValidation struct {
		Valid     bool
		ByteCount int    `json:"byte_count"`
		SHA256    string `json:"sha256"`
	} `json:"file_validation"`
}

func (a txtArtifact) requireReceipt(t *testing.T, input string) {
	t.Helper()
	receipt := a.FileValidation
	if !receipt.Valid || receipt.ByteCount != len(input) || receipt.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(input))) {
		t.Fatalf("receipt does not match the %d-byte original: %+v", len(input), receipt)
	}
}

func requireTXTDownload(t *testing.T, path, input string) {
	t.Helper()
	downloaded, err := os.ReadFile(path)
	if err != nil || string(downloaded) != input {
		t.Fatalf("output does not match the %d-byte original: got %d bytes, %v", len(input), len(downloaded), err)
	}
}

func readAgentResult(t *testing.T, res *mcp.CallToolResult, dst any) {
	t.Helper()
	if res.IsError {
		t.Fatal(agentToolText(res))
	}
	data, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatal(err)
	}
}

func agentToolText(res *mcp.CallToolResult) string {
	if len(res.Content) > 0 {
		if text, ok := res.Content[0].(*mcp.TextContent); ok {
			return text.Text
		}
	}
	return ""
}
