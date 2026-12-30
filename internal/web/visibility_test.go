package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

// The owner changes visibility through the web, recorded as a web revision;
// values other than private and link ("public" and the old "unlisted" included, ADR 0027) are
// refused without a change.
func TestVisibilityToggle(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{Title: "Open <me>", Visibility: posts.VisibilityLink})
	page := postPath(p)

	r := f.post(t, "/p/"+p.ID+"/visibility", url.Values{"visibility": {"private"}, "panel": {"details"}})
	wantStatus(t, r, http.StatusSeeOther)
	if loc := r.Header().Get("Location"); loc != page+"?panel=details" {
		t.Fatalf("Location = %q", loc)
	}
	got, err := f.posts.Get(ctx, f.env.Actor(f.admin.ID), p.ID)
	if err != nil || got.Visibility != posts.VisibilityPrivate || got.Version != p.Version+1 {
		t.Fatalf("after make private: %+v, %v", got, err)
	}
	revs, err := f.posts.Revisions(ctx, f.env.Actor(f.admin.ID), p.ID)
	if err != nil || len(revs) == 0 || revs[0].Via != "web" || revs[0].Visibility != posts.VisibilityPrivate {
		t.Fatalf("latest revision = %+v, %v; want private via web", revs, err)
	}
	// The flash escapes the title.
	r = f.get(t, page)
	wantContains(t, r.body, "“Open &lt;me&gt;” is now private.")
	wantNotContains(t, r.body, "Open <me>")

	for _, bad := range []string{"", "public", "PUBLIC", "unlisted", "LINK"} {
		wantStatus(t, f.post(t, "/p/"+p.ID+"/visibility", url.Values{"visibility": {bad}}), http.StatusBadRequest)
	}
	if got, _ := f.posts.Get(ctx, f.env.Actor(f.admin.ID), p.ID); got.Visibility != posts.VisibilityPrivate || got.Version != p.Version+1 {
		t.Fatalf("after rejected values: visibility=%s version=%d", got.Visibility, got.Version)
	}
}
