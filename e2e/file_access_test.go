package e2e

import (
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const accessPayload = "fileaudiencefixturemarker"

type accessArtifact struct {
	artifactRef
	format, name, source string
}

func (a accessArtifact) original(version string) string {
	return "/_/files/" + a.ID + "/" + version + "/original"
}

// sourcePaths contains the version-pinned byte reads used by the reader.
func (a accessArtifact) sourcePaths(version string) []string {
	paths := []string{a.original(version)}
	prefix := "/_/files/" + a.ID + "/" + version
	switch a.format {
	case "image":
		prefix = "/_/images/" + a.ID + "/" + version
		paths = append(paths, prefix+"/preview", prefix+"/thumbnail", prefix+"/detail", prefix+"/animation")
	case "log":
		paths = append(paths, prefix+"/page", prefix+"/levels?block=0")
	default:
		paths = append(paths, prefix+"/page")
	}
	return paths
}

func saveAccessArtifact(t *testing.T, session *mcp.ClientSession, a accessArtifact, persona, title, visibility, status string) accessArtifact {
	t.Helper()
	args := map[string]any{
		"format": a.format, "persona": persona, "title": title, "visibility": visibility, "status": status,
		"file": map[string]any{"name": a.name, "text": a.source},
	}
	if a.format == "image" {
		args["alt_text"] = "A dot moves across a small sample diagram"
	}
	a.artifactRef = createArtifact(t, session, args)
	return a
}

func readAccessFile(t *testing.T, client *http.Client, web *process, path, byteRange, etag string, want int) (http.Header, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, web.base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("GET %s = %d, want %d", path, resp.StatusCode, want)
	}
	if resp.Header.Get("Cache-Control") != "private, no-store" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("GET %s did not protect its response", path)
	}
	if want == http.StatusNotFound {
		for _, header := range []string{"ETag", "Content-Disposition", "Content-Range"} {
			if resp.Header.Get(header) != "" {
				t.Errorf("denied %s disclosed %s", path, header)
			}
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		t.Fatal(err)
	}
	if want >= 400 && strings.Contains(string(body), accessPayload) {
		t.Fatalf("GET %s disclosed file input in an error", path)
	}
	return resp.Header, string(body)
}

