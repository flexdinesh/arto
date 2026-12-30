package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type imageArtifactResult struct {
	ID, Title, Format, Slug string
	Version                 int
	AltText                 string `json:"alt_text"`
	Metric                  struct {
		Kind          string
		Width, Height int
	}
	File struct {
		Name, SHA256, MIME string
		OriginalWarning    string `json:"original_warning"`
	} `json:"file"`
	FileValidation struct {
		Valid     bool
		ByteCount int `json:"byte_count"`
		SHA256    string
		Stats     struct {
			MIME          string
			Width, Height int
			Animated      *bool
			Frames        *int
		}
		Warnings []struct{ Fix string }
	} `json:"file_validation"`
}

func imagePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&out, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestImageArtifactTransports(t *testing.T) {
	eachFileTransport(t, testImageArtifactTransports)
}

func testImageArtifactTransports(t *testing.T, tr fileTransport) {
	const chunkSize = 256 << 10
	original := imagePNG(t, 640, 480)
	if len(original) <= chunkSize {
		t.Fatal("fixture must exercise staged transfer")
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(original))
	path := filepath.Join(tr.home, "field-survey.PNG")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	const alt = "Grayscale field survey"
	args := []string{"--format", "image", "--file", path}
	var checked, saved imageArtifactResult
	tr.failCLI("alt_text", "", append([]string{"check"}, args...)...)
	args = append(args, "--alt-text", "  "+alt+"  ")
	tr.cli(&checked, "", append([]string{"check"}, args...)...)
	tr.cli(&saved, "", append([]string{"create", "--persona", tr.persona}, args...)...)
	for _, result := range []imageArtifactResult{checked, saved} {
		receipt := result.FileValidation
		if !receipt.Valid || receipt.ByteCount != len(original) || receipt.SHA256 != digest ||
			receipt.Stats.MIME != "image/png" || receipt.Stats.Width != 640 || receipt.Stats.Height != 480 ||
			receipt.Stats.Animated == nil || *receipt.Stats.Animated || receipt.Stats.Frames == nil || *receipt.Stats.Frames != 1 ||
			len(receipt.Warnings) == 0 || !strings.Contains(receipt.Warnings[0].Fix, "unchanged") ||
			!strings.Contains(receipt.Warnings[0].Fix, "location or device") {
			t.Fatalf("image receipt does not match the submitted PNG: %+v", receipt)
		}
	}
	if checked.Title != "field-survey.PNG" || saved.Title != checked.Title || saved.Format != "image" ||
		saved.ID == "" || saved.Version != 1 || saved.AltText != alt || saved.Metric.Kind != "dimensions" ||
		saved.Metric.Width != 640 || saved.Metric.Height != 480 {
		t.Fatalf("wrong image metadata: check %+v, create %+v", checked, saved)
	}

	target := filepath.Join(tr.home, "download.png")
	var got imageArtifactResult
	meta := tr.cli(&got, "", "get", "--id", saved.ID, "--output", target)
	data, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(data, original) || got.File.SHA256 != digest ||
		got.File.Name != "field-survey.PNG" || got.File.MIME != "image/png" || got.AltText != alt ||
		!strings.Contains(got.File.OriginalWarning, "location or device") ||
		strings.Contains(meta, `"body_markdown"`) || strings.Contains(meta, `"data_base64"`) {
		t.Fatalf("wrong CLI download or metadata: %v, %s", err, meta)
	}

	session := tr.connect()
	t.Cleanup(func() { _ = session.Close() })
	read := map[string]any{"id": saved.ID, "version": 1, "offset": chunkSize, "limit": chunkSize}
	var part struct {
		Data   string `json:"data_base64"`
		SHA256 string
		EOF    bool
	}
	callTool(t, session, "read_artifact_file", read, &part)
	if !part.EOF || part.SHA256 != digest || part.Data != base64.StdEncoding.EncodeToString(original[chunkSize:]) {
		t.Fatal("MCP did not return the pinned PNG tail")
	}
	tr.failCLI("expected_version", "", "update", "--id", saved.ID, "--alt-text", "Changed description")
	callTool(t, session, "update_artifact", map[string]any{"id": saved.ID, "expected_version": 1, "alt_text": "Revised description"}, &got)
	if got.Version != 2 || got.AltText != "Revised description" || got.File.SHA256 != digest {
		t.Fatalf("alt-only edit changed the original or failed to version: %+v", got)
	}
	stale, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_artifact_file", Arguments: read})
	if err != nil || !stale.IsError || !strings.Contains(agentToolText(stale), "version_conflict") {
		t.Fatalf("late read of previous version: %v %+v", err, stale)
	}

	replacement := imagePNG(t, 16, 12)
	tr.cli(&got, string(replacement), "update", "--id", saved.ID, "--expected-version", "2", "--file", "-", "--file-name", "revised.PNG")
	if got.Version != 3 || got.Title != saved.Title || got.AltText != "Revised description" ||
		got.File.SHA256 != fmt.Sprintf("%x", sha256.Sum256(replacement)) {
		t.Fatalf("image replacement lost title, alt or source: %+v", got)
	}
	reactDocument(t, tr.browser, tr.base+"/p/"+saved.Slug+"--"+saved.ID)
	var page struct {
		Image       struct{ Alt, Path string }
		DownloadURL string
	}
	readAPI(t, tr.browser, tr.base+api+"/artifacts/"+saved.ID, &page)
	if page.Image.Alt != "Revised description" || page.Image.Path != "/_/images/"+saved.ID+"/3" ||
		page.DownloadURL != "/_/files/"+saved.ID+"/3/original" {
		t.Fatal("final page did not show the current protected preview and alt text")
	}
	preview := get(t, tr.browser, tr.base+page.Image.Path+"/preview")
	preview.wantStatus(t, "GET current preview", http.StatusOK)
	if !strings.HasPrefix(preview.header.Get("Content-Type"), "image/") || preview.body == "" {
		t.Fatal("current image descriptor did not resolve to a preview")
	}
	download := expect(t, tr.browser, tr.base+"/_/files/"+saved.ID+"/3/original", http.StatusOK)
	if download != string(replacement) {
		t.Fatal("final version did not download its exact original")
	}
	var list struct{ Items []imageArtifactResult }
	tr.cli(&list, "", "list", "--format", "image", "--query", "field-survey")
	if len(list.Items) != 1 || list.Items[0].ID != saved.ID {
		t.Fatal("image filter did not return the saved image")
	}
}

