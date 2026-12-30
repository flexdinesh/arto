package e2e

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type csvArtifactResult struct {
	ID, Title, Format string
	Version           int
	Metric            struct {
		Kind  string
		Value int
	}
	FileValidation struct {
		Valid     bool
		Format    string
		ByteCount int `json:"byte_count"`
		SHA256    string
		Stats     struct {
			Records       int
			Rows          int
			Columns       int  `json:"max_columns"`
			HasHeader     bool `json:"has_header"`
			RaggedRecords int  `json:"ragged_records"`
			FormulaCells  int  `json:"formula_cells"`
		}
		Warnings []struct{ Code string }
	} `json:"file_validation"`
}

func TestCSVArtifactTransports(t *testing.T) {
	t.Parallel()
	eachFileTransport(t, testCSVArtifactTransports)
}

func testCSVArtifactTransports(t *testing.T, tr fileTransport) {
	const prefix = "\ufeff001,\""
	const late = "latepayloadmarkerＺ"
	const suffix = "\"\"🧪\r\n" + late + "\",\r\n\r\n002,=2+2,"
	original := prefix + strings.Repeat("x", (256<<10)-len(prefix)-1) + suffix
	path := filepath.Join(tr.home, "inventory.CSV")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	source := []string{"--format", "csv", "--file", path, "--has-header=false"}
	var checked, saved csvArtifactResult
	tr.cli(&checked, "", append([]string{"check"}, source...)...)
	tr.cli(&saved, "", append([]string{"create", "--persona", tr.persona}, source...)...)
	r := checked.FileValidation
	if checked.ID != "" || checked.Title != "inventory.CSV" || saved.Title != checked.Title ||
		saved.ID == "" || saved.Metric.Kind != "rows" || saved.Metric.Value != 3 || saved.Version != 1 || saved.Format != "csv" || !reflect.DeepEqual(saved.FileValidation, r) ||
		!r.Valid || r.Format != "csv" || r.ByteCount != len(original) || r.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(original))) ||
		r.Stats.Records != 3 || r.Stats.Rows != 3 || r.Stats.Columns != 3 || r.Stats.HasHeader || r.Stats.RaggedRecords != 1 ||
		r.Stats.FormulaCells != 1 || len(r.Warnings) != 2 {
		t.Fatalf("CSV check %+v or save %+v did not match source", checked, saved)
	}

	var got csvArtifactResult
	var list struct{ Items []csvArtifactResult }
	target := filepath.Join(tr.home, "download.csv")
	meta := tr.cli(&got, "", "get", "--id", saved.ID, "--output", target)
	meta += tr.cli(&list, "", "list", "--format", "csv", "--query", "inventory")
	if strings.Contains(meta, late) || strings.Contains(meta, `"body_markdown"`) || len(list.Items) != 1 || list.Items[0].ID != saved.ID {
		t.Fatal("CSV get/list did not return metadata only")
	}
	tr.cli(&list, "", "list", "--format", "csv", "--query", "latepayloadmarker")
	if len(list.Items) != 0 {
		t.Fatal("library search indexed CSV payload")
	}
	requireTXTDownload(t, target, original)

	update := []string{"update", "--id", saved.ID, "--expected-version", "1", "--file", "-", "--format", "csv"}
	tr.failCLI("csv_unclosed_quote", "head\r\n\"bad", update...)
	tr.cli(&got, "", "get", "--id", saved.ID)
	if got.Version != saved.Version {
		t.Fatalf("rejected update advanced version to %d", got.Version)
	}

	session := tr.connect()
	t.Cleanup(func() { _ = session.Close() })
	const tail = "002,=2+2,"
	read := map[string]any{"id": saved.ID, "version": 1, "offset": len(original) - len(tail), "limit": 256}
	var part struct {
		Data string `json:"data_base64"`
		EOF  bool
	}
	callTool(t, session, "read_artifact_file", read, &part)
	if !part.EOF || part.Data != base64.StdEncoding.EncodeToString([]byte(tail)) {
		t.Fatalf("unexpected final MCP range: %+v", part)
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "check_artifact", Arguments: map[string]any{"format": "csv", "title": "Rejected CSV",
			"file": map[string]any{"text": "head\r\n001,bad\"private-marker"}},
	})
	if err != nil || !result.IsError || !strings.Contains(agentToolText(result), "line 2, record 2, field 2") ||
		strings.Contains(agentToolText(result), "private-marker") {
		t.Fatalf("CSV MCP error did not report safe position: %+v, %v", result, err)
	}

	const replacement = "heading\r\n"
	tr.cli(&got, replacement, append(update, "--file-name", "header.csv")...)
	if got.Title != saved.Title || got.Version != 2 || got.FileValidation.Stats.Rows != 0 ||
		got.FileValidation.Stats.Records != 1 || !got.FileValidation.Stats.HasHeader {
		t.Fatalf("unexpected CSV replacement: %+v", got)
	}
	stale, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_artifact_file", Arguments: read})
	if err != nil || !stale.IsError || !strings.Contains(agentToolText(stale), "version_conflict") {
		t.Fatalf("late read of previous version: %v %+v", err, stale)
	}
	read["version"], read["offset"] = got.Version, 0
	callTool(t, session, "read_artifact_file", read, &part)
	if !part.EOF || part.Data != base64.StdEncoding.EncodeToString([]byte(replacement)) {
		t.Fatalf("MCP read of replacement: %+v", part)
	}
}

