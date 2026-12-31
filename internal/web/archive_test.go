package web_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func TestArchiveArtifact(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	p := f.create(t, posts.CreateInput{Title: "<b>Kudu</b>"})
	action := "/p/" + p.ID + "/archive?from=" + url.QueryEscape("q=kudu")
	search := func(query string) (out struct {
		Total         int
		ArchivedTotal int
	}) {
		t.Helper()
		if err := json.Unmarshal([]byte(f.get(t, "/_/api/v1/search?"+query).body), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	wantStatus(t, f.post(t, action, url.Values{"archived": {"yes"}}), http.StatusBadRequest)
	if r := f.do(t, http.MethodPost, action, url.Values{"archived": {"1"}}, map[string]string{"Sec-Fetch-Site": "cross-site"}); r.Code != http.StatusForbidden {
		t.Errorf("cross-site archive: %d", r.Code)
	}
	if got := search("q=kudu"); got.Total != 1 || got.ArchivedTotal != 0 {
		t.Fatalf("before archiving = %+v", got)
	}

	// Archiving returns to the library view it left, whose notice undoes it.
	r := f.post(t, action, url.Values{"archived": {"1"}})
	if got := r.Header().Get("Location"); r.Code != http.StatusSeeOther || got != "/?q=kudu" {
		t.Fatalf("archive = %d %q", r.Code, got)
	}
	if got := search("q=kudu"); got.Total != 0 || got.ArchivedTotal != 1 {
		t.Errorf("archived search = %+v", got)
	}
	if got := search("q=kudu&archived=only"); got.Total != 1 {
		t.Errorf("archived=only = %+v", got)
	}
	library := f.get(t, "/?q=kudu").body
	wantContains(t, library, "Archived “&lt;b&gt;Kudu&lt;/b&gt;”.", `action="/p/`+p.ID+`/archive?from=q%3Dkudu"`, `name="undo" value="1"`)
	r = f.post(t, action, url.Values{"archived": {"0"}, "undo": {"1"}})
	if got := r.Header().Get("Location"); got != "/?q=kudu" {
		t.Errorf("undo went to %q", got)
	}
	if got := search("q=kudu"); got.Total != 1 {
		t.Errorf("after undo = %+v", got)
	}

	// Restoring from the artifact stays on it.
	f.post(t, action, url.Values{"archived": {"1"}})
	r = f.post(t, action, url.Values{"archived": {"0"}})
	if got := r.Header().Get("Location"); !strings.HasPrefix(got, postPath(p)) {
		t.Errorf("unarchive went to %q", got)
	}
}

// TestArchiveIsolation: only those who may delete an artifact may archive it. Readers of a shared link are not told.
func TestArchiveIsolation(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	p := f.teamPost(t, f.bob, f.design.ID, posts.VisibilityLink, posts.StatusPublished, "Bob's link")
	private := f.teamPost(t, f.bob, f.design.ID, posts.VisibilityPrivate, posts.StatusPublished, "Bob's secret")
	mine := f.teamPost(t, f.alice, f.design.ID, posts.VisibilityTeam, posts.StatusPublished, "Alice's")
	archive := url.Values{"archived": {"1"}}
	f.postAs(t, &f.bob, "/p/"+mine.ID+"/archive", archive).wantStatus(t, http.StatusNotFound)
	// What they cannot read is answered as already gone, as for delete.
	f.postAs(t, &f.dave, "/p/"+p.ID+"/archive", archive).wantStatus(t, http.StatusSeeOther)
	f.postAs(t, &f.alice, "/p/"+private.ID+"/archive", archive).wantStatus(t, http.StatusSeeOther)
	for _, id := range []string{p.ID, private.ID} {
		if got, err := f.env.Posts.GetReadable(t.Context(), f.bob.id, id); err != nil || got.IsArchived() {
			t.Fatalf("archived without the right to: %s %v %v", got.Title, got.ArchivedAt, err)
		}
	}

	wantLocation(t, f.postAs(t, &f.alice, "/p/"+p.ID+"/archive", archive), "/t/design/")
	f.getAs(t, &f.bob, "/_/api/v1/artifacts/"+p.ID).wantContains(t, `"archivedAt"`)
	f.getAs(t, &f.dave, "/_/api/v1/artifacts/"+p.ID).wantNotContains(t, `"archivedAt"`)
	public := f.get(t, postPath(p))
	public.wantStatus(t, http.StatusOK)
	public.wantNotContains(t, "rchived")
}
