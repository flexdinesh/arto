package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
	"github.com/flexdinesh/arto/internal/web"
)

func TestLocalRoutesAndOwnerActions(t *testing.T) {
	t.Parallel()
	e := testkit.NewSQLite(t, testkit.Options{})
	owner := e.LocalOwner(t, "local", "Local Owner")
	persona := e.Persona(t, owner.ID, "local-agent", "Local Agent")
	img := e.Image(t, e.MediaOwner(owner.ID), 4, 4, "Local figure")
	html := e.Post(t, posts.CreateInput{
		Actor: e.Actor(owner.ID), Persona: persona.Handle, Title: "Experiment", Format: posts.FormatHTML,
		Status: posts.StatusDraft, BodyMarkdown: "A searchable experiment.\n\n![Local figure](" + img.Path() + ")",
		ArtifactHTML: artifactSource,
	})
	deck := e.Post(t, posts.CreateInput{
		Actor: e.Actor(owner.ID), Persona: persona.Handle, Title: "Local deck", Slug: "visibility", Format: posts.FormatSlides, BodyMarkdown: deckBody,
	})
	statusSlug := e.Post(t, posts.CreateInput{
		Actor: e.Actor(owner.ID), Persona: persona.Handle, Title: "Status", BodyMarkdown: "An artifact named for its status.",
	})
	mux := http.NewServeMux()
	web.RegisterLocal(mux, web.Options{
		Posts: e.Posts, Media: e.Media, Site: ui.Site{BaseURL: "http://arto.local"},
	}, "arto-dev")
	media.NewHTTP(e.Media, nil).RegisterLocal(mux, e.MediaOwner(owner.ID))
	do := func(method, path string, form url.Values, previous *http.Response) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if previous != nil {
			for _, cookie := range previous.Cookies() {
				req.AddCookie(cookie)
			}
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req.WithContext(authn.WithLocalOwner(req.Context(), owner, identity.Membership{Team: identity.Team{ID: e.Team()}, Role: identity.TeamAdmin})))
		return rec
	}
	get := func(path string, previous *http.Response, want int) response {
		t.Helper()
		rec := do(http.MethodGet, path, nil, previous)
		r := response{status: rec.Code, header: rec.Header(), body: rec.Body.String()}
		r.wantStatus(t, want)
		return r
	}
	path := linkpreview.PostPath(html)
	list := get("/_/api/v1/library?q=searchable&type=html&status=draft&visibility=link", nil, http.StatusOK)
	list.wantContains(t, `"total":1`, html.ID)
	// Slugs named like an action stay artifact addresses.
	get(linkpreview.PostPath(deck), nil, http.StatusOK)
	get("/p/"+statusSlug.ID, nil, http.StatusMovedPermanently).wantContains(t, linkpreview.PostPath(statusSlug))
	get(linkpreview.PostPath(statusSlug), nil, http.StatusOK)
	get("/p/"+html.ID+"/status", nil, http.StatusMethodNotAllowed)

	bare := get("/p/"+html.ID+"?panel=details", nil, http.StatusMovedPermanently)
	if got := bare.header.Get("Location"); got != path+"?panel=details" {
		t.Fatalf("ID route redirect = %q", got)
	}
	draft := get(path, nil, http.StatusOK)
	draft.wantNotContains(t, "og:url", "arto.local", "/manifest.webmanifest", "authored-only")
	if draft.header.Get("Cache-Control") != "private, no-store" {
		t.Errorf("draft cache = %q", draft.header.Get("Cache-Control"))
	}
	// ?view=html is the address source had before ?view=source.
	get(path+"?view=html", nil, http.StatusOK)
	get("/_/artifacts/"+html.ID, nil, http.StatusOK).wantContains(t, "authored-only")

	for _, status := range []posts.Status{posts.StatusPublished, posts.StatusDraft} {
		target := path + "?panel=revisions"
		rec := do(http.MethodPost, "/p/"+html.ID+"/status", url.Values{
			"status": {string(status)}, "panel": {"revisions"},
		}, nil)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != target {
			t.Fatalf("set %s = %d to %q", status, rec.Code, rec.Header().Get("Location"))
		}
		notice := "Published."
		if status == posts.StatusDraft {
			notice = "Unpublished."
		}
		get(target, rec.Result(), http.StatusOK).wantContains(t, notice)
		get(target, nil, http.StatusOK).wantNotContains(t, notice)
	}
	get("/p/"+html.ID+"/revisions/1", nil, http.StatusOK)
	get("/p/"+html.ID+"/revisions/2/diff", nil, http.StatusOK)
	get("/p/"+html.ID+"/metadata/edit", nil, http.StatusOK)
	get("/p/missing", nil, http.StatusNotFound).wantNotContains(t, "/login")
	get("/p/"+html.ID+"/visibility", nil, http.StatusNotFound)
	// Local mode has no teams: no team library.
	get("/teams", nil, http.StatusNotFound)
	get("/_/artifacts/missing", nil, http.StatusNotFound)
	get("/_/api/v1/media", nil, http.StatusOK).wantContains(t, img.Path())
	get("/media/"+img.ID+"/view", nil, http.StatusOK)
	get(img.Path(), nil, http.StatusOK)
	deleted := do(http.MethodPost, "/media/"+img.ID+"/delete", nil, nil)
	if deleted.Code != http.StatusSeeOther || deleted.Header().Get("Location") != "/media" {
		t.Fatalf("delete image = %d to %q", deleted.Code, deleted.Header().Get("Location"))
	}
	get("/media", deleted.Result(), http.StatusOK).wantContains(t, "Deleted image")
	get(img.Path(), nil, http.StatusNotFound)
}

const deckBody = "## Opening\n\nWhy decks.\n\n---\n\n## Middle\n\n- a\n\n  ---\n\n- b\n\n---\n\n## Close\n\nTakeaway."