func TestImageTeamMCPAndReader(t *testing.T) {
	const password = "correct horse battery"
	store := newDeployedStorage(t, "sqlite", "filesystem")
	web := startWith(t, webBinary, store.TOML+teamsOn, store.Env, `mode = "deployed"`)
	admin := setupInstallation(t, web, "admin@example.com", "Admin", password, "Studio", "studio")
	invite := inviteMember(t, admin, web, "studio", "reader@example.com")
	reader, _ := signUpAndJoin(t, web, invite, "reader@example.com", "Reader", password)
	foreignInvite := createTeam(t, admin, web, "Research", "research", "foreign@example.com")
	foreign, _ := signUpAndJoin(t, web, foreignInvite, "foreign@example.com", "Foreign", password)
	connect := func(client *http.Client, email string) *mcp.ClientSession {
		t.Helper()
		grant := issueDeployedOAuth(t, web, web, client, email)
		session := connectDeployedMCP(t, web, grant.Access)
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	authorMCP := connect(admin, "admin@example.com")
	readerMCP := connect(reader, "reader@example.com")
	foreignMCP := connect(foreign, "foreign@example.com")

	source := imagePNG(t, 16, 12)
	encoded := base64.StdEncoding.EncodeToString(source)
	input := map[string]any{
		"format": "image", "alt_text": "A grayscale survey",
		"file": map[string]any{"name": "survey.png", "data_base64": encoded},
	}
	var checked imageArtifactResult
	callTool(t, authorMCP, "check_artifact", input, &checked)
	if !checked.FileValidation.Valid || checked.FileValidation.SHA256 != fmt.Sprintf("%x", sha256.Sum256(source)) {
		t.Fatalf("MCP check receipt: %+v", checked.FileValidation)
	}
	input["persona"], input["visibility"] = personaHandle(t, authorMCP), "team"
	saved := createArtifact(t, authorMCP, input)
	var part struct {
		Data string `json:"data_base64"`
	}
	read := map[string]any{"id": saved.ID, "version": 1, "offset": 0, "limit": 256 << 10}
	callTool(t, readerMCP, "read_artifact_file", read, &part)
	if part.Data != encoded {
		t.Fatal("teammate did not retrieve the original")
	}

	preview := web.base + "/_/images/" + saved.ID + "/1/preview"
	original := web.base + "/_/files/" + saved.ID + "/1/original"
	expect(t, reader, web.base+saved.path(), http.StatusOK)
	expect(t, reader, preview, http.StatusOK)
	expect(t, reader, original, http.StatusOK)
	expect(t, foreign, preview, http.StatusNotFound)
	expect(t, foreign, original, http.StatusNotFound)
	expectMCPPostNotFound(t, foreignMCP, saved.ID)
	result, err := foreignMCP.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_artifact_file", Arguments: read})
	if err != nil || !result.IsError || !strings.Contains(agentToolText(result), "not_found") {
		t.Fatalf("foreign MCP could address the original: %+v, %v", result, err)
	}
	removeMember(t, admin, web, "studio", "reader@example.com", false)
	expect(t, reader, preview, http.StatusNotFound)
}
