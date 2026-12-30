package e2e

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type matrixFile struct {
	format, label, ext, mime, metric, invalidCode string
	original, replacement, malformed              []byte
}

const matrixPayload = "matrixsyntheticsecret"

func matrixFiles(t *testing.T) []matrixFile {
	t.Helper()
	png := testPNG(t)
	metadata := []byte("tEXtComment\x00" + matrixPayload)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(metadata)-4))
	chunk = append(chunk, metadata...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(metadata))
	// A valid PNG text annotation stands in for private device metadata.
	withMetadata := bytes.Join([][]byte{png[:len(png)-12], chunk, png[len(png)-12:]}, nil)
	return []matrixFile{
		{"txt", "TXT", "txt", "text/plain", "lines", "nul_byte",
			[]byte("\ufeffDépart\r\n" + matrixPayload + "\rfin"), []byte("Replaced\r\nlast line\n"), []byte(matrixPayload + "\x00")},
		{"log", "Log", "log", "text/plain", "lines", "invalid_utf8",
			[]byte("2026-01-02T03:04:05Z [WARN] " + matrixPayload + "\r\n  detail\n"), []byte("{\"level\":\"info\",\"msg\":\"replaced\"}\n"), []byte(matrixPayload + "\xff")},
		{"csv", "CSV", "csv", "text/csv", "rows", "csv_unclosed_quote",
			[]byte("id," + matrixPayload + "\r\n001,\"north, west\"\r\n002,=3+4\r\n"), []byte("id,location\n003,east\n"), []byte("header\n\"" + matrixPayload)},
		{"json", "JSON", "json", "application/json", "source_bytes", "json_duplicate_key",
			[]byte("\ufeff{\"" + matrixPayload + "\":9007199254740993,\"items\":[true,null]}\n"), []byte("{\"items\":[false,-0]}\r\n"), []byte(`{"` + matrixPayload + `":1,"` + matrixPayload + `":2}`)},
		{"image", "Image", "png", "image/png", "dimensions", "unsupported_image",
			withMetadata, imagePNG(t, 12, 9), []byte(matrixPayload)},
	}
}

type matrixFileFacts struct {
	Name, SHA256, MIME string
	ByteCount          int `json:"byte_count"`
}

type matrixFileReceipt struct {
	Valid     bool
	Format    string
	ByteCount int `json:"byte_count"`
	SHA256    string
	Stats     json.RawMessage
	Warnings  json.RawMessage
}

type matrixArtifact struct {
	artifactRef
	Title, Summary, Format, Status, Visibility, URL string
	Version                                         int
	PublishedAt                                     string `json:"published_at"`
	File                                            matrixFileFacts
	Metric                                          struct{ Kind string }
	Validation                                      struct {
		ID          string
		Version     int
		SourceState string `json:"source_state"`
	}
	Receipt *matrixFileReceipt `json:"file_validation"`
}

func TestDeployedArtifactMatrix(t *testing.T) {
	for _, data := range []string{"sqlite", "postgres"} {
		for _, files := range []string{"filesystem", "s3"} {
			t.Run(data+"/"+files, func(t *testing.T) {
				testDeployedArtifactMatrix(t, data, files)
			})
		}
	}
}