func TestCSVTeamMCPAndReader(t *testing.T) {
	t.Parallel()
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
	const source = "SKU,Location\r\n0002,payloadmarker\r\n"
	sheet := createArtifact(t, authorMCP, map[string]any{
		"format": "csv", "persona": personaHandle(t, authorMCP), "visibility": "team",
		"file": map[string]any{"name": "inventory.csv", "text": source},
	})
	page := web.base + sheet.path()
	original := web.base + "/_/files/" + sheet.ID + "/1/original"
	read := map[string]any{"id": sheet.ID, "version": 1, "offset": 0, "limit": 256}
	var part struct {
		Data string `json:"data_base64"`
	}
	callTool(t, readerMCP, "read_artifact_file", read, &part)
	if part.Data != base64.StdEncoding.EncodeToString([]byte(source)) {
		t.Fatal("teammate did not retrieve the original")
	}
	if !teamSearch(t, reader, web, "studio", "inventory", sheet.path()) || teamSearch(t, reader, web, "studio", "payloadmarker", sheet.path()) {
		t.Fatal("team search did not enforce CSV metadata-only indexing")
	}
	expect(t, reader, page+"?focus=1", http.StatusOK)
	expect(t, reader, original, http.StatusOK)
	expect(t, foreign, original, http.StatusNotFound)
	expect(t, reader, web.base+"/_/files/"+sheet.ID+"/revisions/1/original", http.StatusNotFound)
	expectMCPPostNotFound(t, foreignMCP, sheet.ID)

	callTool(t, authorMCP, "update_artifact", map[string]any{"id": sheet.ID, "expected_version": 1, "visibility": "link"}, new(csvArtifactResult))
	expect(t, reader, original, http.StatusConflict)
	linked := web.base + "/_/files/" + sheet.ID + "/2/original"
	expect(t, browser(t), linked, http.StatusOK)
	expectMCPPostNotFound(t, foreignMCP, sheet.ID)
	removeMember(t, admin, web, "studio", "reader@example.com", false)
	expect(t, reader, linked, http.StatusOK)
	callTool(t, authorMCP, "update_artifact", map[string]any{"id": sheet.ID, "expected_version": 2, "visibility": "private"}, new(csvArtifactResult))
	expect(t, browser(t), linked, http.StatusNotFound)
	expect(t, reader, linked, http.StatusNotFound)
}
