package agentops_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestArtifactMetadataContract(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, kit *testkit.Env) {
		author := kit.Owner(t, "author", "Author")
		reader := kit.Owner(t, "reader", "Reader")
		kit.Persona(t, author.ID, "writer", "Writer")
		ops := agentops.New(agentops.Options{Posts: kit.Posts, Media: kit.Media, Links: agentops.HostedLinks("https://arto.example"), TeamOf: teamOf})
		caller := agentops.Caller{UserID: author.ID, TeamID: kit.Team(), Via: "cli"}
		teammate := agentops.Caller{UserID: reader.ID, TeamID: kit.Team(), Via: "oauth"}
		ctx := t.Context()
		html := "<html><head><!-- <title>Ignored</title> --><title>Café &amp; tea</title></head><body>payloadonly</body></html>"
		cases := []struct {
			format, body, html, filename, title, replacement string
			origin                                           posts.TitleOrigin
			metric                                           posts.Metric
			indexed, replacementTerm, excluded               string
		}{
			{"page", "# Page heading\n\npageinitial", "", "fallback.md", "Page heading", "# New page\n\npagerevised", posts.TitleHeading, posts.Metric{Kind: "words", Value: 3}, "pageinitial", "pagerevised", ""},
			{"markdown", "# Markdown heading\n\nmdinitial", "", "fallback.md", "Markdown heading", "# New heading\n\nmdrevised", posts.TitleHeading, posts.Metric{Kind: "words", Value: 3}, "mdinitial", "mdrevised", ""},
			{"mermaid", "flowchart TD\r\n A[flowinitial] --> B\n\n", "", "flow.mmd", "flow.mmd", "flowchart TD\n A[flowrevised] --> B", posts.TitleFilename, posts.Metric{Kind: "lines", Value: 2}, "flowinitial", "flowrevised", "flowchart"},
			{"slides", "---\n\n# Deck heading\n\nslideinitial\n\n---\n\nSecond slide", "", "fallback.md", "Deck heading", "# New deck\n\nsliderevised", posts.TitleHeading, posts.Metric{Kind: "slides", Value: 2}, "slideinitial", "sliderevised", ""},
			{"html", "# Explanation\n\nhtmlinitial", html, "fallback.html", "Café & tea", "htmlrevised", posts.TitleHTML, posts.Metric{Kind: "source_bytes", Value: len(html)}, "htmlinitial", "htmlrevised", "payloadonly"},
		}
		for _, tc := range cases {
			t.Run(tc.format, func(t *testing.T) {
				check, err := ops.CheckPost(ctx, caller, agentops.CheckPostInput{Format: tc.format, Filename: tc.filename, BodyMarkdown: tc.body, ArtifactHTML: tc.html})
				if err != nil || !check.Valid || check.Title != tc.title || check.Validation.TitleOrigin != tc.origin ||
					check.Validation.ID != "" || check.Validation.Version != 0 || check.Validation.Metric == nil || *check.Validation.Metric != tc.metric {
					t.Fatalf("check: %+v, %v", check, err)
				}
				created, err := ops.CreatePost(ctx, caller, agentops.CreatePostInput{
					Persona: "writer", Format: tc.format, Filename: tc.filename, BodyMarkdown: tc.body, ArtifactHTML: tc.html,
					Visibility: "team", Summary: "  Optional summary  ", CoverImageURL: "https://arto.example/cover.png", CanonicalURL: "https://arto.example/original",
				})
				if err != nil || created.Validation.ID != created.ID || created.Validation.Version != 1 ||
					created.Validation.TitleOrigin != tc.origin || created.Title != tc.title || created.DisplayTitle != tc.title ||
					created.Summary != "Optional summary" || created.Metric == nil || *created.Metric != tc.metric {
					t.Fatalf("create: %+v, %v", created, err)
				}
				get := func(c agentops.Caller) agentops.PostResult {
					t.Helper()
					got, err := ops.GetPost(ctx, c, agentops.GetPostInput{ID: created.ID})
					if err != nil {
						t.Fatal(err)
					}
					return got
				}
				find := func(query string, count int) {
					t.Helper()
					listed, err := ops.ListPosts(ctx, teammate, agentops.ListPostsInput{Query: query, Format: tc.format, Status: "published", Visibility: "team"})
					if err != nil || len(listed.Items) != count || listed.Total != count {
						t.Fatalf("list %q: %+v, %v", query, listed, err)
					}
					if count == 1 {
						item := listed.Items[0]
						current := get(teammate)
						if item.Mine || item.Author != "Author" || item.ID != created.ID || item.Title != current.Title ||
							item.DisplayTitle != current.DisplayTitle || item.Persona.Handle != "writer" || item.Metric == nil ||
							current.Metric == nil || *item.Metric != *current.Metric {
							t.Fatalf("list and get disagree: %+v, %+v", item, current)
						}
					}
				}
				find(tc.indexed, 1)
				if tc.excluded != "" {
					find(tc.excluded, 0)
				}
				got := get(caller)
				if !got.Mine || got.BodyMarkdown != tc.body || got.ArtifactHTML != tc.html || got.UpdatedAt != got.CreatedAt ||
					got.PublishedAt == "" || got.CoverImageURL != created.CoverImageURL || got.CanonicalURL != created.CanonicalURL {
					t.Fatalf("get: %+v", got)
				}
				update := func(in agentops.UpdatePostInput, state posts.SourceState) agentops.PostSummary {
					t.Helper()
					in.ID = created.ID
					got, err := ops.UpdatePost(ctx, caller, in)
					if err != nil || got.Validation.Source != state || got.Validation.ID != created.ID ||
						got.Validation.Version != got.Version || got.PublishedAt != created.PublishedAt {
						t.Fatalf("update: %+v, %v", got, err)
					}
					return got
				}
				changed := update(agentops.UpdatePostInput{BodyMarkdown: &tc.replacement, ExpectedVersion: 1}, posts.SourceChecked)
				if !slices.Contains(changed.Validation.VerifiedFields, "body_markdown") ||
					slices.Contains(changed.Validation.VerifiedFields, "artifact_html") {
					t.Fatalf("body replacement receipt: %+v", changed.Validation)
				}
				if changed.Title != created.Title || changed.Slug != created.Slug {
					t.Fatalf("replacement renamed artifact: %+v", changed)
				}
				find(tc.indexed, 0)
				find(tc.replacementTerm, 1)
				update(agentops.UpdatePostInput{BodyMarkdown: &tc.replacement, ExpectedVersion: 2}, posts.SourceUnchanged)
				empty, renamed := "", "Hummingbird"
				meta := update(agentops.UpdatePostInput{Title: &renamed, Summary: &empty, CoverImageURL: &empty, CanonicalURL: &empty, Slug: &empty, ExpectedVersion: 3}, posts.SourceMetadataOnly)
				if meta.Summary != "" || meta.CoverImageURL != "" || meta.CanonicalURL != "" || meta.Title != renamed || meta.Slug != "hummingbird" {
					t.Fatalf("metadata edit: %+v", meta)
				}
				find("hummingbird", 1)
				_, err = ops.UpdatePost(ctx, caller, agentops.UpdatePostInput{ID: created.ID, ExpectedVersion: 3, Title: &empty})
				requireError(t, err, "version conflict")
				_, err = ops.UpdatePost(ctx, caller, agentops.UpdatePostInput{ID: created.ID, ExpectedVersion: 4, Title: &empty})
				requireError(t, err, "invalid title")
				if read := get(caller); read.Version != 4 || read.BodyMarkdown != tc.replacement {
					t.Fatalf("failed edit changed artifact: %+v", read)
				}
				if err := kit.Posts.Delete(ctx, kit.Actor(author.ID), created.ID); err != nil {
					t.Fatal(err)
				}
				find(tc.replacementTerm, 0)
			})
		}
	})
}

