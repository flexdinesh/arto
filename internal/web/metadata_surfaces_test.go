package web_test

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func TestArtifactMetadataSurfaces(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	title := "Déploiement 東京 الإصدار"
	summary := "A summary supplied by the agent."
	p := f.create(t, posts.CreateInput{
		Title: title, Summary: summary, BodyMarkdown: "Unique search marker.",
		Visibility: posts.VisibilityLink, CoverImageURL: "http://covers.example/cover.jpg",
	})
	f.cookies = map[string]*http.Cookie{}
	r := f.get(t, postPath(p)+"?panel=details")
	wantStatus(t, r, http.StatusOK)
	wantContains(t, r.body, "<title>"+title, "/og/p/"+p.ID+".png")
	if got := strings.Count(mainOf(r.body), summary); got != 1 {
		t.Errorf("visible summary occurs %d times, want once", got)
	}
	wantContains(t, mainOf(r.body), "3 words")
	wantNotContains(t, mainOf(r.body), "Copy artifact ID", "/revisions/", `/visibility"`)
}

func TestLegacyDisplayTitleAcrossSurfaces(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	p := f.create(t, posts.CreateInput{Title: "Original title", BodyMarkdown: "A searchable phrase."})
	summary := "Café & context"
	if _, err := f.env.DB.Write.ExecContext(t.Context(), "UPDATE posts SET title = '', summary = $1 WHERE id = $2", summary, p.ID); err != nil {
		t.Fatal(err)
	}
	escaped := html.EscapeString(summary)
	wantContains(t, f.get(t, postPath(p)).body, "<title>"+escaped)
	r := f.get(t, "/_/api/v1/search?q="+url.QueryEscape("searchable"))
	if strings.Count(r.body, `"Café \u0026 context"`) != 1 {
		t.Fatalf("search must show a title derived from summary once: %s", r.body)
	}
}
