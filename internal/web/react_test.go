package web_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

func TestReactDocuments(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	page := f.create(t, posts.CreateInput{Title: "A private page", BodyMarkdown: "Private marker"})
	md := f.create(t, posts.CreateInput{Title: "Shared notes", Format: posts.FormatMarkdown, Visibility: posts.VisibilityLink, BodyMarkdown: "Public marker"})
	slides := f.create(t, posts.CreateInput{Title: "Slides", Format: posts.FormatSlides, BodyMarkdown: deckBody})
	html := f.create(t, posts.CreateInput{Title: "Tool", Format: posts.FormatHTML, ArtifactHTML: artifactSource})
	path := postPath(page)
	entry, err := ui.ReactEntry()
	if err != nil {
		t.Fatal(err)
	}
	f.get(t, "/_/api/v1/session").wantStatus(t, http.StatusOK)
	for _, target := range []string{
		"/?type=page&type=markdown", path, path + "?focus=1", postPath(md) + "?from=q%3Dnotes",
		path + "?view=source", postPath(slides), postPath(slides) + "?focus=1",
		postPath(html), postPath(html) + "?panel=about", postPath(html) + "?panel=none",
		postPath(html) + "?panel=none&view=html",
		"/?show=collections", "/?show=series", "/media", "/search", "/search?q=page",
		path + "?view=source&panel=details", path + "?panel=details", path + "?group=abc",
		postPath(slides) + "?panel=revisions", postPath(html) + "?panel=details",
		"/p/" + page.ID + "/metadata/edit", "/p/" + page.ID + "/add-to",
	} {
		r := f.get(t, target)
		r.wantStatus(t, http.StatusOK)
		wantSecurityHeaders(t, r)
		r.wantContains(t, `id="root"`, entry.Module, ui.AssetURL("js/theme.js"), ui.AssetURL("css/app.css"),
			`data-signed-in`, `data-component-runtime="`+ui.AssetURL("interactive.html")+`"`, ui.AssetURL("js/pwa.js"),
			`data-build="`+ui.BuildID("test")+`"`, `data-update="`+ui.BuildID("test")+`"`)
		r.wantContains(t, entry.CSS...)
		r.wantNotContains(t, "Private marker", ui.AssetURL("js/app.js"), ui.AssetURL("js/site.js"))
	}
	public := f.getAs(t, nil, postPath(md))
	public.wantStatus(t, http.StatusOK)
	public.wantContains(t, "Public marker")
	publicSource := f.getAs(t, nil, postPath(md)+"?view=source")
	publicSource.wantStatus(t, http.StatusOK)
	publicSource.wantContains(t, "Public marker")
	publicSource.wantNotContains(t, entry.Module)
	if ogImage(t, public) != ogImage(t, f.get(t, postPath(md))) {
		t.Error("React document lost the shared preview")
	}
	for _, tc := range []struct {
		account *account
		target  string
		status  int
	}{
		{nil, "/", 303}, {nil, postPath(md), 200}, {nil, path, 303}, {&f.bob, path, 404},
		{&f.alice, "/?type=invalid", 400},
		{nil, path + "?view=source", 303}, {&f.bob, postPath(html) + "?view=html", 404},
	} {
		r := f.getAs(t, tc.account, tc.target)
		r.wantStatus(t, tc.status)
		r.wantNotContains(t, entry.Module)
	}
	redirect := f.get(t, "/p/"+page.ID+"?focus=1")
	redirect.wantStatus(t, http.StatusMovedPermanently)
	if got := redirect.header.Get("Location"); got != path+"?focus=1" {
		t.Errorf("canonical redirect = %q", got)
	}
}

func TestReactTeamDocument(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	home := "/t/" + f.design.Slug + "/"
	wantLocation(t, f.getWithTeam(t, &f.alice, "/?scope=mine", f.design.ID), home+"?scope=mine")
	wantLocation(t, f.getWithTeam(t, &f.alice, "/search?q=page", f.design.ID), home+"search?q=page")
	r := f.get(t, home)
	r.wantStatus(t, http.StatusOK)
	r.wantContains(t, `id="root"`)
	if cookie := r.header.Get("Set-Cookie"); !strings.HasPrefix(cookie, "arto_team="+f.design.ID+";") {
		t.Error("team selection was not remembered")
	}
	search := f.get(t, home+"search")
	search.wantStatus(t, http.StatusOK)
	search.wantContains(t, `id="root"`)
	f.getAs(t, &f.dave, home).wantStatus(t, http.StatusNotFound)
	f.getAs(t, &f.dave, home+"search").wantStatus(t, http.StatusNotFound)
}
