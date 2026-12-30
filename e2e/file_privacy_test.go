package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestFileArtifactPrivacy exercises the compiled binary with real file reads,
// generated cards and an OTLP endpoint. The synthetic canaries live in file
// bytes and never in authored metadata. Varying the bytes while keeping the
// card inputs fixed detects a leak into PNG pixels, which a substring check
// of the encoded card could miss.
func TestFileArtifactPrivacy(t *testing.T) {
	t.Parallel()
	for _, backend := range []struct{ data, files string }{
		{"sqlite", "filesystem"}, {"postgres", "s3"},
	} {
		t.Run(backend.data+"/"+backend.files, func(t *testing.T) {
			testFileArtifactPrivacy(t, backend.data, backend.files)
		})
	}
}

func testFileArtifactPrivacy(t *testing.T, data, files string) {
	t.Helper()
	const first, second = "syntheticpayloadquasar", "syntheticpayloadnebula"
	var mu sync.Mutex
	var traces bytes.Buffer
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/traces" {
			mu.Lock()
			_, _ = io.Copy(&traces, r.Body)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(collector.Close)

	fixture := newDeployedStorage(t, data, files)
	telemetry := fmt.Sprintf("\n[telemetry]\nenabled = true\nsample_ratio = 1.0\notlp_endpoint = %q\n", collector.URL)
	web := startWith(t, webBinary, fixture.TOML+teamsOn+telemetry, fixture.Env, `mode = "deployed"`)
	owner := setupInstallation(t, web, "writer@example.com", "Writer", "correct horse battery", "Studio", "studio")
	anonymous := browser(t)
	grant := issueDeployedOAuth(t, web, web, owner, "writer@example.com")
	session := connectDeployedMCP(t, web, grant.Access)
	t.Cleanup(func() { _ = session.Close() })
	persona := personaHandle(t, session)
	privateKey := regexp.MustCompile(`artifact-files(?:/|%2[fF])(?:index|original|preview|staging)(?:/|%2[fF])[a-f0-9]{32}`)
	privateValues := []struct{ name, value string }{
		{"payload canary", first}, {"replacement canary", second},
		{"access token", grant.Access}, {"refresh token", grant.Refresh},
	}
	for name, value := range fixture.Secrets {
		privateValues = append(privateValues, struct{ name, value string }{name, value})
	}
	checkSurface := func(t *testing.T, where, data string) {
		t.Helper()
		for _, forbidden := range privateValues {
			if strings.Contains(data, forbidden.value) {
				t.Errorf("%s contains the %s", where, forbidden.name)
			}
		}
		if privateKey.MatchString(data) {
			t.Errorf("%s contains a private blob key", where)
		}
		if strings.Contains(strings.ToLower(data), "x-amz-signature=") {
			t.Errorf("%s contains a presigned URL", where)
		}
	}
	failTool := func(t *testing.T, tool string, args map[string]any, code string) {
		t.Helper()
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatalf("%s transport error: %v", tool, err)
		}
		var diagnostic struct{ Code string }
		details, err := json.Marshal(res.StructuredContent)
		if err != nil || json.Unmarshal(details, &diagnostic) != nil || !res.IsError || diagnostic.Code != code {
			t.Fatalf("%s returned diagnostic code %q, want %q (tool error = %t)", tool, diagnostic.Code, code, res.IsError)
		}
		checkSurface(t, tool+" structured diagnostic", string(details))
		checkSurface(t, tool+" diagnostic text", agentToolText(res))
	}

	db := openDeployedStorageDB(t, fixture)
	postCount := func(t *testing.T, want int) {
		t.Helper()
		var got int
		if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM posts").Scan(&got); err != nil || got != want {
			t.Fatalf("post count = %d, %v; want %d", got, err, want)
		}
	}
	// A full first chunk with a missing final byte is incomplete even
	// though the bytes received so far would parse as a valid text file.
	part := first + strings.Repeat(" ", (256<<10)-len(first))
	complete := part + "\n"
	var up struct {
		ID         string `json:"upload_id"`
		NextOffset int    `json:"next_offset"`
	}
	callTool(t, session, "begin_artifact_upload", map[string]any{
		"format": "txt", "size_bytes": len(complete), "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(complete))),
	}, &up)
	callTool(t, session, "put_artifact_chunk", map[string]any{
		"upload_id": up.ID, "offset": 0, "data_base64": base64.StdEncoding.EncodeToString([]byte(part)),
	}, &up)
	if up.NextOffset != len(part) {
		t.Fatalf("first chunk committed offset %d, want %d", up.NextOffset, len(part))
	}
	failTool(t, "create_artifact", map[string]any{
		"format": "txt", "persona": persona, "title": "Interrupted upload", "visibility": "link",
		"file": map[string]any{"upload_id": up.ID},
	}, "upload_offset")
	var aborted struct{ Aborted bool }
	callTool(t, session, "abort_artifact_upload", map[string]any{"upload_id": up.ID}, &aborted)
	if !aborted.Aborted {
		t.Fatal("interrupted upload did not abort")
	}
	postCount(t, 0)

	tests := []struct{ format, extension, source, malformed, diagnostic string }{
		{"txt", "txt", first + "\n", first + "\x00", "nul_byte"},
		{"log", "log", "[INFO] " + first + "\n", first + "\x00", "nul_byte"},
		{"csv", "csv", "label,value\nrow," + first + "\n", "label\n\"" + first, "csv_unclosed_quote"},
		{"json", "json", `{"` + first + `":true}`, `{"` + first + `":1,"` + first + `":2}`, "json_duplicate_key"},
		{"image", "svg", `<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"><title>` + first +
			`</title><circle cx="4" cy="4" r="3"/></svg>`, first, "unsupported_image"},
	}
	for i, tc := range tests {
		t.Run(tc.format, func(t *testing.T) {
			const title = "Public fixture metadata"
			file := func(source string) map[string]any {
				encoded := base64.StdEncoding.EncodeToString([]byte(source))
				privateValues = append(privateValues, struct{ name, value string }{"encoded " + tc.format + " input", encoded})
				return map[string]any{"name": "fixture." + tc.extension, "data_base64": encoded}
			}
			input := map[string]any{
				"format": tc.format, "title": title, "persona": persona, "visibility": "link", "file": file(tc.malformed),
			}
			if tc.format == "image" {
				input["alt_text"] = "A circle"
			}
			failTool(t, "create_artifact", input, tc.diagnostic)
			postCount(t, i)
			input["file"] = file(tc.source)
			saved := createArtifact(t, session, input)
			postCount(t, i+1)
			page := expect(t, anonymous, web.base+saved.path(), http.StatusOK)
			head, _, ok := strings.Cut(page, "</head>")
			if !ok || !strings.Contains(head, `name="robots" content="noindex`) || !strings.Contains(head, `property="og:title"`) {
				t.Fatal("missing noindex or link metadata")
			}
			checkSurface(t, "link metadata", head)
			listing := reactLibrary(t, owner, web.base+"/t/studio", title)
			if !listing.contains(saved.path()) {
				t.Fatal("metadata search did not return the artifact")
			}
			checkSurface(t, "library snippets", listing.raw)
			if teamSearch(t, owner, web, "studio", first, saved.path()) {
				t.Error("library search indexed payload")
			}

			card := web.base + "/og/p/" + saved.ID + ".png"
			before := expect(t, anonymous, card, http.StatusOK)
			if _, err := png.DecodeConfig(strings.NewReader(before)); err != nil {
				t.Fatalf("card is not a PNG: %v", err)
			}
			checkSurface(t, "generated card", before)
			var updated struct{ Version int }
			replaced := strings.ReplaceAll(tc.source, first, second)
			callTool(t, session, "update_artifact", map[string]any{
				"id": saved.ID, "expected_version": 1, "file": file(replaced),
			}, &updated)
			if updated.Version != 2 {
				t.Fatalf("replacement did not advance the version: %d", updated.Version)
			}
			if after := expect(t, anonymous, card, http.StatusOK); after != before {
				t.Error("generated card changed after payload-only replacement")
			}
			original := web.base + "/_/files/" + saved.ID + "/2/original"
			if got := expect(t, anonymous, original, http.StatusOK); got != replaced {
				t.Fatal("original no longer matches the replacement fixture")
			}
			if tc.format == "image" {
				preview := expect(t, anonymous, web.base+"/_/images/"+saved.ID+"/2/preview", http.StatusOK)
				checkSurface(t, "generated image preview", preview)
			}
			if tc.format == "txt" && fixture.FilesDir != "" {
				// Restore exactly the original object under its existing key.
				// Moving just the data leaves the file driver's sidecar intact.
				var key string
				if err := db.QueryRowContext(t.Context(), `SELECT f.storage_key FROM posts p JOIN post_file_sources f ON f.id = p.file_source_id WHERE p.id = $1`, saved.ID).Scan(&key); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(fixture.FilesDir, key)
				backup := filepath.Join(t.TempDir(), "original")
				if err := os.Rename(path, backup); err != nil {
					t.Fatal(err)
				}
				checkSurface(t, "missing original response", expect(t, anonymous, original, http.StatusServiceUnavailable))
				failTool(t, "read_artifact_file", map[string]any{"id": saved.ID, "version": 2, "offset": 0, "limit": 64}, "file_unavailable")
				if !teamSearch(t, owner, web, "studio", title, saved.path()) {
					t.Error("missing source made metadata unavailable")
				}
				if err := os.Rename(backup, path); err != nil {
					t.Fatal(err)
				}
				if got := expect(t, anonymous, original, http.StatusOK); got != replaced {
					t.Error("restoring the blob did not restore the pinned original")
				}
			}
		})
	}

	_ = session.Close()
	web.stop(t) // flush the SDK before inspecting captured spans
	checkSurface(t, "server logs", web.logs.String())
	mu.Lock()
	defer mu.Unlock()
	if !bytes.Contains(traces.Bytes(), []byte("GET /_/files/{id}/{version}/original")) || !bytes.Contains(traces.Bytes(), []byte("POST /mcp")) {
		t.Fatal("collector did not receive the file read and MCP route spans")
	}
	checkSurface(t, "exported spans", traces.String())
}
