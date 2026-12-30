package web_test

import (
	"net/http"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

const designSource = `<!doctype html><html><head><title>Huts</title></head><body><header>Shared</header>
<main data-screen="Find" data-option="A: List">list-view</main><main data-screen="Find" data-option="B: Map">map-view</main>
<main data-screen="Booked">booked-view</main></body></html>`

func TestDesignDocumentAccess(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	private := f.create(t, posts.CreateInput{Title: "Private", Format: posts.FormatDesign, ArtifactHTML: designSource})
	path := "/_/artifacts/" + private.ID + "?screen=find&option=b"
	r := f.get(t, path)
	r.wantStatus(t, http.StatusOK)
	r.wantContains(t, "Shared", "map-view")
	r.wantNotContains(t, "list-view", "booked-view")
	f.getAs(t, &f.bob, path).wantStatus(t, http.StatusNotFound)
	f.getAs(t, nil, path).wantStatus(t, http.StatusSeeOther)

	shared := f.create(t, posts.CreateInput{Title: "Shared", Format: posts.FormatDesign, ArtifactHTML: designSource, Visibility: posts.VisibilityLink})
	r = f.getAs(t, nil, postPath(shared)+"?screen=booked")
	r.wantStatus(t, http.StatusOK)
	// The page frames the chosen screen and never holds the authored document.
	r.wantContains(t, `sandbox="allow-scripts"`, "screen=booked", `screen=booked" aria-current="page"`)
	r.wantNotContains(t, "booked-view", "list-view")
	r = f.getAs(t, nil, "/_/artifacts/"+shared.ID+"?screen=booked")
	r.wantStatus(t, http.StatusOK)
	r.wantContains(t, "booked-view")
	r.wantNotContains(t, "list-view", "map-view")
}