func testDeployedArtifactMatrix(t *testing.T, data, files string) {
	const email, password = "operator@example.com", "correct horse battery"
	storage := newDeployedStorage(t, data, files)
	config := storage.TOML + teamsOn
	web := startWith(t, webBinary, config, storage.Env, `mode = "deployed"`)
	admin := setupInstallation(t, web, email, "Matrix Operator", password, "Studio", "studio")
	teammate, _ := signUpAndJoin(t, web, inviteMember(t, admin, web, "studio", "reader@example.com"), "reader@example.com", "Test Reader", password)
	grant := issueDeployedOAuth(t, web, web, admin, email)
	readerGrant := issueDeployedOAuth(t, web, web, teammate, "reader@example.com")
	author := connectDeployedMCP(t, web, grant.Access)
	reader := connectDeployedMCP(t, web, readerGrant.Access)
	defer author.Close()
	defer reader.Close()

	var profile struct {
		Personas []struct{ Handle, Name string }
		Team     struct{ Slug string }
	}
	callTool(t, author, "list_personas", nil, &profile)
	if profile.Team.Slug != "studio" || len(profile.Personas) != 1 {
		t.Fatalf("expected the installation team's author persona, got %+v", profile)
	}
	persona := profile.Personas[0]
	cli := matrixHostedCLI(t, web, admin)
	legacy := createMatrixLegacyArtifacts(t, author, persona.Handle)
	cases := matrixFiles(t)
	db := openDeployedStorageDB(t, storage)
	verifyMatrixAbortedUpload(t, web, admin, author, db, persona.Handle, cases[0])
	current := make([]matrixArtifact, len(cases))
	for i, fixture := range cases {
		t.Run(fixture.format, func(t *testing.T) {
			current[i] = testMatrixFile(t, web, admin, teammate, author, reader, persona.Handle, persona.Name, fixture, cli)
		})
	}
	if t.Failed() {
		return
	}
	requireMatrixObjectPlacement(t, storage, db, len(cases)*2)

	// Keep the configured issuer stable while the freshly started binary
	// binds another port, as in the deployed replica tests.
	_ = author.Close()
	_ = reader.Close()
	web.stop(t)
	restarted := startWith(t, webBinary, config, storage.Env, `mode = "deployed"`, fmt.Sprintf("base_url = %q", web.base))
	restartedAuthor := connectDeployedMCP(t, restarted, grant.Access)
	for i, fixture := range cases {
		t.Run(fixture.format+"/restart-delete", func(t *testing.T) {
			artifact := current[i]
			requireMatrixMCPBytes(t, restartedAuthor, artifact, fixture.replacement)
			matrixSearch(t, restarted, admin, restartedAuthor, fixture.format, "newname"+fixture.format, artifact.ID, true)
			expect(t, admin, restarted.base+artifact.path()+"?focus=1", http.StatusOK)
			var sources, revisions int
			err := db.QueryRowContext(t.Context(), `SELECT
				(SELECT count(*) FROM post_file_sources WHERE post_id = $1),
				(SELECT count(*) FROM post_revisions WHERE post_id = $1)`, artifact.ID).Scan(&sources, &revisions)
			if err != nil || sources != 2 || revisions != artifact.Version {
				t.Fatalf("after restart, got %d source descriptors and %d revisions, want 2 and %d: %v", sources, revisions, artifact.Version, err)
			}
			if fixture.format == "image" {
				expect(t, admin, restarted.base+fmt.Sprintf("/_/images/%s/%d/preview", artifact.ID, artifact.Version), http.StatusOK)
			}
			post(t, admin, restarted.base+"/p/"+artifact.ID+"/delete", nil).wantRedirect(t, "delete file artifact", "/t/studio/")
			expect(t, admin, restarted.base+matrixOriginal(artifact.ID, artifact.Version), http.StatusNotFound)
			expect(t, admin, restarted.base+matrixHistory(artifact.ID, 1), http.StatusNotFound)
			if fixture.format == "image" {
				expect(t, admin, restarted.base+fmt.Sprintf("/_/images/%s/%d/preview", artifact.ID, artifact.Version), http.StatusNotFound)
			}
			matrixSearch(t, restarted, admin, restartedAuthor, fixture.format, "newname"+fixture.format, artifact.ID, false)
			err = db.QueryRowContext(t.Context(), `SELECT
				(SELECT count(*) FROM post_file_sources WHERE post_id = $1),
				(SELECT count(*) FROM post_revisions WHERE post_id = $1)`, artifact.ID).Scan(&sources, &revisions)
			if err != nil || sources != 0 || revisions != 0 {
				t.Fatalf("file descriptors and revisions left after deletion: %d and %d, %v", sources, revisions, err)
			}
		})
	}
	for format, id := range legacy {
		matrixSearch(t, restarted, admin, restartedAuthor, format, "legacybody"+format, id, true)
	}
	matrixSearch(t, restarted, admin, restartedAuthor, "html", "matrixhtmlonly", legacy["html"], false)
	_ = restartedAuthor.Close()
	restarted.stop(t)
	for _, process := range []*process{web, restarted} {
		for _, marker := range []string{matrixPayload, grant.Access, grant.Refresh, readerGrant.Access, readerGrant.Refresh} {
			if strings.Contains(process.logs.String(), marker) {
				t.Error("deployed logs contain private fixture data or credentials")
			}
		}
	}
}

