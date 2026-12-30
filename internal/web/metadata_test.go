package web_test

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func editAPI(p posts.Post) string { return "/_/api/v1/artifacts/" + p.ID + "/metadata" }

func metadataForm(p posts.Post) url.Values {
	return url.Values{
		"expected_version": {strconv.Itoa(p.Version)},
		"title":            {p.Title}, "summary": {p.Summary}, "slug": {p.Slug},
		"cover_image_url": {p.CoverImageURL}, "canonical_url": {p.CanonicalURL},
	}
}

func TestMetadataLinksAndPreviewFallback(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	p := f.create(t, posts.CreateInput{
		Title: "Zulu", Summary: "Oldsummary", Slug: "custom",
		BodyMarkdown: "# Authored heading\n\nSome distinct prose.", Visibility: posts.VisibilityLink,
		CoverImageURL: "https://covers.example/hero.png", CanonicalURL: "https://source.example/original",
	})
	f.tick()
	form := metadataForm(p)
	form.Set("title", "Alpha")
	for _, field := range []string{"summary", "cover_image_url", "canonical_url", "slug"} {
		form.Set(field, "")
	}
	wantStatus(t, f.post(t, editAPI(p), form), http.StatusOK)
	cur, err := f.posts.Get(t.Context(), f.env.Actor(f.admin.ID), p.ID)
	if err != nil || cur.Slug != "alpha" || cur.Version != 2 || !cur.UpdatedAt.After(p.UpdatedAt) ||
		cur.Summary != "" || cur.CoverImageURL != "" || cur.CanonicalURL != "" || !cur.PublishedAt.Equal(p.PublishedAt) {
		t.Fatalf("cleared metadata: %+v, %v", cur, err)
	}
	wantContains(t, f.get(t, "/_/api/v1/search?q=Alpha").body, postPath(cur))
	wantNotContains(t, f.get(t, "/_/api/v1/search?q=Oldsummary").body, postPath(cur))
	for _, old := range []string{postPath(p), "/p/" + p.ID, "/p/" + p.ID + "/" + p.Slug} {
		r := f.get(t, old)
		wantStatus(t, r, http.StatusMovedPermanently)
		if got := r.Header().Get("Location"); got != postPath(cur) {
			t.Errorf("old link %q redirected to %q", old, got)
		}
	}
	f.cookies = map[string]*http.Cookie{}
	public := f.get(t, postPath(cur)+"?panel=details")
	wantStatus(t, public, http.StatusOK)
	wantContains(t, public.body, `property="og:title" content="Alpha"`, "Page · 5 words", "/og/p/"+p.ID+".png?v=")
	wantNotContains(t, public.body, "Edit metadata", "Oldsummary", "https://covers.example/hero.png", "https://source.example/original")
	wantStatus(t, f.get(t, "/p/"+p.ID+"/metadata/edit"), http.StatusSeeOther)
	wantStatus(t, f.post(t, editAPI(p), form), http.StatusUnauthorized)
}

func TestLegacyUntitledMetadata(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	p := f.create(t, posts.CreateInput{Title: "Legacy seed", BodyMarkdown: "Fallback words.", Slug: "old-address"})
	if _, err := f.env.DB.Write.ExecContext(t.Context(), "UPDATE posts SET title = '' WHERE id = $1", p.ID); err != nil {
		t.Fatal(err)
	}
	p.Title = ""
	form := metadataForm(p)
	form.Set("summary", "Only a summary")
	wantStatus(t, f.post(t, editAPI(p), form), http.StatusOK)
	cur, err := f.posts.Get(t.Context(), f.env.Actor(f.admin.ID), p.ID)
	if err != nil || cur.Version != 2 || cur.Title != "" || cur.Summary != "Only a summary" || cur.Slug != p.Slug {
		t.Fatalf("legacy edit: %+v, %v", cur, err)
	}
	form = metadataForm(cur)
	form.Set("title", "A name")
	wantStatus(t, f.post(t, editAPI(p), form), http.StatusOK)
	cur, err = f.posts.Get(t.Context(), f.env.Actor(f.admin.ID), p.ID)
	if err != nil || cur.Version != 3 || cur.Title != "A name" || cur.Slug != p.Slug {
		t.Fatalf("legacy rename: %+v, %v", cur, err)
	}
}
