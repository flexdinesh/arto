package web_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

const artifactSource = `<!doctype html><html><head><title>Source title</title></head><body><p id="authored-only">Source-only text</p><script>document.body.dataset.executed="true";</script></body></html>`

func TestHTMLArtifactDocumentAccess(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, tc := range []struct {
		name                  string
		status                posts.Status
		visibility            posts.Visibility
		alice, bob, anonymous int
	}{
		{"private", posts.StatusPublished, posts.VisibilityPrivate, 200, 404, 303},
		{"public", posts.StatusPublished, posts.VisibilityLink, 200, 200, 200},
		{"draft", posts.StatusDraft, posts.VisibilityLink, 200, 404, 303},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := f.create(t, posts.CreateInput{Title: tc.name, Format: posts.FormatHTML, ArtifactHTML: artifactSource, Status: tc.status, Visibility: tc.visibility})
			for _, path := range []string{postPath(p), "/_/artifacts/" + p.ID} {
				f.get(t, path).wantStatus(t, tc.alice)
				f.getAs(t, &f.bob, path).wantStatus(t, tc.bob)
				f.getAs(t, nil, path).wantStatus(t, tc.anonymous)
			}
			if tc.visibility == posts.VisibilityLink && tc.status == posts.StatusPublished {
				r := f.getAs(t, nil, postPath(p))
				r.wantNotContains(t, ">Manage</", `/manage/posts/`)
				if _, err := f.svc.SetVisibility(context.Background(), f.env.Actor(f.alice.id), p.ID, posts.VisibilityPrivate, "web"); err != nil {
					t.Fatal(err)
				}
				f.getAs(t, &f.bob, "/_/artifacts/"+p.ID).wantStatus(t, http.StatusNotFound)
			}
		})
	}
	p := f.create(t, posts.CreateInput{Title: "Ordinary page"})
	f.get(t, "/_/artifacts/"+p.ID).wantStatus(t, http.StatusNotFound)
	f.get(t, "/_/artifacts/missing").wantStatus(t, http.StatusNotFound)
	f.getAs(t, nil, "/_/artifacts/missing").wantStatus(t, http.StatusSeeOther)
}

func TestHTMLArtifactDocumentsRecheckPublicationAndOwner(t *testing.T) {
	for _, change := range []string{"unpublish", "delete", "disable owner"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			p := f.create(t, posts.CreateInput{Title: "Public tool", Format: posts.FormatHTML, ArtifactHTML: artifactSource, Visibility: posts.VisibilityLink})
			path := "/_/artifacts/" + p.ID
			f.getAs(t, nil, path).wantStatus(t, http.StatusOK)
			var err error
			switch change {
			case "unpublish":
				_, err = f.svc.SetStatus(t.Context(), f.env.Actor(f.alice.id), p.ID, posts.StatusDraft, "web")
			case "delete":
				err = f.svc.Delete(t.Context(), f.env.Actor(f.alice.id), p.ID)
			case "disable owner":
				err = f.env.Identity.SetDisabled(t.Context(), f.adminID, f.alice.id, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			r := f.getAs(t, &f.bob, path)
			if change == "disable owner" {
				// A disabled author's link post stays readable by teammates
				// (ADR 0042); only the link stops.
				r.wantStatus(t, http.StatusOK)
			} else {
				r.wantStatus(t, http.StatusNotFound)
				r.wantNotContains(t, "authored-only", "document.body.dataset.executed")
			}
			r = f.getAs(t, nil, path)
			r.wantStatus(t, http.StatusSeeOther)
			r.wantNotContains(t, "authored-only", "document.body.dataset.executed")
		})
	}
}