func TestFileAudienceAcrossBinaryRestarts(t *testing.T) {
	const (
		password     = "correct horse battery"
		authorEmail  = "author@example.com"
		foreignEmail = "foreign@example.com"
	)
	storage := newDeployedStorage(t, "sqlite", "filesystem")
	start := func(teamsConfig string) *process {
		t.Helper()
		p := startWith(t, webBinary, storage.TOML+teamsConfig, storage.Env, `mode = "deployed"`)
		t.Cleanup(func() {
			if strings.Contains(p.logs.String(), accessPayload) {
				t.Error("server logs included synthetic file input")
			}
		})
		return p
	}
	web := start(teamsOn)
	anon := browser(t)
	operator := setupInstallation(t, web, "operator@example.com", "Operator", password, "Studio", "studio")
	author, _ := signUpAndJoin(t, web, inviteMember(t, operator, web, "studio", authorEmail), authorEmail, "Author", password)
	foreign, _ := signUpAndJoin(t, web, createTeam(t, operator, web, "Research", "research", foreignEmail), foreignEmail, "Foreign", password)

	authorGrant := issueDeployedOAuth(t, web, web, author, authorEmail)
	studio := connectDeployedMCP(t, web, authorGrant.Access)
	defer studio.Close()
	foreignGrant := issueDeployedOAuth(t, web, web, foreign, foreignEmail)
	research := connectDeployedMCP(t, web, foreignGrant.Access)
	defer research.Close()
	persona := personaHandle(t, studio)

	files := []accessArtifact{
		{format: "txt", name: "sample.txt", source: "Example notes\r\n" + accessPayload + "\r\n"},
		{format: "log", name: "sample.log", source: "INFO sample started\nERROR " + accessPayload + "\n"},
		{format: "csv", name: "sample.csv", source: "Key,Value\r\na," + accessPayload + "\r\n"},
		{format: "json", name: "sample.json", source: `{"sample":"` + accessPayload + `"}`},
		{format: "image", name: "sample.svg", source: `<svg xmlns="http://www.w3.org/2000/svg" width="32" height="16"><desc>` +
			accessPayload + `</desc><circle r="3"><animate attributeName="cx" from="3" to="12" dur="2s"/></circle></svg>`},
	}
	checkPaths := func(viewer *http.Client, a accessArtifact, version string, status int) {
		t.Helper()
		for _, path := range a.sourcePaths(version) {
			readAccessFile(t, viewer, web, path, "", "", status)
		}
	}
	etags := make([]string, len(files))
	for i, a := range files {
		a = saveAccessArtifact(t, studio, a, persona, "Sample "+a.format, "team", "published")
		files[i] = a
		reactDocument(t, operator, web.base+a.path())
		if focus := reactDocument(t, operator, web.base+a.path()+"?focus=1"); !strings.Contains(focus, "data-focus") {
			t.Fatalf("%s opened outside focus", a.format)
		}
		var page struct{ DownloadURL string }
		readAPI(t, operator, web.base+api+"/artifacts/"+a.ID, &page)
		if page.DownloadURL != a.original("1") {
			t.Fatalf("%s page lost its download", a.format)
		}
		checkPaths(operator, a, "1", http.StatusOK)
		checkPaths(foreign, a, "1", http.StatusNotFound)
		checkPaths(anon, a, "1", http.StatusNotFound)
		expectMCPPostNotFound(t, research, a.ID)
		readAccessFile(t, author, web, a.original("revisions/1"), "", "", http.StatusOK)
		readAccessFile(t, operator, web, a.original("revisions/1"), "", "", http.StatusNotFound)
		thumbnails := "/_/thumbs/" + a.ID + ".png"
		readAccessFile(t, operator, web, thumbnails, "", "", http.StatusOK)
		readAccessFile(t, foreign, web, thumbnails, "", "", http.StatusNotFound)

		h, body := readAccessFile(t, operator, web, a.original("1"), "bytes=1-3", "", http.StatusPartialContent)
		kind, params, err := mime.ParseMediaType(h.Get("Content-Disposition"))
		if err != nil || kind != "attachment" || params["filename"] != a.name || body != a.source[1:4] ||
			h.Get("Content-Range") != "bytes 1-3/"+strconv.Itoa(len(a.source)) || h.Get("ETag") == "" {
			t.Fatalf("%s original range headers or bytes differ", a.format)
		}
		etags[i] = h.Get("ETag")
		h, _ = readAccessFile(t, operator, web, a.original("1"), fmt.Sprintf("bytes=%d-", len(a.source)), "", http.StatusRequestedRangeNotSatisfiable)
		if h.Get("Content-Range") != "bytes */"+strconv.Itoa(len(a.source)) || h.Get("Content-Disposition") != "" {
			t.Fatalf("%s unsatisfiable range did not protect attachment metadata", a.format)
		}
		readAccessFile(t, operator, web, a.original("1"), "", etags[i], http.StatusNotModified)
		readAccessFile(t, foreign, web, a.original("1"), "bytes=999-", etags[i], http.StatusNotFound)
	}
	draft := saveAccessArtifact(t, studio, files[0], persona, "Draft with link audience", "link", "draft")
	checkPaths(operator, draft, "1", http.StatusNotFound)
	checkPaths(anon, draft, "1", http.StatusNotFound)
	expect(t, operator, web.base+draft.path()+"?focus=1", http.StatusNotFound)
	private := saveAccessArtifact(t, studio, files[0], persona, "Retain during removal", "private", "published")
	checkPaths(operator, private, "1", http.StatusNotFound)
	keys, err := os.ReadDir(filepath.Join(storage.FilesDir, "artifact-files", "original"))
	if err != nil || len(keys) == 0 {
		t.Fatalf("could not find originals in the test store: %v", err)
	}
	for _, key := range keys {
		if !key.IsDir() && !strings.HasSuffix(key.Name(), ".attrs") {
			expect(t, operator, web.base+"/media/"+key.Name(), http.StatusNotFound)
			expect(t, operator, web.base+"/artifact-files/original/"+key.Name(), http.StatusNotFound)
		}
	}

	web.stop(t)
	web = start("")
	for _, a := range files {
		checkPaths(operator, a, "1", http.StatusNotFound)
		checkPaths(author, a, "1", http.StatusOK)
		expect(t, operator, web.base+a.path()+"?focus=1", http.StatusNotFound)
	}
	expect(t, operator, web.base+"/t/studio/", http.StatusNotFound)
	web.stop(t)
	web = start(teamsOn)
	// OAuth audiences name the pre-restart origin. Reauthorize at the new
	// test listener so this uses the same consent and resource checks.
	authorGrant = issueDeployedOAuth(t, web, web, author, authorEmail)
	studio = connectDeployedMCP(t, web, authorGrant.Access)
	defer studio.Close()
	foreignGrant = issueDeployedOAuth(t, web, web, foreign, foreignEmail)
	research = connectDeployedMCP(t, web, foreignGrant.Access)
	defer research.Close()

	for i, a := range files {
		checkPaths(operator, a, "1", http.StatusOK)
		setFileAudience(t, studio, a.ID, 1, "link")
		readAccessFile(t, operator, web, a.original("1"), "bytes=0-0", etags[i], http.StatusConflict)
		checkPaths(anon, a, "2", http.StatusOK)
		checkPaths(foreign, a, "2", http.StatusOK)
		expectMCPPostNotFound(t, research, a.ID)
		tool, err := research.CallTool(t.Context(), &mcp.CallToolParams{
			Name: "read_artifact_file", Arguments: map[string]any{"id": a.ID, "version": 2, "offset": 0, "limit": 4},
		})
		if err != nil || tool == nil || !tool.IsError || !strings.Contains(agentToolText(tool), "not_found") ||
			strings.Contains(agentToolText(tool), accessPayload) {
			t.Fatalf("%s foreign MCP connection did not return a redacted not_found", a.format)
		}
		focus := expect(t, anon, web.base+a.path()+"?focus=1", http.StatusOK)
		if !strings.Contains(focus, `name="robots" content="noindex`) {
			t.Fatalf("%s link focus lost crawler noindex", a.format)
		}
		readAccessFile(t, anon, web, "/og/p/"+a.ID+".png", "", "", http.StatusOK)
		readAccessFile(t, anon, web, a.original("revisions/1"), "bytes=0-0", "", http.StatusNotFound)
	}
	removeMember(t, operator, web, "studio", authorEmail, false)
	expectBearerRejected(t, web, authorGrant.Access)
	for _, a := range files {
		checkPaths(anon, a, "2", http.StatusOK)
		readAccessFile(t, author, web, a.original("revisions/1"), "bytes=0-0", "", http.StatusNotFound)
	}
	readAccessFile(t, author, web, private.original("1"), "", "", http.StatusNotFound)

	rejoinFileAuthor(t, author, operator, web, authorEmail, password)
	readAccessFile(t, author, web, private.original("1"), "", "", http.StatusOK)
	authorGrant = issueDeployedOAuth(t, web, web, author, authorEmail)
	studio = connectDeployedMCP(t, web, authorGrant.Access)
	defer studio.Close()
	for _, a := range files {
		h, _ := readAccessFile(t, anon, web, a.original("2"), "", "", http.StatusOK)
		setFileAudience(t, studio, a.ID, 2, "private")
		checkPaths(anon, a, "2", http.StatusNotFound)
		checkPaths(operator, a, "3", http.StatusNotFound)
		expect(t, operator, web.base+a.path()+"?focus=1", http.StatusNotFound)
		readAccessFile(t, anon, web, a.original("2"), "bytes=0-0", h.Get("ETag"), http.StatusNotFound)
		readAccessFile(t, anon, web, "/og/p/"+a.ID+".png", "", "", http.StatusNotFound)
		checkPaths(author, a, "revisions/1", http.StatusOK)
	}

	removeMember(t, operator, web, "studio", authorEmail, true)
	expectBearerRejected(t, web, authorGrant.Access)
	rejoinFileAuthor(t, author, operator, web, authorEmail, password)
	for _, a := range append(files, private, draft) {
		readAccessFile(t, author, web, a.original("1"), "", "", http.StatusNotFound)
		readAccessFile(t, author, web, a.original("revisions/1"), "", "", http.StatusNotFound)
	}

	testFileTeamRecovery(t, web, operator, author, anon, research, foreignGrant.Access, authorEmail, foreignEmail, files[0])
}

