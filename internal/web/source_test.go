package web_test

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

var spanRe = regexp.MustCompile(`</?span[^>]*>`)

// plain drops the syntax spans of a source view, which split its text.
func plain(body string) string { return spanRe.ReplaceAllString(body, "") }

// Source follows the artifact: whoever can open it can view, copy and download
// its source, and losing the artifact loses all three.
func TestSourceFollowsArtifactAccess(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	alice, bob, dave := &f.alice, &f.bob, &f.dave
	actor := posts.Actor{UserID: alice.id, TeamID: f.design.ID}
	const marker = "sourcemarker"
	inputs := map[string]posts.CreateInput{
		"page":     {Format: posts.FormatPage, BodyMarkdown: "Text <!-- " + marker + " -->"},
		"slides":   {Format: posts.FormatSlides, BodyMarkdown: "# One\n\n<!-- " + marker + " -->\n\n---\n\n# Two"},
		"markdown": {Format: posts.FormatMarkdown, BodyMarkdown: "Text " + marker},
		"mermaid":  {Format: posts.FormatMermaid, BodyMarkdown: "flowchart LR\n  %% " + marker + "\n  A --> B"},
		"html":     {Format: posts.FormatHTML, BodyMarkdown: "About", ArtifactHTML: "<!doctype html>\n<html>\n<head><title>x</title></head>\n<body><!-- " + marker + " --></body>\n</html>"},
	}
	check := func(t *testing.T, p posts.Post, name string, viewer *account, allowed bool) {
		t.Helper()
		file := "/_/source/" + p.ID
		source := f.getAs(t, viewer, postPath(p)+"?view=source")
		download := f.getAs(t, viewer, file)
		if !allowed {
			for _, r := range []response{source, download} {
				if r.status == http.StatusOK {
					t.Errorf("%s read the source", name)
				}
				r.wantNotContains(t, marker)
			}
			download.wantStatus(t, http.StatusNotFound)
			return
		}
		source.wantStatus(t, http.StatusOK)
		if viewer == nil {
			source.wantContains(t, marker, `data-copy-file="`+file+`"`, `href="`+file+`"`)
			source.wantNotContains(t, "/status\"", "/delete\"", "/revisions/")
		} else {
			f.getAs(t, viewer, "/_/api/v1/artifacts/"+p.ID+"/source").wantContains(t, marker)
		}
		download.wantStatus(t, http.StatusOK)
		want := p.BodyMarkdown
		if p.IsHTML() {
			want = p.ArtifactHTML
		}
		if download.body != want || download.header.Get("X-Content-Type-Options") != "nosniff" ||
			download.header.Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
			download.header.Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s download = %q %v", name, download.body, download.header)
		}
		artifact := f.getAs(t, viewer, postPath(p))
		artifact.wantStatus(t, http.StatusOK)
		if viewer == nil {
			artifact.wantContains(t, `data-source-open`, `data-copy-file="`+file+`"`, `href="`+file+`"`)
		}
	}
	set := func(t *testing.T, id string, v posts.Visibility, s posts.Status) posts.Post {
		t.Helper()
		if _, err := f.svc.SetVisibility(t.Context(), actor, id, v, "web"); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.SetStatus(t.Context(), actor, id, s, "web"); err != nil {
			t.Fatal(err)
		}
		p, err := f.svc.Get(t.Context(), actor, id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	var linked []posts.Post
	for name, in := range inputs {
		in.Actor, in.Title, in.Visibility = actor, name, posts.VisibilityTeam
		p := f.create(t, in)
		for _, state := range []struct {
			visibility           posts.Visibility
			status               posts.Status
			teammate, anyoneElse bool
		}{
			{posts.VisibilityTeam, posts.StatusPublished, true, false},
			{posts.VisibilityLink, posts.StatusDraft, false, false},
			{posts.VisibilityPrivate, posts.StatusPublished, false, false},
			{posts.VisibilityLink, posts.StatusPublished, true, true},
		} {
			p = set(t, p.ID, state.visibility, state.status)
			label := name + " " + string(state.visibility) + " " + string(state.status) + " "
			check(t, p, label+"author", alice, true)
			check(t, p, label+"teammate", bob, state.teammate)
			check(t, p, label+"other team", dave, state.anyoneElse)
			check(t, p, label+"signed out", nil, state.anyoneElse)
		}
		linked = append(linked, p)
	}
	if _, err := f.env.Identity.RemoveTeamMember(t.Context(), alice.id, f.design.ID, bob.id, false); err != nil {
		t.Fatal(err)
	}
	team := set(t, linked[0].ID, posts.VisibilityTeam, posts.StatusPublished)
	check(t, team, "removed teammate", bob, false)
	if err := f.env.Identity.SetDisabled(t.Context(), f.adminID, alice.id, true); err != nil {
		t.Fatal(err)
	}
	check(t, linked[1], "disabled author's link", nil, false)
}

// Stored files have their own download; the source route is not a second way in.
func TestSourceRouteSkipsStoredFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := saveJSON(t, f, f.env.Actor(f.alice.id), posts.VisibilityPrivate, posts.StatusPublished, `{"a":1}`)
	f.get(t, "/_/source/"+c.ID).wantStatus(t, http.StatusNotFound)
	f.get(t, "/_/source/missing").wantStatus(t, http.StatusNotFound)
}
