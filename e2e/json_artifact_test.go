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

type jsonArtifact struct {
	ID, Title, Format string
	Version           int
	FileValidation    struct {
		Valid     bool
		Format    string
		ByteCount int `json:"byte_count"`
		SHA256    string
		Stats     struct {
			Root  string `json:"root_type"`
			Count *int   `json:"top_level_count"`
			Depth int    `json:"max_depth"`
		}
		Warnings []struct{ Code string }
	} `json:"file_validation"`
}

func TestJSONArtifactTransports(t *testing.T) {
	t.Parallel()
	eachFileTransport(t, testJSONArtifactTransports)
}

func testJSONArtifactTransports(t *testing.T, transport fileTransport) {
	const payload = "latepayloadmarker"
	const tail = `","late":{"needle":"` + payload + `"},"__proto__":-0}`
	original := "\ufeff\r\n{\"integer\":9007199254740993,\"exp\":-5E+40,\"wide\":\"" +
		strings.Repeat("x", 256<<10) + "🔎" + tail + "\r\n"
	path := filepath.Join(transport.home, "snapshot.JSON")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	var checked, saved jsonArtifact
	transport.cli(&checked, "", "check", "--format", "json", "--file", path)
	transport.cli(&saved, "", "create", "--format", "json", "--file", path, "--persona", transport.persona)
	r := checked.FileValidation
	if checked.ID != "" || checked.Title != "snapshot.JSON" || saved.Title != checked.Title ||
		saved.ID == "" || saved.Version != 1 || saved.Format != "json" || !reflect.DeepEqual(saved.FileValidation, r) ||
		!r.Valid || r.Format != "json" || r.ByteCount != len(original) || r.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(original))) ||
		r.Stats.Root != "object" || r.Stats.Count == nil || *r.Stats.Count != 5 || r.Stats.Depth != 2 ||
		len(r.Warnings) != 1 || r.Warnings[0].Code != "json_bom" {
		t.Fatalf("JSON check %+v or save %+v differed from the original", checked, saved)
	}

	var got jsonArtifact
	target := filepath.Join(transport.home, "output.json")
	meta := transport.cli(&got, "", "get", "--id", saved.ID, "--output", target)
	var list struct{ Items []jsonArtifact }
	meta += transport.cli(&list, "", "list", "--format", "json")
	if strings.Contains(meta, payload) || strings.Contains(meta, `"body_markdown"`) || len(list.Items) != 1 || list.Items[0].ID != saved.ID {
		t.Fatal("JSON get/list did not return metadata only")
	}
	requireTXTDownload(t, target, original)

	update := []string{"update", "--id", saved.ID, "--expected-version", "1", "--file", "-", "--format", "json"}
	transport.failCLI("json_duplicate_key", `{"example":1,"\u0065xample":2}`, update...)
	transport.cli(&got, "", "get", "--id", saved.ID)
	if got.Version != saved.Version {
		t.Fatalf("rejected update advanced version to %d", got.Version)
	}

	session := transport.connect()
	t.Cleanup(func() { _ = session.Close() })
	read := map[string]any{"id": saved.ID, "version": 1, "offset": strings.Index(original, tail), "limit": 256}
	var part struct {
		Data string `json:"data_base64"`
		EOF  bool
	}
	callTool(t, session, "read_artifact_file", read, &part)
	if !part.EOF || part.Data != base64.StdEncoding.EncodeToString([]byte(tail+"\r\n")) {
		t.Fatalf("unexpected final MCP range: %+v", part)
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "check_artifact", Arguments: map[string]any{"format": "json", "title": "Rejected JSON",
			"file": map[string]any{"text": " [\n  [false,]\n]"}},
	})
	if err != nil || !result.IsError || !strings.Contains(agentToolText(result), "line 2, column") ||
		!strings.Contains(agentToolText(result), `pointer "/0/1"`) {
		t.Fatalf("JSON MCP error did not report safe position: %+v, %v", result, err)
	}

	const replacement = "\r\nfalse\t"
	transport.cli(&got, replacement, append(update, "--file-name", "replacement.JSON")...)
	if got.Title != saved.Title || got.Version != 2 || got.FileValidation.Stats.Root != "boolean" ||
		got.FileValidation.Stats.Count != nil || got.FileValidation.Stats.Depth != 0 {
		t.Fatalf("unexpected JSON replacement: %+v", got)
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
