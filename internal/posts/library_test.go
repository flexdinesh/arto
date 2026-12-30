package posts_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/posts"
)

// The library filters by format and counts the owner's posts by status,
// visibility and format; another user's posts never count or match.
func TestAdminListFormatAndStats(t *testing.T) {
	runDeployed(t, checkAdminListFormatAndStats)
}

func checkAdminListFormatAndStats(t *testing.T, f fixture) {
	ctx := context.Background()
	richPage := f.create(t, posts.CreateInput{Title: "Page", Visibility: posts.VisibilityLink})
	f.clock.Advance(time.Minute)
	slides := f.create(t, posts.CreateInput{Title: "Deck", Format: posts.FormatSlides, BodyMarkdown: "# One\n\n---\n\n# Two", Status: posts.StatusDraft, Visibility: posts.VisibilityPrivate})
	f.clock.Advance(time.Minute)
	html := f.create(t, posts.CreateInput{Title: "Toy", Format: posts.FormatHTML, ArtifactHTML: artifactSource, BodyMarkdown: "How it works.", Visibility: posts.VisibilityPrivate})
	f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Title: "Theirs", Format: posts.FormatHTML, ArtifactHTML: artifactSource, Visibility: posts.VisibilityPrivate})

	for format, want := range map[string][]string{
		"":       {html.ID, slides.ID, richPage.ID},
		"page":   {richPage.ID},
		"slides": {slides.ID},
		"html":   {html.ID},
	} {
		page, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Format: format})
		if err != nil {
			t.Fatalf("format %q: %v", format, err)
		}
		if got := postIDs(page.Posts); !slices.Equal(got, want) || page.Total != len(want) {
			t.Errorf("format %q: got %v total %d, want %v", format, got, page.Total, want)
		}
	}
	_, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Format: "video"})
	assertValidation(t, err, "format")

	st, err := f.svc.Stats(ctx, f.act(f.owner), posts.ScopeMine)
	if err != nil {
		t.Fatal(err)
	}
	want := posts.Stats{Posts: 3, Published: 2, Drafts: 1, Link: 1, Private: 2, Pages: 1, Slides: 1, HTML: 1, Personas: 1, LastPostAt: st.LastPostAt}
	if st != want {
		t.Errorf("stats = %+v, want %+v", st, want)
	}
	other, err := f.svc.Stats(ctx, f.act(f.other), posts.ScopeMine)
	if err != nil || other.Posts != 1 || other.HTML != 1 || other.Pages != 0 || other.Private != 1 {
		t.Errorf("other's stats = %+v %v", other, err)
	}
}
