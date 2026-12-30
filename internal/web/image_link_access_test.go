package web_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func TestImageLinkAccessRechecksCurrentAudience(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	ctx := t.Context()
	a := posts.Actor{UserID: f.bob.id, TeamID: f.design.ID}
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="32" height="16"><desc>hiddenmetadatamarker</desc><circle r="3"><animate attributeName="cx" from="3" to="12" dur="2s"/></circle></svg>`
	source := svg
	save := func(status posts.Status, visibility posts.Visibility) posts.FileCommit {
		t.Helper()
		p, err := f.svc.CreateArtifactFile(ctx, posts.CreateInput{
			Actor: a, Persona: "claude-ops", Format: posts.FormatImage, Visibility: visibility, Status: status,
			AltText: "A dot moves across a small canvas",
		}, posts.FileSource{Name: "dots.svg", Text: &source}, posts.ValidateImage)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	routes := func(id string, version int) []string {
		path := "/_/images/" + id + "/" + strconv.Itoa(version)
		return []string{path + "/preview", path + "/thumbnail", path + "/detail", path + "/animation", fileRoute(id, version, false, "original")}
	}
	statusAll := func(u *account, id string, version, status int) {
		t.Helper()
		for _, target := range routes(id, version) {
			request := httptest.NewRequest(http.MethodGet, target, nil)
			request.Header.Set("Range", "bytes=0-10")
			want := status
			if status == http.StatusOK && strings.HasSuffix(target, "/original") {
				want = http.StatusPartialContent
			}
			f.do(t, u, request).wantStatus(t, want)
			f.do(t, u, httptest.NewRequest(http.MethodHead, target, nil)).wantStatus(t, status)
		}
	}
	link := save(posts.StatusPublished, posts.VisibilityLink)
	draft := save(posts.StatusDraft, posts.VisibilityLink)
	team := save(posts.StatusPublished, posts.VisibilityTeam)
	statusAll(nil, link.ID, 1, http.StatusOK)
	statusAll(nil, draft.ID, 1, http.StatusNotFound)
	statusAll(&f.alice, draft.ID, 1, http.StatusNotFound)
	statusAll(&f.dave, team.ID, 1, http.StatusNotFound)
	p, err := f.svc.Get(ctx, a, link.ID)
	if err != nil {
		t.Fatal(err)
	}
	linkPage := f.getAs(t, nil, postPath(p)+"?focus=1")
	linkPage.wantStatus(t, http.StatusOK)
	linkPage.wantContains(t, `name="robots" content="noindex`, "Image")
	wantNotContains(t, linkPage.body, "hiddenmetadatamarker", "<animate")
	preview := f.getAs(t, nil, routes(link.ID, 1)[0])
	preview.wantStatus(t, http.StatusOK)
	wantNotContains(t, preview.body, "hiddenmetadatamarker", "<animate")
	animation := f.getAs(t, nil, routes(link.ID, 1)[3])
	animation.wantStatus(t, http.StatusOK)
	animation.wantContains(t, "<animate")
	wantNotContains(t, animation.body, "hiddenmetadatamarker")
	original := f.getAs(t, nil, routes(link.ID, 1)[4])
	original.wantStatus(t, http.StatusOK)
	if original.body != svg || original.header.Get("Content-Disposition") != "attachment; filename=dots.svg" {
		t.Fatalf("SVG original header %v, size %d", original.header, len(original.body))
	}

	if _, err := f.svc.SetVisibility(ctx, a, link.ID, posts.VisibilityPrivate, "web"); err != nil {
		t.Fatal(err)
	}
	statusAll(nil, link.ID, 1, http.StatusNotFound)
	statusAll(nil, link.ID, 2, http.StatusNotFound)
	if _, err := f.svc.SetVisibility(ctx, a, link.ID, posts.VisibilityLink, "web"); err != nil {
		t.Fatal(err)
	}
	statusAll(nil, link.ID, 1, http.StatusConflict)
	if _, err := f.env.Identity.RemoveTeamMember(ctx, f.alice.id, f.design.ID, f.bob.id, false); err != nil {
		t.Fatal(err)
	}
	statusAll(nil, link.ID, 3, http.StatusOK)
	f.getAs(t, &f.bob, "/_/images/"+link.ID+"/revisions/1/preview").wantStatus(t, http.StatusNotFound)
	if err := f.env.Identity.SetDisabled(ctx, f.adminID, f.bob.id, true); err != nil {
		t.Fatal(err)
	}
	statusAll(nil, link.ID, 3, http.StatusNotFound)
	f.getAs(t, nil, "/og/p/"+link.ID+".png").wantStatus(t, http.StatusNotFound)
}
