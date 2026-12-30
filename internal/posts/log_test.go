package posts_test

import (
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestLogMetadataSearchAcrossEngines(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, teamOptions(), func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		author := env.Owner(t, "author", "Author")
		reader := env.Owner(t, "reader", "Reader")
		a, member := env.Actor(author.ID), env.Actor(reader.ID)
		env.Persona(t, author.ID, "writer", "SnapshotOperator")
		source := "DEBUG logpayloadfirst\nERROR stop"
		commit, err := env.Posts.CreateArtifactFile(ctx, posts.CreateInput{
			Actor: a, Persona: "writer", Format: posts.FormatLog, Visibility: posts.VisibilityTeam,
			Title: "OriginalLogTitle", Summary: "LogSummaryToken",
		}, posts.FileSource{Name: "initialfilename.log", Text: &source}, posts.ValidateLog)
		if err != nil {
			t.Fatal(err)
		}
		search := func(actor posts.Actor, q string, want int) {
			t.Helper()
			hits, err := env.Posts.Search(ctx, posts.SearchQuery{Actor: actor, Scope: posts.ScopeTeam, Q: q})
			if err != nil || len(hits.Hits) != want {
				t.Fatalf("search %q: %+v, %v", q, hits, err)
			}
			for _, hit := range hits.Hits {
				if hit.ID != commit.ID || hit.Snippet != "" || hit.File == nil || hit.File.LevelCounts["error"] != 1 {
					t.Fatalf("log hit exposed content or missed metadata: %+v", hit)
				}
			}
		}
		search(member, "logpayloadfirst", 0)
		search(member, "initialfilename", 1)
		search(member, "LogSummaryToken", 1)
		search(member, "SnapshotOperator", 1)
		search(posts.Actor{UserID: reader.ID, TeamID: "other"}, "initialfilename", 0)
		stats, err := env.Posts.Stats(ctx, member, posts.ScopeTeam)
		if err != nil || stats.Log != 1 || stats.TXT != 0 {
			t.Fatalf("log format count: %+v, %v", stats, err)
		}
		title := "RenamedLogTitle"
		p, err := env.Posts.Update(ctx, posts.UpdateInput{Actor: a, ID: commit.ID, Title: &title, ExpectedVersion: 1})
		if err != nil || p.Version != 2 || p.File.SHA256 != commit.Validation.SHA256 {
			t.Fatalf("rename preserved source: %+v, %v", p.File, err)
		}
		search(member, "OriginalLogTitle", 0)
		search(member, "RenamedLogTitle", 1)
		replacement := "ERROR logpayloadsecond"
		_, err = env.Posts.UpdateArtifactFile(ctx, posts.UpdateInput{
			Actor: a, ID: commit.ID, ExpectedVersion: 2,
		}, posts.FormatLog, &posts.FileSource{Name: "replacementfilename.log", Text: &replacement}, posts.ValidateLog)
		if err != nil {
			t.Fatal(err)
		}
		search(member, "initialfilename", 0)
		search(member, "replacementfilename", 1)
		search(member, "logpayloadsecond", 0)
		if err := env.Posts.Delete(ctx, a, commit.ID); err != nil {
			t.Fatal(err)
		}
		search(member, "replacementfilename", 0)
		var blocks int
		if err := env.DB.Read.QueryRowContext(ctx, "SELECT count(*) FROM post_file_log_blocks").Scan(&blocks); err != nil || blocks != 0 {
			t.Fatalf("deleted source left %d blocks: %v", blocks, err)
		}
	})
}