func verifyMatrixAbortedUpload(t *testing.T, web *process, admin *http.Client, author *mcp.ClientSession, db *sql.DB, persona string, fixture matrixFile) {
	t.Helper()
	const size = 256 << 10
	// Confirm one chunk of a larger file, then end the interrupted transfer.
	part := bytes.Repeat([]byte("x"), size)
	var progress struct {
		ID string `json:"upload_id"`
	}
	callTool(t, author, "begin_artifact_upload", map[string]any{"format": fixture.format, "size_bytes": size + 1}, &progress)
	put := map[string]any{"upload_id": progress.ID, "offset": 0, "data_base64": base64.StdEncoding.EncodeToString(part)}
	callTool(t, author, "put_artifact_chunk", put, &struct{}{})
	var result struct{ Aborted bool }
	callTool(t, author, "abort_artifact_upload", map[string]any{"upload_id": progress.ID}, &result)
	if !result.Aborted {
		t.Fatal("interrupted upload was not aborted")
	}
	matrixToolError(t, author, "put_artifact_chunk", put, "upload_aborted")
	matrixToolError(t, author, "create_artifact", map[string]any{
		"format": fixture.format, "title": "interruptedfixture", "persona": persona,
		"file": map[string]any{"name": "interrupted.txt", "upload_id": progress.ID},
	}, "upload_aborted")
	matrixSearch(t, web, admin, author, fixture.format, "interruptedfixture", "", false)
	var count int
	err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM artifact_upload_parts WHERE upload_id = $1`, progress.ID).Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("interrupted transfer retained %d part references after abort: %v", count, err)
	}
}

func testMatrixFile(t *testing.T, web *process, admin, teammate *http.Client, author, reader *mcp.ClientSession, persona, personaName string, fixture matrixFile, cli func(*testing.T, string, any, ...string)) matrixArtifact {
	t.Helper()
	format := fixture.format
	oldFilename, newFilename := "oldname"+format+"."+fixture.ext, "newname"+format+"."+fixture.ext
	input := map[string]any{"format": format, "title": "originaltitle" + format, "summary": "originalsummary" + format}
	if format == "image" {
		input["alt_text"] = "Synthetic grayscale rectangles"
	}

	input["file"] = matrixInline(oldFilename, fixture.malformed)
	matrixToolError(t, author, "check_artifact", input, fixture.invalidCode)
	input["persona"], input["visibility"] = persona, "team"
	matrixToolError(t, author, "create_artifact", input, fixture.invalidCode)
	badUpload := beginMatrixUpload(t, author, format, fixture.malformed)
	putMatrixFirstChunk(t, author, badUpload, fixture.malformed)
	input["file"] = map[string]any{"name": oldFilename, "upload_id": badUpload}
	matrixToolError(t, author, "create_artifact", input, fixture.invalidCode)
	callTool(t, author, "abort_artifact_upload", map[string]any{"upload_id": badUpload}, &struct{}{})
	matrixSearch(t, web, admin, author, format, "originaltitle"+format, "", false)

	input["file"] = matrixInline("inline"+format+"."+fixture.ext, fixture.original)
	input["status"], input["title"] = "draft", "inlinefixture"+format
	var inline matrixArtifact
	callTool(t, author, "create_artifact", input, &inline)
	requireMatrixReceipt(t, inline.Receipt, format, fixture.original)
	if inline.ID == "" || inline.Version != 1 || inline.Status != "draft" || inline.PublishedAt != "" {
		t.Fatalf("unexpected inline draft: %+v", inline)
	}
	expect(t, teammate, web.base+matrixOriginal(inline.ID, 1), http.StatusNotFound)
	requireMatrixMCPBytes(t, author, inline, fixture.original)
	post(t, admin, web.base+"/p/"+inline.ID+"/delete", nil).wantRedirect(t, "delete inline draft", "/t/studio/")

	uploadID := beginMatrixUpload(t, author, format, fixture.original)
	staged := map[string]any{"name": oldFilename, "upload_id": uploadID}
	input["file"], input["title"] = staged, "originaltitle"+format
	matrixToolError(t, author, "create_artifact", input, "upload_offset")
	matrixSearch(t, web, admin, author, format, "originaltitle"+format, "", false)
	for range 2 {
		putMatrixFirstChunk(t, author, uploadID, fixture.original)
	}
	check := maps.Clone(input)
	delete(check, "persona")
	delete(check, "status")
	delete(check, "visibility")
	var checked struct {
		Valid   bool
		Title   string
		Receipt *matrixFileReceipt `json:"file_validation"`
	}
	callTool(t, author, "check_artifact", check, &checked)
	requireMatrixReceipt(t, checked.Receipt, format, fixture.original)
	if !checked.Valid || checked.Title != input["title"] {
		t.Fatalf("staged check failed: %+v", checked)
	}
	matrixSearch(t, web, admin, author, format, "originaltitle"+format, "", false)

	var saved, replay matrixArtifact
	callTool(t, author, "create_artifact", input, &saved)
	callTool(t, author, "create_artifact", input, &replay)
	if saved.ID == "" || saved.Validation.ID != saved.ID || saved.Version != 1 || saved.Validation.Version != 1 ||
		saved.Status != "draft" || saved.Visibility != "team" || saved.PublishedAt != "" || saved.Metric.Kind != fixture.metric ||
		!reflect.DeepEqual(saved.Receipt, checked.Receipt) || saved.ID != replay.ID || saved.Version != replay.Version ||
		!reflect.DeepEqual(saved.Receipt, replay.Receipt) {
		t.Fatalf("staged save or replay differed from the checked draft: save %+v, replay %+v", saved, replay)
	}
	requireMatrixFacts(t, saved, fixture, oldFilename, fixture.original)
	expect(t, teammate, web.base+matrixOriginal(saved.ID, 1), http.StatusNotFound)
	requireMatrixMCPBytes(t, author, saved, fixture.original)

	published := updateMatrixArtifact(t, author, saved, map[string]any{"status": "published"})
	if published.PublishedAt == "" || published.Status != "published" {
		t.Fatalf("missing first publish metadata: %+v", published)
	}
	requireMatrixMCPBytes(t, reader, published, fixture.original)
	reactDocument(t, teammate, web.base+published.path()+"?panel=details")
	reactDocument(t, teammate, web.base+published.path()+"?focus=1")
	var page struct{ DownloadURL string }
	readAPI(t, teammate, web.base+api+"/artifacts/"+published.ID, &page)
	var details struct{ FileName string }
	readAPI(t, teammate, web.base+api+"/artifacts/"+published.ID+"/details", &details)
	if details.FileName != oldFilename || page.DownloadURL != matrixOriginal(published.ID, published.Version) {
		t.Fatal("artifact did not expose the current filename and protected download")
	}
	requireMatrixOriginal(t, teammate, web.base+matrixOriginal(published.ID, published.Version), oldFilename, fixture.mime, fixture.original)
	expect(t, teammate, web.base+matrixHistory(published.ID, 1), http.StatusNotFound)
	if format == "image" {
		expect(t, teammate, web.base+fmt.Sprintf("/_/images/%s/%d/preview", published.ID, published.Version), http.StatusOK)
	}
	for _, term := range []string{"originaltitle" + format, "originalsummary" + format, "oldname" + format, persona, personaName} {
		matrixSearch(t, web, teammate, reader, format, term, published.ID, true)
	}
	matrixSearch(t, web, teammate, reader, format, matrixPayload, published.ID, false)
	var filtered struct {
		libraryResult
		Formats []struct {
			Label string
			Count int
		}
	}
	readAPI(t, teammate, web.base+"/t/studio"+api+"/library?type="+format+"&status=published&visibility=team", &filtered)
	counted := false
	for _, f := range filtered.Formats {
		counted = counted || f.Label == fixture.label && f.Count == 1
	}
	if !filtered.contains(published.path()) || !counted {
		t.Fatal("published team artifact missing from the filtered library or its format count")
	}

	updated := updateMatrixArtifact(t, author, published, map[string]any{
		"file": matrixInline(newFilename, fixture.replacement), "edit_note": "Replacement for integration verification",
	})
	requireMatrixReceipt(t, updated.Receipt, format, fixture.replacement)
	requireMatrixFacts(t, updated, fixture, newFilename, fixture.replacement)
	if updated.Title != published.Title || updated.PublishedAt != published.PublishedAt {
		t.Fatal("replacing the source changed the stored title or time of first publication")
	}
	matrixToolError(t, author, "update_artifact", map[string]any{
		"id": updated.ID, "expected_version": published.Version, "file": matrixInline(oldFilename, fixture.original),
	}, "version_conflict")
	matrixToolError(t, reader, "read_artifact_file", map[string]any{
		"id": updated.ID, "version": published.Version, "offset": 0, "limit": 4,
	}, "version_conflict")
	expect(t, teammate, web.base+matrixOriginal(updated.ID, published.Version), http.StatusConflict)
	requireMatrixMCPBytes(t, reader, updated, fixture.replacement)
	matrixSearch(t, web, teammate, reader, format, "oldname"+format, updated.ID, false)
	matrixSearch(t, web, teammate, reader, format, "newname"+format, updated.ID, true)

	renamed := updateMatrixArtifact(t, author, updated, map[string]any{"title": "renamedtitle" + format, "summary": "renamedsummary" + format})
	if renamed.Validation.SourceState != "metadata_only" || renamed.Receipt != nil || renamed.File != updated.File {
		t.Fatalf("metadata-only change affected the source: %+v", renamed)
	}
	for _, term := range []string{"originaltitle" + format, "originalsummary" + format} {
		matrixSearch(t, web, teammate, reader, format, term, renamed.ID, false)
	}
	for _, term := range []string{"renamedtitle" + format, "renamedsummary" + format, "newname" + format} {
		matrixSearch(t, web, teammate, reader, format, term, renamed.ID, true)
	}

	originalHistory := expect(t, admin, web.base+matrixHistory(renamed.ID, 1), http.StatusOK)
	if !bytes.Equal([]byte(originalHistory), fixture.original) {
		t.Fatal("author history did not preserve the first exact original")
	}
	revision := func(version int) string {
		return fmt.Sprintf("/artifacts/%s/revisions/%d", updated.ID, version)
	}
	rev := web.base + fmt.Sprintf("/p/%s/revisions/%d", updated.ID, updated.Version)
	reactDocument(t, admin, rev)
	reactDocument(t, admin, rev+"/diff")
	var difference struct {
		File struct {
			Before, After struct{ Name, SHA256 string }
			Unchanged     bool
		}
	}
	readAPI(t, admin, web.base+api+revision(updated.Version)+"/diff", &difference)
	before, after := difference.File.Before, difference.File.After
	if difference.File.Unchanged || before.Name != oldFilename || before.SHA256 != published.File.SHA256 ||
		after.Name != newFilename || after.SHA256 != updated.File.SHA256 {
		t.Fatalf("replacement comparison is wrong: %+v", difference.File)
	}
	readAPI(t, admin, web.base+api+revision(renamed.Version)+"/diff", &difference)
	if !difference.File.Unchanged {
		t.Fatal("metadata-only comparison did not report unchanged bytes")
	}
	expect(t, teammate, rev+"/diff", http.StatusNotFound)
	expect(t, teammate, web.base+api+revision(updated.Version)+"/diff", http.StatusNotFound)

	output := filepath.Join(t.TempDir(), newFilename)
	var result matrixArtifact
	cli(t, "", &result, "artifact", "get", "--id", renamed.ID, "--output", output)
	requireMatrixFacts(t, result, fixture, newFilename, fixture.replacement)
	data, err := os.ReadFile(output)
	if err != nil || !bytes.Equal(data, fixture.replacement) || result.Version != renamed.Version {
		t.Fatalf("hosted CLI did not retrieve the current exact original: %v", err)
	}
	linked := updateMatrixArtifact(t, author, renamed, map[string]any{"visibility": "link"})
	anon := browser(t)
	expect(t, anon, web.base+linked.path(), http.StatusOK)
	requireMatrixOriginal(t, anon, web.base+matrixOriginal(linked.ID, linked.Version), newFilename, fixture.mime, fixture.replacement)
	private := updateMatrixArtifact(t, author, linked, map[string]any{"visibility": "private"})
	expect(t, anon, web.base+matrixOriginal(linked.ID, linked.Version), http.StatusNotFound)
	expect(t, teammate, web.base+matrixOriginal(private.ID, private.Version), http.StatusNotFound)
	return private
}

func createMatrixLegacyArtifacts(t *testing.T, author *mcp.ClientSession, persona string) map[string]string {
	t.Helper()
	result := make(map[string]string, 5)
	for _, format := range []string{"page", "markdown", "slides", "html", "mermaid"} {
		marker := "legacybody" + format
		body := "An explanation with " + marker + "."
		input := map[string]any{"persona": persona, "format": format, "title": "Old format " + format, "body_markdown": body}
		switch format {
		case "mermaid":
			input["body_markdown"] = "flowchart TD\n  A[" + marker + "] --> B[Done]"
		case "slides":
			input["body_markdown"] = body + "\n\n---\n\nSecond slide."
		case "html":
			input["artifact_html"] = "<!doctype html><html><head><title>Example</title></head><body>matrixhtmlonly</body></html>"
		}
		created := createArtifact(t, author, input)
		result[format] = created.ID
		var got struct {
			Format       string
			BodyMarkdown string `json:"body_markdown"`
			ArtifactHTML string `json:"artifact_html"`
		}
		callTool(t, author, "get_artifact", map[string]any{"id": created.ID}, &got)
		if got.Format != format || got.BodyMarkdown != input["body_markdown"] ||
			(format == "html" && got.ArtifactHTML != input["artifact_html"]) {
			t.Fatalf("legacy %s source changed in transit: %+v", format, got)
		}
	}
	return result
}

func matrixHostedCLI(t *testing.T, web *process, admin *http.Client) func(*testing.T, string, any, ...string) {
	t.Helper()
	home := t.TempDir()
	command := func(t *testing.T, input string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), webBinary, append(args, "--url", web.base)...)
		cmd.Env = []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config")}
		cmd.Stdin = strings.NewReader(input)
		return cmd
	}
	approveHostedCLI(t, command(t, "", "auth", "login"), web, admin)
	return func(t *testing.T, input string, result any, args ...string) {
		t.Helper()
		var stderr bytes.Buffer
		cmd := command(t, input, args...)
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("hosted CLI %v: %v (%s)", args, err, &stderr)
		}
		if err := json.Unmarshal(out, result); err != nil {
			t.Fatalf("decode hosted CLI result for %v: %v", args, err)
		}
	}
}

func openDeployedStorageDB(t *testing.T, storage deployedStorage) *sql.DB {
	t.Helper()
	if storage.DataDir != "" {
		return openSQLite(t, filepath.Join(storage.DataDir, "arto.db"))
	}
	for _, setting := range storage.Env {
		if dsn, ok := strings.CutPrefix(setting, "ARTO_E2E_DATABASE_URL="); ok {
			return openSQL(t, dsn)
		}
	}
	t.Fatal("missing database connection for the storage fixture")
	return nil
}

func requireMatrixObjectPlacement(t *testing.T, storage deployedStorage, db *sql.DB, want int) {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT storage_key FROM post_file_sources`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	objects := map[string]bool{}
	if storage.FilesDir == "" {
		for _, key := range storage.Blobs() {
			objects[key] = true
		}
	}
	var sources int
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(key, "artifact-files/original/") {
			t.Fatal("source object is outside the private originals namespace")
		}
		if storage.FilesDir != "" {
			if info, err := os.Stat(filepath.Join(storage.FilesDir, filepath.FromSlash(key))); err != nil || !info.Mode().IsRegular() {
				t.Fatal("source object missing from the configured files directory")
			}
		} else if !objects["arto/"+key] {
			t.Fatal("source object missing from the configured S3 bucket and prefix")
		}
		sources++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if sources != want {
		t.Fatalf("configured blob store holds %d referenced original sources, want %d", sources, want)
	}
}

