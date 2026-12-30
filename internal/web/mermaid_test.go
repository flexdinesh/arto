package web_test

import (
	"net/http"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func TestMermaidReader(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	const source = "flowchart LR\r\n  %% <script>note</script>\r\n  A[Order] --> B[Dispatch]\r\n"
	actor := posts.Actor{UserID: f.alice.id, TeamID: f.design.ID}
	p := f.create(t, posts.CreateInput{Actor: actor, Title: "Order routing", Format: posts.FormatMermaid, BodyMarkdown: source, Visibility: posts.VisibilityTeam})
	raw, thumb := "/_/mmd/"+p.ID, "/_/thumbs/"+p.ID+".svg"
	for _, a := range []*account{&f.alice, &f.bob} {
		file := f.getAs(t, a, raw)
		if file.body != source || file.header.Get("Content-Type") != "text/plain; charset=utf-8" || file.header.Get("Content-Disposition") != "attachment; filename=order-routing.mmd" || file.header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("file: %+v", file)
		}
		image := f.getAs(t, a, thumb)
		image.wantStatus(t, 200)
		wantProtectedCardHeaders(t, image.header)
		image.wantContains(t, "<svg ", "Dispatch")
		image.wantNotContains(t, "<div", "note")
		if image.header.Get("Content-Type") != "image/svg+xml" {
			t.Fatal(image.header)
		}
		f.getAs(t, a, "/t/"+f.design.Slug+"/_/api/v1/library?type=mermaid").wantContains(t, thumb)
	}
	f.get(t, "/_/md/"+p.ID).wantStatus(t, 404)
	for _, a := range []*account{nil, &f.dave} {
		f.getAs(t, a, raw).wantStatus(t, 404)
		f.getAs(t, a, thumb).wantStatus(t, 404)
	}
	if _, err := f.svc.SetVisibility(t.Context(), actor, p.ID, posts.VisibilityLink, "web"); err != nil {
		t.Fatal(err)
	}
	f.getAs(t, nil, raw).wantStatus(t, 200)
	page := f.getAs(t, nil, postPath(p))
	page.wantStatus(t, http.StatusOK)
	page.wantContains(t, "ondine-flowchart", "Zoom in", "Fit", "/_/source/"+p.ID)
	page.wantNotContains(t, "<script>note")
	f.getAs(t, nil, postPath(p)+"?view=source").wantContains(t, "Mermaid source", "&lt;script&gt;note")
	f.getAs(t, nil, thumb).wantStatus(t, 404)
	if _, err := f.svc.SetVisibility(t.Context(), actor, p.ID, posts.VisibilityPrivate, "web"); err != nil {
		t.Fatal(err)
	}
	f.getAs(t, nil, raw).wantStatus(t, 404)
	f.getAs(t, &f.bob, raw).wantStatus(t, 404)
	f.getAs(t, &f.bob, thumb).wantStatus(t, 404)
}
