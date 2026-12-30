package web_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func TestCSVReadsRecheckAudience(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	a := posts.Actor{UserID: f.alice.id, TeamID: f.design.ID}
	const data = "label,value\r\nprivatepayloadmarker,0006\r\n"
	save := func(visibility posts.Visibility, status posts.Status) posts.FileCommit {
		t.Helper()
		value := data
		commit, err := f.svc.CreateArtifactFile(t.Context(), posts.CreateInput{
			Actor: a, Persona: "claude-ops", Format: posts.FormatCSV, Visibility: visibility, Status: status,
		}, posts.FileSource{Name: "synthetic.csv", Text: &value}, posts.ValidateCSV)
		if err != nil {
			t.Fatal(err)
		}
		return commit
	}
	team := save(posts.VisibilityTeam, posts.StatusPublished)
	link := save(posts.VisibilityLink, posts.StatusPublished)
	draft := save(posts.VisibilityLink, posts.StatusDraft)
	for _, endpoint := range []string{"original", "page?offset=0"} {
		f.getAs(t, &f.bob, fileRoute(team.ID, 1, false, endpoint)).wantStatus(t, http.StatusOK)
		f.getAs(t, &f.bob, fileRoute(team.ID, 1, true, endpoint)).wantStatus(t, http.StatusNotFound)
		f.getAs(t, &f.dave, fileRoute(team.ID, 1, false, endpoint)).wantStatus(t, http.StatusNotFound)
		f.getAs(t, nil, fileRoute(draft.ID, 1, false, endpoint)).wantStatus(t, http.StatusNotFound)
	}
	page, err := f.svc.Get(t.Context(), a, link.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := f.getAs(t, nil, postPath(page)+"?focus=1")
	p.wantStatus(t, http.StatusOK)
	p.wantContains(t, "privatepayloadmarker")
	meta := f.getAs(t, nil, postPath(page))
	meta.wantContains(t, `name="robots" content="noindex`, "1 data row")
	head, _, ok := strings.Cut(meta.body, "</head>")
	if !ok {
		t.Fatal("missing artifact head")
	}
	wantNotContains(t, head, "privatepayloadmarker", "0006")
	if err := f.env.Identity.SetDisabled(t.Context(), f.adminID, f.bob.id, true); err != nil {
		t.Fatal(err)
	}
	f.getAs(t, &f.bob, fileRoute(team.ID, 1, false, "original")).wantStatus(t, http.StatusNotFound)
	if err := f.env.Identity.SetDisabled(t.Context(), f.adminID, f.bob.id, false); err != nil {
		t.Fatal(err)
	}
	f.bob.session = f.env.Session(t, f.bob.id)
	if _, err := f.env.Identity.RemoveTeamMember(t.Context(), f.alice.id, f.design.ID, f.bob.id, false); err != nil {
		t.Fatal(err)
	}
	f.getAs(t, &f.bob, fileRoute(team.ID, 1, false, "page")).wantStatus(t, http.StatusNotFound)
	f.getAs(t, &f.bob, fileRoute(link.ID, 1, false, "original")).wantStatus(t, http.StatusOK)

	if err := f.env.Identity.SetDisabled(t.Context(), f.adminID, f.alice.id, true); err != nil {
		t.Fatal(err)
	}
	f.getAs(t, nil, fileRoute(link.ID, 1, false, "original")).wantStatus(t, http.StatusNotFound)
	f.getAs(t, nil, fmt.Sprintf("/og/p/%s.png", link.ID)).wantStatus(t, http.StatusNotFound)
}