func matrixInline(name string, source []byte) map[string]any {
	return map[string]any{"name": name, "data_base64": base64.StdEncoding.EncodeToString(source)}
}

func beginMatrixUpload(t *testing.T, author *mcp.ClientSession, format string, source []byte) string {
	t.Helper()
	var progress struct {
		ID   string `json:"upload_id"`
		Size int    `json:"chunk_size_bytes"`
		Next int    `json:"next_offset"`
	}
	callTool(t, author, "begin_artifact_upload", map[string]any{
		"format": format, "size_bytes": len(source), "sha256": matrixDigest(source),
	}, &progress)
	if progress.ID == "" || progress.Size != 256<<10 || progress.Next != 0 {
		t.Fatalf("unexpected upload start: %+v", progress)
	}
	return progress.ID
}

func putMatrixFirstChunk(t *testing.T, author *mcp.ClientSession, uploadID string, source []byte) {
	t.Helper()
	var progress struct {
		Next int `json:"next_offset"`
	}
	callTool(t, author, "put_artifact_chunk", map[string]any{
		"upload_id": uploadID, "offset": 0, "data_base64": base64.StdEncoding.EncodeToString(source),
	}, &progress)
	if progress.Next != len(source) {
		t.Fatalf("staged transfer confirmed byte %d, want %d", progress.Next, len(source))
	}
}

