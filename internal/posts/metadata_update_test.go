package posts_test

import (
	"errors"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestMetadataUpdateKeepsSourceAndReindexes(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, teamOptions(), func(t *testing.T, env *testkit.Env) {
		h := newHookFixture(t, env)
		ctx := t.Context()
		p, err := h.svc.Create(ctx, posts.CreateInput{
			Actor: h.act, Persona: "alice", Format: posts.FormatMarkdown, BodyMarkdown: "# Heading\n\nSourceword",
			Title: "Oldtitle", Summary: "Oldsummary", Slug: "fixed",
			CoverImageURL: "https://cover.example/old.webp", CanonicalURL: "https://old.example/",
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := h.taken(); len(got) != 1 {
			t.Fatalf("first publish calls = %v", got)
		}
		env.Clock.Advance(2 * time.Minute)
		input := posts.UpdateInput{
			Actor: h.act, ID: p.ID, ExpectedVersion: p.Version, Via: "web", PreserveSlug: true,
			Title: ptr("  Newtitle   文 "), Summary: ptr(" Newsummary "), Slug: ptr(" My Address "),
			CoverImageURL: ptr(" /media/cover.png "), CanonicalURL: ptr(" https://source.example/ "),
		}
		next, err := h.svc.Update(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		if next.Version != 2 || next.Title != "Newtitle 文" || next.Summary != "Newsummary" || next.Slug != "my-address" ||
			next.CoverImageURL != "/media/cover.png" || next.CanonicalURL != "https://source.example/" ||
			!next.UpdatedAt.Equal(env.Clock.Now()) || !next.PublishedAt.Equal(p.PublishedAt) ||
			next.BodyMarkdown != p.BodyMarkdown || next.BodyHTML != p.BodyHTML || next.BodyText != p.BodyText ||
			next.Format != p.Format || next.Status != p.Status || next.Visibility != p.Visibility {
			t.Fatalf("metadata write = %+v", next)
		}
		if got := h.taken(); len(got) != 0 {
			t.Fatalf("metadata published again: %v", got)
		}
		input.ExpectedVersion = next.Version
		env.Clock.Advance(time.Minute)
		unchanged, err := h.svc.Update(ctx, input)
		if err != nil || unchanged.Version != next.Version || !unchanged.UpdatedAt.Equal(next.UpdatedAt) {
			t.Fatalf("normalized no-op = %+v, %v", unchanged, err)
		}
		input.ExpectedVersion = p.Version
		if _, err := h.svc.Update(ctx, input); !errors.Is(err, posts.ErrConflict) {
			t.Fatalf("identical but stale input: %v", err)
		}
		revisions, err := h.svc.Revisions(ctx, h.act, p.ID)
		if err != nil || len(revisions) != 2 {
			t.Fatalf("revisions = %+v, %v", revisions, err)
		}
		for i, want := range []posts.Post{next, p} {
			got := revisions[i]
			if got.Version != want.Version || got.Title != want.Title || got.Summary != want.Summary ||
				!got.MetadataRecorded || got.Slug != want.Slug || got.CoverImageURL != want.CoverImageURL ||
				got.CanonicalURL != want.CanonicalURL || got.BodyMarkdown != want.BodyMarkdown {
				t.Fatalf("revision %d = %+v", want.Version, got)
			}
		}
		for q, count := range map[string]int{"Newtitle": 1, "Newsummary": 1, "Sourceword": 1, "Oldtitle": 0, "Oldsummary": 0} {
			results, err := h.svc.Search(ctx, posts.SearchQuery{Actor: h.act, Q: q})
			if err != nil || len(results.Hits) != count || (count == 1 && results.Hits[0].ID != p.ID) {
				t.Errorf("search for %q: %+v, %v", q, results.Hits, err)
			}
		}
	})
}
