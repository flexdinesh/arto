package agentops_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestAgentFileContract(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		user := env.Owner(t, "writer", "Writer")
		env.Persona(t, user.ID, "writer", "Writer")
		s := agentops.New(agentops.Options{Posts: env.Posts, Media: env.Media, Links: fixtureLinks{}, Local: true})
		cli := agentops.Caller{UserID: user.ID, TeamID: env.Team(), Via: "cli"}
		stdio := cli
		stdio.Via = "stdio"
		var in agentops.CreateArtifactFileInput
		if err := json.Unmarshal([]byte(`{"format":"txt","persona":"writer","file":{"name":"empty.txt","text":""},"body_markdown":""}`), &in); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateArtifactFile(ctx, cli, in, posts.ValidateTXT); err == nil {
			t.Fatal("file create accepted an explicitly present body")
		}
		in.BodyMarkdown = nil
		f, err := s.CreateArtifactFile(ctx, cli, in, posts.ValidateTXT)
		if err != nil || f.Validation == nil || f.Validation.ByteCount != 0 || f.Validation.FindingCount != 1 {
			t.Fatalf("inline empty create: %+v, %v", f, err)
		}
		if _, err := s.BeginArtifactUpload(ctx, cli, agentops.BeginArtifactUploadInput{Format: "txt"}); err == nil {
			t.Fatal("accepted omitted size")
		}
		size := int64(5)
		u, err := s.BeginArtifactUpload(ctx, cli, agentops.BeginArtifactUploadInput{Format: "txt", SizeBytes: &size})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.PutArtifactChunk(ctx, stdio, agentops.PutArtifactChunkInput{UploadID: u.ID, DataBase64: "aGVsbG8="}); err != nil {
			t.Fatal(err)
		}
		in.File = agentops.FileSource{UploadID: &u.ID, Name: "Range.txt"}
		check := agentops.CheckArtifactFileInput{CheckPostInput: agentops.CheckPostInput{Format: "txt"}, File: in.File}
		v, err := s.CheckArtifactFile(ctx, cli, check, posts.ValidateTXT)
		if err != nil || !v.Valid || v.ByteCount != 5 {
			t.Fatalf("check: %+v, %v", v, err)
		}
		committed, err := s.CreateArtifactFile(ctx, stdio, in, posts.ValidateTXT)
		if err != nil || committed.Version != 1 || committed.Validation == nil || committed.Validation.SHA256 != v.SHA256 {
			t.Fatalf("commit: %+v, %v", committed, err)
		}
		replay, err := s.CreateArtifactFile(ctx, cli, in, posts.ValidateTXT)
		if err != nil || replay.ID != committed.ID || replay.Version != 1 {
			t.Fatalf("cross-transport replay: %+v, %v", replay, err)
		}
		if got, err := s.ReadArtifactFile(ctx, cli, agentops.ReadArtifactFileInput{ID: committed.ID, Version: 1, Offset: 1, Limit: 3}); err != nil || got.DataBase64 != "ZWxs" || got.EOF || got.NextOffset != 4 {
			t.Fatalf("read: %+v, %v", got, err)
		}
		if err := s.AbortArtifactUpload(ctx, cli, agentops.AbortArtifactUploadInput{UploadID: u.ID}); !errors.Is(err, posts.ErrUploadConsumed) {
			t.Fatal(err)
		}
		metadata, err := s.GetPost(ctx, cli, agentops.GetPostInput{ID: committed.ID})
		if err != nil || metadata.File == nil || metadata.File.Name != "Range.txt" || metadata.BodyMarkdown != "" {
			t.Fatalf("get did not return file metadata alone: %+v, %v", metadata, err)
		}
		if list, err := s.ListPosts(ctx, cli, agentops.ListPostsInput{Format: "txt"}); err != nil || list.Total != 2 {
			t.Fatalf("TXT list: %+v, %v", list, err)
		}
		if receipt, err := json.Marshal(committed); err != nil || strings.Contains(string(receipt), "hello") ||
			strings.Contains(string(receipt), "data_base64") || strings.Contains(string(receipt), "artifact-files/") {
			t.Fatalf("receipt contained source data: %s, %v", receipt, err)
		}
	})
}