func matrixToolError(t *testing.T, session *mcp.ClientSession, tool string, args map[string]any, code string) {
	t.Helper()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil || res == nil || !res.IsError || !strings.Contains(agentToolText(res), code) {
		t.Fatalf("%s wanted a %s error, got %+v, %v", tool, code, res, err)
	}
	structured, err := json.Marshal(res.StructuredContent)
	if err != nil || strings.Contains(agentToolText(res), matrixPayload) || bytes.Contains(structured, []byte(matrixPayload)) {
		t.Fatalf("%s diagnostics exposed private fixture data or could not be decoded", tool)
	}
}

func updateMatrixArtifact(t *testing.T, author *mcp.ClientSession, before matrixArtifact, input map[string]any) matrixArtifact {
	t.Helper()
	input["id"], input["expected_version"] = before.ID, before.Version
	var after matrixArtifact
	callTool(t, author, "update_artifact", input, &after)
	if after.ID != before.ID || after.Format != before.Format || after.Version != before.Version+1 ||
		after.Validation.ID != before.ID || after.Validation.Version != after.Version {
		t.Fatalf("artifact update did not advance exactly once: %+v", after)
	}
	return after
}

func matrixDigest(source []byte) string { return fmt.Sprintf("%x", sha256.Sum256(source)) }

