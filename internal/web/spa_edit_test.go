package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func postEdit(t *testing.T, h http.Handler, token, path string, fields url.Values, status int, result any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(fields.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	if token != "" {
		r.AddCookie(&http.Cookie{Name: "arto_session", Value: token})
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status || w.Header().Get("Cache-Control") != privateCache || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || w.Header().Get("Location") != "" {
		t.Fatalf("POST %s = %d %v %.300s", path, w.Code, w.Header(), w.Body.String())
	}
	if result == nil {
		result = &spaError{}
	}
	decoder := json.NewDecoder(w.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		t.Fatal(err)
	}
}

func TestSPAMetadataEdit(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, e *testkit.Env) {
		u := e.Owner(t, "owner", "Owner")
		actor := e.Actor(u.ID)
		p := e.Post(t, posts.CreateInput{Actor: actor, Persona: e.Persona(t, u.ID, "writer", "Writer").Handle,
			Title: "Brief", Summary: "Original", BodyMarkdown: "sensitive-body"})
		h := spaTestHandler(e, u)
		path := spaAPI + "artifacts/" + p.ID + "/metadata?from=view%3Dgrid"
		var page spaMetadataEdit
		body := spaGet(t, h, "", path, 200, &page)
		if page.Title != p.Title || page.Version != p.Version || strings.Contains(body, "sensitive-body") || !strings.HasSuffix(page.DetailsURL, "&from=view%3Dgrid#edit-metadata") {
			t.Fatalf("editor = %s", body)
		}
		fields := url.Values{"title": {"Revised"}, "summary": {page.Summary}, "canonical_url": {""}, "cover_image_url": {""}, "slug": {page.Slug}}
		postEdit(t, h, "", path, fields, 400, nil)
		fields.Set("expected_version", strconv.Itoa(page.Version))
		summary := "From the agent"
		current, err := e.Posts.Update(t.Context(), posts.UpdateInput{Actor: actor, ID: p.ID, ExpectedVersion: p.Version, Summary: &summary})
		if err != nil {
			t.Fatal(err)
		}
		var conflict spaMetadataEdit
		postEdit(t, h, "", path, fields, 409, &conflict)
		if !conflict.Conflict || conflict.Version != current.Version || conflict.Summary != summary || conflict.Title != "Revised" {
			t.Fatalf("conflict = %+v", conflict)
		}
		fields.Set("expected_version", strconv.Itoa(conflict.Version))
		fields.Set("summary", conflict.Summary)
		fields.Set("canonical_url", "/relative")
		var invalid spaMetadataEdit
		postEdit(t, h, "", path, fields, 422, &invalid)
		if invalid.Errors["canonical_url"] == "" || invalid.Title != conflict.Title || invalid.Version != conflict.Version {
			t.Fatalf("invalid = %+v", invalid)
		}
		fields.Set("canonical_url", "")
		var saved spaEditRedirect
		postEdit(t, h, "", path, fields, 200, &saved)
		got, err := e.Posts.GetReadable(t.Context(), u.ID, p.ID)
		if err != nil || got.Version != conflict.Version+1 || got.Title != conflict.Title || got.Summary != summary || saved.Redirect != postURL(got)+"?panel=details&from=view%3Dgrid" {
			t.Fatalf("save = %+v, %s, %v", got, saved.Redirect, err)
		}
	})
}

func TestSPAEditAccessAndMembership(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "admin@example.com", "Admin")
		owner := e.Member(t, admin, "owner@example.com", "Owner")
		member := e.Member(t, admin, "member@example.com", "Member")
		team := e.SharedTeam(t, admin, "Design", member, owner)
		author := posts.Actor{UserID: owner.ID, TeamID: team.ID}
		writer := e.Persona(t, owner.ID, "agent", "Agent")
		shared := e.Post(t, posts.CreateInput{Actor: author, Persona: writer.Handle, Visibility: posts.VisibilityLink, Status: posts.StatusPublished})
		private := e.Post(t, posts.CreateInput{Actor: author, Persona: writer.Handle, Visibility: posts.VisibilityPrivate})
		h := spaTestHandler(e, owner)
		token, outsider := e.Session(t, member.ID), e.Session(t, admin.ID)
		root := spaAPI + "artifacts/"
		for _, suffix := range []string{"/metadata", "/add-to"} {
			path := root + shared.ID + suffix
			spaGet(t, h, "", path, 401, nil)
			spaGet(t, h, outsider, path, 404, nil)
			postEdit(t, h, outsider, path, nil, 404, nil)
			spaGet(t, h, token, root+private.ID+suffix, 404, nil)
		}
		spaGet(t, h, token, root+shared.ID+"/metadata", 404, nil)
		postEdit(t, h, token, root+shared.ID+"/metadata", nil, 404, nil)
		create := func(name string, a posts.Actor) posts.Group {
			t.Helper()
			g, err := e.Posts.ChangeGroup(t.Context(), posts.GroupChange{Actor: a, Action: "create", Kind: posts.Series, Title: name})
			if err != nil {
				t.Fatal(err)
			}
			return g
		}
		actor := posts.Actor{UserID: member.ID, TeamID: team.ID}
		hidden := create("Notes hidden", author)
		first := create("Notes", actor)
		other := create("Other", actor)
		path := root + shared.ID + "/add-to"
		var page spaAddToPage
		spaGet(t, h, token, path+"?q=Notes", 200, &page)
		if page.Home != "/t/design/" || len(page.Series) != 1 || page.Series[0].ID != first.ID || !strings.HasPrefix(page.NewSeries, "/t/design/groups/new?") {
			t.Fatalf("candidates = %+v", page)
		}
		form := url.Values{"group": {first.ID}, "action": {"add"}}
		postEdit(t, h, token, path, form, 400, nil)
		form.Set("expected_version", strconv.Itoa(first.Version))
		form.Set("group", hidden.ID)
		postEdit(t, h, token, path, form, 404, nil)
		form.Set("group", first.ID)
		var saved spaEditRedirect
		postEdit(t, h, token, path+"?q=Notes", form, 200, &saved)
		if saved.Redirect != addToPath(shared.ID)+"?q=Notes" {
			t.Fatalf("target = %s", saved.Redirect)
		}
		form.Set("action", "remove")
		var stale spaAddToPage
		postEdit(t, h, token, path+"?q=Notes", form, 409, &stale)
		if stale.Error == "" || len(stale.Series) != 1 || !stale.Series[0].In || stale.Series[0].Version == first.Version {
			t.Fatalf("stale = %+v", stale)
		}
		form.Set("action", "add")
		form.Set("group", other.ID)
		form.Set("expected_version", strconv.Itoa(other.Version))
		var blocked spaAddToPage
		postEdit(t, h, token, path+"?q=Other", form, 422, &blocked)
		if blocked.Error == "" || blocked.InSeries != first.Title || blocked.NewSeries != "" || len(blocked.Series) != 1 || blocked.Series[0].In {
			t.Fatalf("second series = %+v", blocked)
		}
		form.Set("group", first.ID)
		form.Set("action", "remove")
		form.Set("expected_version", strconv.Itoa(stale.Series[0].Version))
		postEdit(t, h, token, path, form, 200, &saved)
		var refreshed spaAddToPage
		spaGet(t, h, token, path, 200, &refreshed)
		if refreshed.InSeries != "" || refreshed.NewSeries == "" {
			t.Fatalf("after removal = %+v", refreshed)
		}
	})
}
