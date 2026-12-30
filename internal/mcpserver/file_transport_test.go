package mcpserver_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/mcpserver"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestTXTOverHTTP(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{Teams: true}, func(t *testing.T, kit *testkit.Env) {
		env := newEnv(t, kit, mcpserver.Options{Teams: kit.Identity})
		author := env.user(t, "alice", "notes")
		reader := env.user(t, "reader")
		// Preserve BOM and mixed line endings. Split the final rune across
		// the chunk boundary so validation and reconstruction span requests.
		original := "\ufeff" + strings.Repeat("x", posts.FileChunkBytes-4) + "🔎\r\n\rLast line"
		size := int64(len(original))
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(original)))
		progress := ok[posts.UploadProgress](t, author, "begin_artifact_upload", agentops.BeginArtifactUploadInput{
			Format: "txt", SizeBytes: &size, SHA256: hash,
		})
		if progress.ChunkBytes != posts.FileChunkBytes || progress.NextOffset != 0 || progress.ID == "" {
			t.Fatalf("invalid begin progress: %+v", progress)
		}
		offset := int64(0)
		for offset < size {
			next := min(offset+int64(progress.ChunkBytes), size)
			part := base64.StdEncoding.EncodeToString([]byte(original[offset:next]))
			put := agentops.PutArtifactChunkInput{UploadID: progress.ID, Offset: offset, DataBase64: part}
			if got := ok[posts.UploadProgress](t, author, "put_artifact_chunk", put); got.NextOffset != next {
				t.Fatalf("confirmed offset = %d, want %d", got.NextOffset, next)
			}
			offset = next
		}

		source := &posts.FileSource{Name: "Report.txt", UploadID: &progress.ID}
		check := ok[agentops.CheckPostResult](t, author, "check_artifact", agentops.CheckPostInput{Format: "txt", File: source})
		if !check.Valid || check.Title != "Report.txt" || check.FileValidation == nil ||
			check.FileValidation.ByteCount != size || check.FileValidation.SHA256 != hash ||
			check.FileValidation.Stats.Lines == nil || *check.FileValidation.Stats.Lines != 3 {
			t.Fatalf("check returned incorrect file facts: %+v", check)
		}
		if l := ok[agentops.ListPostsResult](t, author, "list_artifacts", agentops.ListPostsInput{Format: "txt"}); l.Total != 0 {
			t.Fatal("check created a permanent artifact")
		}
		input := agentops.CreatePostInput{Format: "txt", Persona: "notes", Visibility: "team", File: source}
		saved := ok[agentops.PostSummary](t, author, "create_artifact", input)
		if saved.Version != 1 || !reflect.DeepEqual(saved.FileValidation, check.FileValidation) ||
			saved.File == nil || saved.File.SHA256 != hash || saved.File.SizeBytes != size {
			t.Fatalf("commit facts differed from check: %+v", saved)
		}
		metadata := reader.call(t, "get_artifact", agentops.GetPostInput{ID: saved.ID})
		get := decode[agentops.PostResult](t, "get_artifact", metadata)
		raw, err := json.Marshal(metadata.StructuredContent)
		if err != nil || strings.Contains(string(raw), "body_markdown") || strings.Contains(text(metadata), "Last line") ||
			get.Mine || get.File == nil || get.File.Name != "Report.txt" {
			t.Fatalf("unexpected TXT get result: %s (%v)", raw, err)
		}
		var reconstructed strings.Builder
		for offset = 0; offset < size; {
			chunk := ok[posts.FileRange](t, reader, "read_artifact_file", agentops.ReadArtifactFileInput{
				ID: saved.ID, Version: saved.Version, Offset: offset, Limit: posts.FileChunkBytes,
			})
			decoded, err := base64.StdEncoding.DecodeString(chunk.DataBase64)
			if err != nil || chunk.Offset != offset || chunk.NextOffset != offset+int64(len(decoded)) ||
				len(decoded) == 0 || chunk.SHA256 != hash || chunk.EOF != (chunk.NextOffset == size) {
				t.Fatalf("invalid range at byte %d: %v", offset, err)
			}
			reconstructed.Write(decoded)
			offset = chunk.NextOffset
		}
		if reconstructed.String() != original {
			t.Fatal("download differed from the upload")
		}
		rejected := "\x00"
		mustContain(t, fails(t, author, "update_artifact", agentops.UpdatePostInput{
			ID: saved.ID, ExpectedVersion: saved.Version, File: &posts.FileSource{Text: &rejected},
		}), "nul_byte", "byte 0")
		unchanged := ok[agentops.PostResult](t, author, "get_artifact", agentops.GetPostInput{ID: saved.ID})
		if unchanged.Version != saved.Version {
			t.Fatal("invalid replacement modified the artifact")
		}
		empty := ""
		updated := ok[agentops.PostSummary](t, author, "update_artifact", agentops.UpdatePostInput{
			ID: saved.ID, ExpectedVersion: saved.Version, File: &posts.FileSource{Text: &empty},
		})
		if updated.Version != 2 || updated.Title != saved.Title || updated.FileValidation == nil ||
			updated.FileValidation.ByteCount != 0 || updated.FileValidation.FindingCount != 1 {
			t.Fatalf("empty replacement result: %+v", updated)
		}
		mustContain(t, fails(t, reader, "read_artifact_file", agentops.ReadArtifactFileInput{
			ID: saved.ID, Version: saved.Version, Limit: 1,
		}), "version_conflict")
		zero := ok[posts.FileRange](t, reader, "read_artifact_file", agentops.ReadArtifactFileInput{
			ID: saved.ID, Version: updated.Version, Limit: 1,
		})
		if !zero.EOF || zero.TotalBytes != 0 || zero.DataBase64 != "" {
			t.Fatal("zero-byte file did not return EOF at offset zero")
		}
		replay := ok[agentops.PostSummary](t, author, "create_artifact", input)
		if !reflect.DeepEqual(replay, saved) {
			t.Fatal("staged replay did not return the original metadata and receipt")
		}
		private := "private"
		ok[agentops.PostSummary](t, author, "update_artifact", agentops.UpdatePostInput{
			ID: saved.ID, ExpectedVersion: updated.Version, Visibility: &private,
		})
		mustContain(t, fails(t, reader, "read_artifact_file", agentops.ReadArtifactFileInput{
			ID: saved.ID, Version: updated.Version, Limit: 1,
		}), "not_found")
	})
}