func requireMatrixReceipt(t *testing.T, receipt *matrixFileReceipt, format string, want []byte) {
	t.Helper()
	if receipt == nil || !receipt.Valid || receipt.Format != format || receipt.ByteCount != len(want) ||
		receipt.SHA256 != matrixDigest(want) || len(receipt.Stats) == 0 {
		t.Fatalf("unexpected %s receipt: %+v", format, receipt)
	}
}

func requireMatrixFacts(t *testing.T, saved matrixArtifact, fixture matrixFile, name string, want []byte) {
	t.Helper()
	expectedMIME := ""
	if fixture.format == "image" {
		expectedMIME = fixture.mime
	}
	if saved.Format != fixture.format || saved.Metric.Kind != fixture.metric ||
		saved.File != (matrixFileFacts{Name: name, SHA256: matrixDigest(want), ByteCount: len(want), MIME: expectedMIME}) {
		t.Fatalf("unexpected %s metadata: %+v", fixture.format, saved)
	}
}

func requireMatrixMCPBytes(t *testing.T, session *mcp.ClientSession, saved matrixArtifact, want []byte) {
	t.Helper()
	limit := (len(want) + 1) / 2
	digest := sha256.New()
	for offset := 0; offset < len(want); {
		var chunk struct {
			Data    string `json:"data_base64"`
			Offset  int
			Next    int `json:"next_offset"`
			Total   int `json:"total_bytes"`
			Version int
			SHA256  string
			EOF     bool
		}
		callTool(t, session, "read_artifact_file", map[string]any{
			"id": saved.ID, "version": saved.Version, "offset": offset, "limit": limit,
		}, &chunk)
		data, err := base64.StdEncoding.DecodeString(chunk.Data)
		next := min(offset+limit, len(want))
		if err != nil || chunk.Offset != offset || chunk.Next != next || len(data) != next-offset ||
			chunk.Total != len(want) || chunk.Version != saved.Version ||
			chunk.EOF != (next == len(want)) || chunk.SHA256 != matrixDigest(want) {
			t.Fatalf("invalid bounded MCP read at byte %d: range %d-%d, size %d, version %d, EOF %t, error %v",
				offset, chunk.Offset, chunk.Next, chunk.Total, chunk.Version, chunk.EOF, err)
		}
		_, _ = digest.Write(data)
		offset = next
	}
	if fmt.Sprintf("%x", digest.Sum(nil)) != matrixDigest(want) {
		t.Fatal("reassembled MCP ranges did not match the original")
	}
}

