package web_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

const ownedArtifactSource = "<!doctype html>\n<html>\n<head><title>Example</title></head>\n<body>\n<p id=\"artifact-secret\">first</p>\n<script>document.body.dataset.live='yes';</script>\n</body>\n</html>"

func TestHTMLArtifactOwnerReview(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	p := f.create(t, posts.CreateInput{Title: "Artifact draft", BodyMarkdown: "Readable fallback.", Format: posts.FormatHTML, ArtifactHTML: ownedArtifactSource, Status: posts.StatusDraft})
	page := postPath(p)
	doc := "/_/artifacts/" + p.ID
	wantNotContains(t, f.get(t, page).body, "artifact-secret")
	r := f.get(t, doc)
	wantStatus(t, r, http.StatusOK)
	wantContains(t, r.body, `<p id="artifact-secret">first</p>`)
	// The authored document runs only in an opaque-origin sandbox.
	for _, directive := range []string{"sandbox allow-scripts", "connect-src https:", "frame-src 'none'", "worker-src 'none'", "form-action 'none'"} {
		if !strings.Contains(r.Header().Get("Content-Security-Policy"), directive) {
			t.Errorf("document CSP missing %q: %q", directive, r.Header().Get("Content-Security-Policy"))
		}
	}
	if r.Header().Get("X-Frame-Options") == "DENY" || r.Header().Get("Referrer-Policy") != "no-referrer" || r.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("document headers = %v", r.Header())
	}

	m := f.member(t, "other@example.com", "Other")
	f.signIn(t, m.ID)
	for _, path := range []string{page, doc, "/p/" + p.ID + "/revisions/1", "/p/" + p.ID + "/revisions/2/diff"} {
		r = f.get(t, path)
		wantStatus(t, r, http.StatusNotFound)
		wantNotContains(t, r.body, "artifact-secret")
	}
	f.signIn(t, f.admin.ID)
	ordinary := f.create(t, posts.CreateInput{Title: "Page", BodyMarkdown: "Ordinary."})
	wantStatus(t, f.get(t, "/_/artifacts/"+ordinary.ID), http.StatusNotFound)
	delete(f.cookies, sessionCookie)
	wantStatus(t, f.get(t, doc), http.StatusSeeOther)
}

func TestArtifactOpeningHeadingAppearsOnce(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	public := &ownerFixture{handler: f.handler, cookies: map[string]*http.Cookie{}}
	for _, format := range []posts.Format{posts.FormatPage, posts.FormatMarkdown, posts.FormatSlides} {
		p := f.create(t, posts.CreateInput{Format: format, Title: "Opening heading", BodyMarkdown: "# Opening heading\n\nSome text.", Visibility: posts.VisibilityLink})
		for _, suffix := range []string{"", "?focus=1"} {
			r := public.get(t, postPath(p)+suffix)
			wantStatus(t, r, http.StatusOK)
			if strings.Count(r.body, "<h1") != 1 {
				t.Errorf("%s %s: want one rendered H1", format, suffix)
			}
			wantContains(t, r.body, `<h1 id="opening-heading">Opening heading`)
		}
	}
}
