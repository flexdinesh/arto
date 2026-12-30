package posts_test

import (
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestJSONMetadataSearchAcrossEngines(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, teamOptions(), func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		author := env.Owner(t, "author", "Author")
		reader := env.Owner(t, "reader", "Reader")
		a, member := env.Actor(author.ID), env.Actor(reader.ID)
		env.Persona(t, author.ID, "writer", "JSONOperator")
		source := `{"payloadkeymarker":"jsonpayloadfirst","integer":9007199254740993}`
		commit, err := env.Posts.CreateArtifactFile(ctx, posts.CreateInput{
			Actor: a, Persona: "writer", Format: posts.FormatJSON, Visibility: posts.VisibilityTeam,
			Title: "OriginalJSONTitle", Summary: "JSONSummaryToken",
		}, posts.FileSource{Name: "initialfilename.json", Text: &source}, posts.ValidateJSON)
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
				if hit.ID != commit.ID || hit.Snippet != "" || hit.Format != posts.FormatJSON || hit.File == nil ||
					hit.BodyMarkdown != "" || hit.BodyText != "" || hit.BodyHTML != "" || hit.File.JSONRoot == "" {
					t.Fatalf("JSON hit exposed content or missed metadata: %+v", hit)
				}
			}
		}
		search(member, "jsonpayloadfirst", 0)
		search(member, "payloadkeymarker", 0)
		search(member, "9007199254740993", 0)
		search(member, "initialfilename", 1)
		search(member, "JSONSummaryToken", 1)
		search(member, "JSONOperator", 1)
		search(posts.Actor{UserID: reader.ID, TeamID: "other"}, "initialfilename", 0)
		stats, err := env.Posts.Stats(ctx, member, posts.ScopeTeam)
		if err != nil || stats.JSON != 1 || stats.TXT != 0 || stats.Log != 0 {
			t.Fatalf("JSON format count: %+v, %v", stats, err)
		}
		for format, want := range map[string]int{"json": 1, "txt": 0} {
			page, err := env.Posts.ListMetadata(ctx, posts.AdminQuery{Actor: member, Scope: posts.ScopeTeam, Format: format, Q: "initialfilename"})
			if err != nil || len(page.Posts) != want || page.Total != want {
				t.Fatalf("format %q: %+v, %v", format, page, err)
			}
		}
		title := "RenamedJSONTitle"
		p, err := env.Posts.Update(ctx, posts.UpdateInput{Actor: a, ID: commit.ID, Title: &title, ExpectedVersion: 1})
		if err != nil || p.Version != 2 || p.File.SHA256 != commit.Validation.SHA256 {
			t.Fatalf("rename preserved source: %+v, %v", p.File, err)
		}
		search(member, "OriginalJSONTitle", 0)
		search(member, "RenamedJSONTitle", 1)
		replacement := `["jsonpayloadsecond",-0]`
		_, err = env.Posts.UpdateArtifactFile(ctx, posts.UpdateInput{
			Actor: a, ID: commit.ID, ExpectedVersion: 2,
		}, posts.FormatJSON, &posts.FileSource{Name: "replacementfilename.json", Text: &replacement}, posts.ValidateJSON)
		if err != nil {
			t.Fatal(err)
		}
		search(member, "initialfilename", 0)
		search(member, "replacementfilename", 1)
		search(member, "jsonpayloadsecond", 0)
		if err := env.Posts.Delete(ctx, a, commit.ID); err != nil {
			t.Fatal(err)
		}
		search(member, "replacementfilename", 0)
	})
}