func matrixOriginal(id string, version int) string {
	return fmt.Sprintf("/_/files/%s/%d/original", id, version)
}

func matrixHistory(id string, version int) string {
	return fmt.Sprintf("/_/files/%s/revisions/%d/original", id, version)
}

func requireMatrixOriginal(t *testing.T, c *http.Client, target, name, sourceMIME string, want []byte) {
	t.Helper()
	downloadMIME := sourceMIME
	if strings.HasPrefix(sourceMIME, "image/") {
		downloadMIME = "application/octet-stream"
	}
	for _, tc := range []struct {
		rangeHeader, contentRange string
		status                    int
		body                      []byte
	}{
		{"bytes=1-4", fmt.Sprintf("bytes 1-4/%d", len(want)), http.StatusPartialContent, want[1:5]},
		{"bytes=" + strconv.Itoa(len(want)) + "-", fmt.Sprintf("bytes */%d", len(want)), http.StatusRequestedRangeNotSatisfiable, nil},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", tc.rangeHeader)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != tc.status || resp.Header.Get("Content-Range") != tc.contentRange ||
			resp.Header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("range %q returned status %d with headers %v, read error %v", tc.rangeHeader, resp.StatusCode, resp.Header, err)
		}
		if tc.status == http.StatusPartialContent {
			disposition, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
			gotMIME, _, mimeErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
			if err != nil || mimeErr != nil || gotMIME != downloadMIME ||
				disposition != "attachment" || params["filename"] != name || !bytes.Equal(body, tc.body) {
				t.Fatalf("wrong ranged attachment for %q: type %q, params %v, error %v", name, disposition, params, err)
			}
		}
	}
}

func matrixSearch(t *testing.T, web *process, browser *http.Client, session *mcp.ClientSession, format, term, id string, want bool) {
	t.Helper()
	var list struct {
		Items []struct{ ID string }
		Total int
	}
	callTool(t, session, "list_artifacts", map[string]any{"format": format, "query": term}, &list)
	wantTotal := 0
	if want {
		wantTotal = 1
	}
	if list.Total != wantTotal || len(list.Items) != wantTotal || (want && list.Items[0].ID != id) {
		t.Fatalf("%s search %q returned %+v, want %d match for %q", format, term, list, wantTotal, id)
	}
	query := url.Values{"type": {format}, "q": {term}}
	var found libraryResult
	body := readAPI(t, browser, web.base+"/t/studio"+api+"/library?"+query.Encode(), &found)
	if included := slices.ContainsFunc(found.Items, func(item libraryItem) bool { return item.ID == id }); id != "" && included != want {
		t.Fatalf("filtered library search %q returned the wrong inclusion for %s", term, format)
	}
	// Query terms can be echoed by the library. Search on metadata to
	// separately detect any payload that leaked into result snippets.
	if term != matrixPayload && strings.Contains(body, matrixPayload) {
		t.Fatal("library search included the private payload")
	}
}