func setFileAudience(t *testing.T, session *mcp.ClientSession, id string, version int, visibility string) {
	t.Helper()
	var saved struct{ Version int }
	callTool(t, session, "update_artifact", map[string]any{
		"id": id, "expected_version": version, "visibility": visibility,
	}, &saved)
	if saved.Version != version+1 {
		t.Fatalf("file audience change returned version %d, want %d", saved.Version, version+1)
	}
}

func rejoinFileAuthor(t *testing.T, author, operator *http.Client, web *process, email, password string) {
	t.Helper()
	invite := inviteMember(t, operator, web, "studio", email)
	post(t, author, web.base+"/login", url.Values{"email": {email}, "password": {password}, "next": {invite}}).
		wantRedirect(t, "sign in and rejoin", "/t/studio/")
	expect(t, author, web.base+"/t/studio/", http.StatusOK)
}

func testFileTeamRecovery(t *testing.T, web *process, operator, candidate, anon *http.Client, research *mcp.ClientSession, foreignToken, candidateEmail, foreignEmail string, source accessArtifact) {
	t.Helper()
	const title = "Synthetic content held by Research"
	persona := personaHandle(t, research)
	shared := saveAccessArtifact(t, research, source, persona, title, "team", "published")
	link := saveAccessArtifact(t, research, source, persona, "Research published link", "link", "published")
	post(t, operator, web.base+"/admin/users/"+accountID(t, operator, web, foreignEmail)+"/disable", nil).
		wantRedirect(t, "disable Research admin", "/admin/users")
	expectBearerRejected(t, web, foreignToken)
	readAccessFile(t, anon, web, link.original("1"), "", "", http.StatusNotFound)
	readAccessFile(t, anon, web, "/og/p/"+link.ID+".png", "", "", http.StatusNotFound)

	var teams struct{ Teams []struct{ ID, Name string } }
	readAPI(t, operator, web.base+api+"/admin/teams", &teams)
	i := slices.IndexFunc(teams.Teams, func(team struct{ ID, Name string }) bool { return team.Name == "Research" })
	if i < 0 {
		t.Fatal("Research missing from Teams")
	}
	detailPath := "/admin/teams/" + teams.Teams[i].ID
	reactDocument(t, operator, web.base+detailPath)
	var team struct {
		Team     struct{ EnabledAdmins, Published int }
		CanIssue bool
	}
	detail := readAPI(t, operator, web.base+api+detailPath, &team)
	if team.Team.EnabledAdmins != 0 || !team.CanIssue || team.Team.Published != 2 ||
		strings.Contains(detail, title) || strings.Contains(detail, accessPayload) {
		t.Fatal("team recovery did not expose aggregate state without file content")
	}
	invite := joinPath(t, post(t, operator, web.base+detailPath+"/admin-invite", url.Values{"email": {candidateEmail}}))
	if slug := acceptInvite(t, candidate, web, invite); slug != "research" {
		t.Fatalf("recovery joined %q, want research", slug)
	}
	expect(t, candidate, web.base+"/t/research/settings", http.StatusOK)
	readAccessFile(t, candidate, web, shared.original("1"), "", "", http.StatusOK)
	readAccessFile(t, candidate, web, link.original("1"), "", "", http.StatusOK)
	readAccessFile(t, candidate, web, shared.original("revisions/1"), "", "", http.StatusNotFound)
	expect(t, operator, web.base+"/t/research/", http.StatusNotFound)
	readAccessFile(t, operator, web, shared.original("1"), "", "", http.StatusNotFound)
	readAccessFile(t, operator, web, link.original("1"), "", "", http.StatusNotFound)
}