func TestTXTToolInputRecovery(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		tooLarge := int64(posts.MaxTextFileBytes) + 1
		mustContain(t, fails(t, f, "begin_artifact_upload", agentops.BeginArtifactUploadInput{Format: "txt", SizeBytes: &tooLarge}), "size_bytes")
		for _, tc := range []struct{ arg, code string }{
			{`{"format":"txt","title":"Test","file":{"text":"\ud800"}}`, "invalid_json"},
			{`{"format":"txt","title":"Test","file":{"data_base64":"/w=="}}`, "invalid_utf8"},
			{`{"format":"txt","title":"Test","file":{"name":"../a.txt","text":""}}`, "unsafe_name"},
			{`{"format":"txt","title":"Test","file":{"name":"a.csv","text":""}}`, "extension_mismatch"},
			{`{"format":"txt","title":"Test","file":{"text":""},"body_markdown":""}`, "file_source"},
			{`{"format":"txt","title":"Test","file":{"text":{"key":"sample-payload"}}}`, "invalid_arguments"},
			{`{"format":"txt","title":"Test","file":{"text":"","path":"sample-payload"}}`, "invalid_arguments"},
		} {
			res := f.call(t, "check_artifact", json.RawMessage(tc.arg))
			r, err := json.Marshal(res.StructuredContent)
			if err != nil || !res.IsError || !strings.Contains(string(r), tc.code) ||
				strings.Contains(text(res), "sample-payload") || strings.Contains(string(r), "sample-payload") {
				t.Errorf("want safe %s diagnostic, got %s (%v)", tc.code, r, err)
			}
		}
		size := int64(3)
		up := ok[posts.UploadProgress](t, f, "begin_artifact_upload", agentops.BeginArtifactUploadInput{
			Format: "txt", SizeBytes: &size, SHA256: strings.Repeat("0", 64),
		})
		part := agentops.PutArtifactChunkInput{UploadID: up.ID, Offset: posts.FileChunkBytes, DataBase64: "YWJj"}
		res := f.call(t, "put_artifact_chunk", part)
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil || !res.IsError || !strings.Contains(string(raw), `"next_offset":0`) {
			t.Fatalf("missing resume offset in error: %s (%v)", raw, err)
		}
		part.Offset = 0
		ok[posts.UploadProgress](t, f, "put_artifact_chunk", part)
		mustContain(t, fails(t, f, "check_artifact", agentops.CheckPostInput{
			Title: "Digest test", Format: "txt", File: &agentops.FileSource{UploadID: &up.ID},
		}), "digest_mismatch")
		ok[map[string]bool](t, f, "abort_artifact_upload", agentops.AbortArtifactUploadInput{UploadID: up.ID})
		mustContain(t, fails(t, f, "put_artifact_chunk", part), "upload_aborted")
	})
}