func TestTitleValidationAndLegacyBlanks(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, kit *testkit.Env) {
		ctx := t.Context()
		owner := kit.Owner(t, "writer", "Writer")
		kit.Persona(t, owner.ID, "writer", "Writer")
		caller := agentops.Caller{UserID: owner.ID, TeamID: kit.Team(), Via: "stdio"}
		ops := agentops.New(agentops.Options{Posts: kit.Posts, Media: kit.Media, Local: true, Links: agentops.LocalLinks("arto")})
		long := strings.Repeat("界", 201)
		for _, tc := range []struct{ format, body, html, filename, field string }{
			{"page", "some prose", "", "", "title"},
			{"markdown", "# " + long, "", "valid.md", "title"},
			{"mermaid", "flowchart TD\n A --> B", "", "../private-name.mmd", "filename"},
			{"html", "# Explanation heading", "<html><head><script>\"<title>Fake</title>\"</script></head><body><title>Also ignored</title></body></html>", "", "title"},
		} {
			out, err := ops.CheckPost(ctx, caller, agentops.CheckPostInput{Format: tc.format, BodyMarkdown: tc.body, ArtifactHTML: tc.html, Filename: tc.filename})
			if err != nil || out.Valid || len(out.Errors) != 1 || out.Errors[0].Rule != tc.field || out.Title != "" ||
				strings.Contains(out.Errors[0].Message, "private-name") || strings.Contains(out.Errors[0].Message, long) {
				t.Fatalf("check %+v: %+v, %v", tc, out, err)
			}
			_, err = ops.CreatePost(ctx, caller, agentops.CreatePostInput{Persona: "writer", Format: tc.format, BodyMarkdown: tc.body, ArtifactHTML: tc.html, Filename: tc.filename})
			requireError(t, err, "invalid "+tc.field)
		}
		unsafeComponent := "```arto-svg\n" +
			"{\"version\":1,\"title\":\"Panel\",\"fallback_markdown\":\"Explanation\",\"svg\":\"<svg width='10' height='10'><rect fill='url(https://example.com/private-value)'/></svg>\"}" +
			"\n```"
		content, err := ops.CheckPost(ctx, caller, agentops.CheckPostInput{Title: "SVG", BodyMarkdown: unsafeComponent})
		if err != nil || content.Valid || len(content.Errors) != 1 ||
			strings.Contains(content.Errors[0].Message, "private-value") {
			t.Fatalf("component check: %+v, %v", content, err)
		}

		listed, err := ops.ListPosts(ctx, caller, agentops.ListPostsInput{})
		if err != nil || listed.Total != 0 {
			t.Fatalf("rejected create wrote: %+v, %v", listed, err)
		}
		title := strings.Repeat("界", 200)
		saved, err := ops.CreatePost(ctx, caller, agentops.CreatePostInput{
			Persona: "writer", Format: "markdown", Title: " \t" + title + " \n", BodyMarkdown: "# " + long,
		})
		if err != nil || saved.Title != title || saved.Validation.TitleOrigin != posts.TitleExplicit {
			t.Fatalf("explicit override: %+v, %v", saved, err)
		}
		legacy := kit.Post(t, posts.CreateInput{Actor: kit.Actor(owner.ID), Persona: "writer", Format: posts.FormatMarkdown, BodyMarkdown: "```text\nprogram output\n```"})
		if _, err := kit.DB.Write.ExecContext(ctx, "UPDATE posts SET title = '' WHERE id = $1", legacy.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := kit.DB.Write.ExecContext(ctx, "UPDATE post_revisions SET title = '' WHERE post_id = $1", legacy.ID); err != nil {
			t.Fatal(err)
		}
		out, err := ops.GetPost(ctx, caller, agentops.GetPostInput{ID: legacy.ID})
		if err != nil || out.Title != "" || out.DisplayTitle != "Untitled Markdown" || out.Version != 1 {
			t.Fatalf("legacy fallback: %+v, %v", out, err)
		}
		body, summary := "# Replacement heading", "  Preserved summary  "
		changed, err := ops.UpdatePost(ctx, caller, agentops.UpdatePostInput{ID: legacy.ID, BodyMarkdown: &body, Summary: &summary})
		if err != nil || changed.Title != "" || changed.DisplayTitle != "Preserved summary" || changed.Version != 2 {
			t.Fatalf("legacy edit: %+v, %v", changed, err)
		}
		rev, err := kit.Posts.Revision(ctx, kit.Actor(owner.ID), legacy.ID, 1)
		if err != nil || rev.Title != "" || rev.BodyMarkdown != legacy.BodyMarkdown {
			t.Fatalf("legacy revision: %+v, %v", rev, err)
		}
	})
}
