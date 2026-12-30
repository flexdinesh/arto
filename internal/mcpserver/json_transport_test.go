package mcpserver_test

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/mcpserver"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestJSONArtifactOverTeamHTTP(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{Teams: true}, func(t *testing.T, kit *testkit.Env) {
		env := newEnv(t, kit, mcpserver.Options{Teams: kit.Identity})
		author := env.user(t, "alice", "notes")
		reader := env.user(t, "reader")
		const sensitive = "teamjsonpayloadmarker"
		original := "\ufeff{\r\n\"integer\":9007199254740993,\"payloadkey\":\"" + sensitive + "\"\r\n}"
		source := &posts.FileSource{Name: "team.json", Text: &original}
		checked := ok[agentops.CheckPostResult](t, author, "check_artifact", agentops.CheckPostInput{Format: "json", File: source})
		saved := ok[agentops.PostSummary](t, author, "create_artifact", agentops.CreatePostInput{
			Format: "json", Persona: "notes", Visibility: "team", File: source,
		})
		if !checked.Valid || saved.Version != 1 || saved.File == nil || checked.FileValidation == nil ||
			!reflect.DeepEqual(saved.FileValidation, checked.FileValidation) || saved.FileValidation.Stats.JSONRoot != "object" || saved.File.JSONDepth == nil || *saved.File.JSONDepth != 1 {
			t.Fatalf("JSON check/save did not agree: %+v, %+v", checked, saved)
		}
		assertMetadata := func(tool string, input any) {
			t.Helper()
			result := reader.call(t, tool, input)
			raw, err := json.Marshal(result.StructuredContent)
			if err != nil || result.IsError || !strings.Contains(string(raw), saved.ID) || strings.Contains(string(raw), sensitive) ||
				strings.Contains(text(result), sensitive) || strings.Contains(string(raw), `"body_markdown"`) {
				t.Fatalf("%s did not return team metadata only: %s (%v)", tool, raw, err)
			}
		}
		assertMetadata("get_artifact", agentops.GetPostInput{ID: saved.ID})
		assertMetadata("list_artifacts", agentops.ListPostsInput{Format: "json"})
		invalid := `{"privatekeymarker":1,"\u0070rivatekeymarker":2}`
		bad := author.call(t, "update_artifact", agentops.UpdatePostInput{
			ID: saved.ID, ExpectedVersion: 1, File: &posts.FileSource{Text: &invalid},
		})
		var finding struct {
			Code         string
			Offset       *int64
			Line, Column int
		}
		diagnostics, err := json.Marshal(bad.StructuredContent)
		if err != nil || !bad.IsError || strings.Contains(text(bad), "privatekeymarker") ||
			strings.Contains(string(diagnostics), "privatekeymarker") || json.Unmarshal(diagnostics, &finding) != nil ||
			finding.Code != "json_duplicate_key" || finding.Line != 1 || finding.Column < 1 || finding.Offset == nil {
			t.Fatalf("expected safe position for duplicate key: %s; %v", diagnostics, err)
		}
		list := ok[agentops.ListPostsResult](t, reader, "list_artifacts", agentops.ListPostsInput{Format: "json", Query: sensitive})
		if list.Total != 0 {
			t.Fatal("team search indexed JSON payload")
		}
		read := agentops.ReadArtifactFileInput{ID: saved.ID, Version: 1, Offset: int64(strings.Index(original, sensitive)), Limit: 256}
		rangeResult := ok[posts.FileRange](t, reader, "read_artifact_file", read)
		if !rangeResult.EOF || rangeResult.DataBase64 != base64.StdEncoding.EncodeToString([]byte(original[read.Offset:])) {
			t.Fatalf("unexpected team range: %+v", rangeResult)
		}
		private := "private"
		changed := ok[agentops.PostSummary](t, author, "update_artifact", agentops.UpdatePostInput{
			ID: saved.ID, ExpectedVersion: 1, Visibility: &private,
		})
		read.Version = changed.Version
		mustContain(t, fails(t, reader, "read_artifact_file", read), "not_found")
	})
}
