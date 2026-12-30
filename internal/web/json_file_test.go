package web_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func saveJSON(t *testing.T, f fixture, a posts.Actor, visibility posts.Visibility, status posts.Status, source string) posts.FileCommit {
	t.Helper()
	c, err := f.svc.CreateArtifactFile(t.Context(), posts.CreateInput{
		Actor: a, Persona: "claude-ops", Format: posts.FormatJSON, Visibility: visibility, Status: status,
	}, posts.FileSource{Name: "synthetic-results.json", Text: &source}, posts.ValidateJSON)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestJSONReaderSourceAndRevisions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.env.Actor(f.alice.id)
	original := "\uFEFF\r\n" + `{"big":9007199254740993,"nested":[{"<script>":false}],"wide":"` + strings.Repeat("雪", 60_000) + `","eof_marker":-0}`
	c := saveJSON(t, f, a, posts.VisibilityLink, posts.StatusPublished, original)
	p, err := f.svc.Get(t.Context(), a, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := postPath(p)
	first := f.getAs(t, nil, path+"?panel=details")
	first.wantStatus(t, http.StatusOK)
	first.wantContains(t, "Find keys and values", fileRoute(c.ID, 1, false, "original"), "9007199254740993", "Top-level items", "Maximum depth", "SHA-256", "Continues in Original")
	first.wantNotContains(t, "eof_marker", "<script>:false")
	source := f.getAs(t, nil, path+"?focus=1&json_view=original&file_version=1")
	source.wantStatus(t, http.StatusOK)
	source.wantContains(t, "Next page", "Line continues on the next page", "JSON source", "9007199254740993")
	source.wantNotContains(t, "eof_marker")
	f.getAs(t, nil, path+"?focus=1&json_view=original&tail=1&file_version=1").wantContains(t, "eof_marker", "Previous page")
	f.get(t, "/_/api/v1/search?q=synthetic-results&type=json").wantContains(t, path)
	f.get(t, "/_/api/v1/search?q=eof_marker").wantNotContains(t, path)

	page := f.get(t, fileRoute(c.ID, 1, false, "page")+"?tail=1")
	page.wantStatus(t, http.StatusOK)
	var last struct {
		Rows []struct {
			Text   string
			Offset int
		}
	}
	if err := json.Unmarshal([]byte(page.body), &last); err != nil || len(last.Rows) == 0 {
		t.Fatalf("last page failed: %v", err)
	}
	end := last.Rows[len(last.Rows)-1]
	if !strings.HasSuffix(end.Text, `,"eof_marker":-0}`) || original[end.Offset:] != end.Text {
		t.Fatal("last row lost source offsets or token spelling")
	}
	download := f.get(t, fileRoute(c.ID, 1, false, "original"))
	download.wantStatus(t, http.StatusOK)
	if download.body != original {
		t.Fatal("download changed source bytes")
	}

	current := `[false,null,"\u0061",-0,1E+9]`
	if _, err := f.svc.UpdateArtifactFile(t.Context(), posts.UpdateInput{
		Actor: a, ID: c.ID, ExpectedVersion: 1,
	}, posts.FormatJSON, &posts.FileSource{Text: &current}, posts.ValidateJSON); err != nil {
		t.Fatal(err)
	}
	f.get(t, fileRoute(c.ID, 1, false, "original")).wantStatus(t, http.StatusConflict)
	f.getAs(t, nil, path+"?json_view=original&file_version=1").wantContains(t, "Reload</a>")
	if historical := f.get(t, fileRoute(c.ID, 1, true, "original")); historical.body != original {
		t.Fatal("historical download changed")
	}
}

func TestJSONReadsRecheckAudience(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	a := posts.Actor{UserID: f.alice.id, TeamID: f.design.ID}
	team := saveJSON(t, f.fixture, a, posts.VisibilityTeam, posts.StatusPublished, `{"status":"team"}`)
	link := saveJSON(t, f.fixture, a, posts.VisibilityLink, posts.StatusPublished, `"shared"`)
	draft := saveJSON(t, f.fixture, a, posts.VisibilityLink, posts.StatusDraft, `false`)
	for _, endpoint := range []string{"original", "page?offset=0"} {
		f.getAs(t, &f.bob, fileRoute(team.ID, 1, false, endpoint)).wantStatus(t, http.StatusOK)
		f.getAs(t, &f.bob, fileRoute(team.ID, 1, true, endpoint)).wantStatus(t, http.StatusNotFound)
		f.getAs(t, &f.dave, fileRoute(team.ID, 1, false, endpoint)).wantStatus(t, http.StatusNotFound)
		f.getAs(t, nil, fileRoute(draft.ID, 1, false, endpoint)).wantStatus(t, http.StatusNotFound)
	}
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
	if err := f.env.Identity.SetDisabled(t.Context(), f.adminID, f.alice.id, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetVisibility(t.Context(), a, link.ID, posts.VisibilityPrivate, "test"); err != nil {
		t.Fatal(err)
	}
	f.getAs(t, nil, fileRoute(link.ID, 1, false, "original")).wantStatus(t, http.StatusNotFound)
}
