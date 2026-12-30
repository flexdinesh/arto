package web_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

// A thumbnail goes to whoever may read the post: the author's drafts and
// private posts get one, a teammate's link post too; another user's private
// post, anyone signed out and a malformed name get a plain 404.
func TestThumbnail(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	draft := f.create(t, posts.CreateInput{Title: "Secret draft", Format: posts.FormatMarkdown, BodyMarkdown: "Draft notes", Status: posts.StatusDraft, Visibility: posts.VisibilityPrivate})
	m := f.member(t, "bea@example.com", "Bea Member")
	f.persona(t, m.ID, "bea-voice", "Bea Voice")
	theirs := f.create(t, posts.CreateInput{Actor: f.env.Actor(m.ID), Persona: "bea-voice", Title: "Bea private", Visibility: posts.VisibilityPrivate})
	theirLink := f.create(t, posts.CreateInput{Actor: f.env.Actor(m.ID), Persona: "bea-voice", Title: "Bea public", Visibility: posts.VisibilityLink})
	wantStatus(t, f.get(t, "/_/thumbs/"+theirLink.ID+".png"), http.StatusOK)

	r := f.get(t, "/_/thumbs/"+draft.ID+".png?v=1")
	wantStatus(t, r, http.StatusOK)
	if ct := r.Header().Get("Content-Type"); ct != "image/png" || !bytes.HasPrefix(r.Body.Bytes(), []byte("\x89PNG")) {
		t.Fatalf("thumbnail content type %q, not a PNG", ct)
	}
	wantProtectedCardHeaders(t, r.Header())

	for _, path := range []string{
		"/_/thumbs/" + theirs.ID + ".png", // another user's private post
		"/_/thumbs/" + draft.ID,           // no extension
		"/_/thumbs/.png",
		"/_/thumbs/NOPE.png",
	} {
		r := f.get(t, path)
		wantStatus(t, r, http.StatusNotFound)
		wantProtectedCardHeaders(t, r.Header())
	}

	f.cookies = map[string]*http.Cookie{}
	wantStatus(t, f.get(t, "/_/thumbs/"+draft.ID+".png"), http.StatusNotFound)
}

// A reader's card is the crawler's card. It goes the moment the post does.
func TestThumbnailFollowsVisibility(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.create(t, posts.CreateInput{
		Title: "Guide", Format: posts.FormatMarkdown, BodyMarkdown: "## First version\n\nOpening paragraph.",
		Visibility: posts.VisibilityLink,
	})
	path := "/_/thumbs/" + p.ID + ".png"
	card := f.getAs(t, &f.bob, path)
	card.wantStatus(t, http.StatusOK)
	public := f.getAs(t, nil, ogImage(t, f.getAs(t, nil, postPath(p))))
	public.wantStatus(t, http.StatusOK)
	if card.body != public.body {
		t.Fatal("thumbnail and crawler card differ")
	}

	check := func(method string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("If-None-Match", "*")
		r := f.do(t, &f.bob, req)
		r.wantStatus(t, want)
		wantProtectedCardHeaders(t, r.header)
	}
	check(http.MethodHead, http.StatusOK)
	check(http.MethodGet, http.StatusOK)
	f.getAs(t, nil, path).wantStatus(t, http.StatusNotFound)
	if _, err := f.svc.SetVisibility(t.Context(), f.env.Actor(f.alice.id), p.ID, posts.VisibilityPrivate, "web"); err != nil {
		t.Fatal(err)
	}
	check(http.MethodHead, http.StatusNotFound)
	check(http.MethodGet, http.StatusNotFound)
}
