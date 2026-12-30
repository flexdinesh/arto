package e2e

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type logReceipt struct {
	Valid     bool
	Format    string
	ByteCount int `json:"byte_count"`
	SHA256    string
	Stats     struct {
		Lines       int
		LevelCounts map[string]int `json:"level_counts"`
	}
}

type logArtifact struct {
	ID, Slug, Title, Format string
	Version                 int
	FileValidation          logReceipt `json:"file_validation"`
}

func TestLogSnapshotTransports(t *testing.T) {
	t.Parallel()
	eachFileTransport(t, testLogSnapshotTransports)
}

func testLogSnapshotTransports(t *testing.T, transport fileTransport) {
	home, base, persona := transport.home, transport.base, transport.persona
	browserClient, connect, cli, failUpdate := transport.browser, transport.connect, transport.cli, transport.failCLI
	const payload = "zephyrpayloadmarker"
	const tail = "[ERROR] " + payload
	original := "\ufeffINFO boot " + strings.Repeat("x", (256<<10)-15) + "🔎\r\n" +
		`{"severity":"warning","message":"slow"}` + "\r  continuation\n" + tail
	path := filepath.Join(home, "deploysnapshot.LOG")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	var checked, saved logArtifact
	cli(&checked, "", "check", "--format", "log", "--file", path)
	cli(&saved, "", "create", "--format", "log", "--file", path, "--persona", persona)
	r := checked.FileValidation
	if checked.ID != "" || checked.Title != "deploysnapshot.LOG" || saved.Title != checked.Title ||
		saved.ID == "" || saved.Version != 1 || saved.Format != "log" || !reflect.DeepEqual(saved.FileValidation, r) ||
		!r.Valid || r.Format != "log" || r.ByteCount != len(original) || r.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(original))) ||
		r.Stats.Lines != 4 || r.Stats.LevelCounts["info"] != 1 || r.Stats.LevelCounts["warn"] != 1 ||
		r.Stats.LevelCounts["error"] != 1 || r.Stats.LevelCounts["unknown"] != 1 {
		t.Fatalf("LOG check %+v or save %+v differed from the original", checked, saved)
	}
	var got logArtifact
	download := filepath.Join(home, "result.log")
	noBody := cli(&got, "", "get", "--id", saved.ID, "--output", download)
	var list struct{ Items []logArtifact }
	noBody += cli(&list, "", "list", "--format", "log")
	if strings.Contains(noBody, payload) || strings.Contains(noBody, `"body_markdown"`) || len(list.Items) != 1 || list.Items[0].ID != saved.ID {
		t.Fatal("LOG get/list did not return metadata only")
	}
	requireTXTDownload(t, download, original)
	postPath := "/p/" + saved.Slug + "--" + saved.ID
	if listing := reactLibrary(t, browserClient, base, "deploysnapshot"); !listing.contains(postPath) || strings.Contains(listing.raw, payload) {
		t.Fatal("library search did not find the snapshot by filename without exposing its payload")
	}
	if reactLibrary(t, browserClient, base, payload).contains(postPath) {
		t.Fatal("library search matched LOG payload")
	}

	session := connect()
	t.Cleanup(func() { _ = session.Close() })
	update := []string{"update", "--id", saved.ID, "--expected-version", "1", "--file", "-"}
	failUpdate("format", "INFO ambiguous stdin", update...)
	failUpdate("nul_byte", "INFO invalid\x00", append(update, "--format", "log")...)
	cli(&got, "", "get", "--id", saved.ID)
	if got.Version != saved.Version {
		t.Fatalf("rejected update advanced version to %d", got.Version)
	}

	read := map[string]any{"id": saved.ID, "version": 1, "offset": len(original) - len(tail), "limit": 256 << 10}
	var part struct {
		Data string `json:"data_base64"`
		EOF  bool
	}
	callTool(t, session, "read_artifact_file", read, &part)
	if !part.EOF || part.Data != base64.StdEncoding.EncodeToString([]byte(tail)) {
		t.Fatalf("unexpected final MCP range: %+v", part)
	}
	const replacement = "WARN revised\r\n"
	cli(&got, replacement, append(update, "--file-name", "revised.LOG")...)
	if got.Title != saved.Title || got.Version != 2 || got.FileValidation.Format != "log" || got.FileValidation.Stats.LevelCounts["warn"] != 1 {
		t.Fatalf("unexpected LOG replacement: %+v", got)
	}
	late, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_artifact_file", Arguments: read})
	if err != nil || !late.IsError || !strings.Contains(agentToolText(late), "version_conflict") {
		t.Fatalf("late read of previous version: %v %+v", err, late)
	}
	read["version"], read["offset"] = got.Version, 0
	callTool(t, session, "read_artifact_file", read, &part)
	if !part.EOF || part.Data != base64.StdEncoding.EncodeToString([]byte(replacement)) {
		t.Fatalf("MCP read of replacement: %+v", part)
	}
}
