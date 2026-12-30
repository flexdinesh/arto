package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func groupPost(t *testing.T, h http.Handler, token, path, body string, want int) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://example.com")
	if token != "" {
		r.AddCookie(&http.Cookie{Name: "arto_session", Value: token})
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != privateCache || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("%s: expected private %d, got %d %s", path, want, w.Code, w.Body)
	}
	if want != 200 {
		var failure spaError
		if err := json.Unmarshal(w.Body.Bytes(), &failure); err != nil || failure.Error == "" {
			t.Fatalf("missing API error: %s", w.Body)
		}
		return ""
	}
	var out spaGroupRedirect
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Redirect == "" {
		t.Fatalf("missing redirect: %s", w.Body)
	}
	return out.Redirect
}

func TestSPAGroupIsolation(t *testing.T) {
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "admin@example.com", "Admin")
		alice := e.Member(t, admin, "alice@example.com", "Alice")
		bob := e.Member(t, admin, "bob@example.com", "Bob")
		team := e.SharedTeam(t, admin, "Design", alice, bob)
		e.SharedTeam(t, admin, "Ops", alice)
		a := posts.Actor{UserID: alice.ID, TeamID: team.ID}
		h := spaTestHandler(e, identity.User{})
		member, owner, outsider := e.Session(t, bob.ID), e.Session(t, alice.ID), e.Session(t, admin.ID)
		p := e.Post(t, posts.CreateInput{Actor: a, Persona: e.Persona(t, alice.ID, "writer", "Writer").Handle, Title: "Hidden notes", Visibility: posts.VisibilityLink, Status: posts.StatusPublished})
		create := func(visibility posts.Visibility) posts.Group {
			t.Helper()
			g, err := e.Posts.ChangeGroup(t.Context(), posts.GroupChange{Actor: a, Action: "create", Title: "Notes", Kind: posts.Collection, Visibility: visibility, PostID: p.ID})
			if err != nil {
				t.Fatal(err)
			}
			return g
		}
		hidden, shared := create(posts.VisibilityPrivate), create(posts.VisibilityLink)
		for _, id := range []string{"", hidden.ID, shared.ID} {
			var doc spaArtifact
			spaGet(t, h, outsider, spaAPI+"artifacts/"+p.ID+"?group="+id, 200, &doc)
			if id == shared.ID {
				if doc.Order == nil || len(doc.Order.Groups) != 1 || doc.Order.Groups[0].Path != shared.Path() {
					t.Fatal("missing explicit unlisted group or leaked another group")
				}
			} else if doc.Order != nil {
				t.Fatal("discovered group through a standalone unlisted read")
			}
		}
		if _, err := e.Posts.SetVisibility(t.Context(), a, p.ID, posts.VisibilityPrivate, via); err != nil {
			t.Fatal(err)
		}
		const root = "/t/design" + spaAPI + "groups"
		path := spaAPI + "groups/" + shared.ID
		spaGet(t, h, "", path, 401, nil)
		spaGet(t, h, member, spaAPI+"groups/"+hidden.ID, 404, nil)
		spaGet(t, h, member, path+"?kind=series", 404, nil)
		spaGet(t, h, member, root+"/new?kind=collection&artifact="+p.ID, 404, nil)
		spaGet(t, h, member, "/t/ops"+spaAPI+"groups?show=collections", 404, nil)
		groupPost(t, h, owner, "/t/ops"+spaAPI+"groups/new?kind=series&artifact="+p.ID, "title=Other", 404)
		var list spaGroupLibrary
		spaGet(t, h, member, root+"?show=collections", 200, &list)
		if list.Total != 1 || len(list.Items) != 1 || list.Items[0].Path != shared.Path() || list.Items[0].Inside != "" || len(list.Items[0].Preview) != 0 {
			t.Fatalf("leaked group preview: %+v", list)
		}
		for _, mode := range []string{"edit", "add"} {
			var page spaGroupPage
			body := spaGet(t, h, member, path+"?mode="+mode, 200, &page)
			if page.Home != "/t/design/" || !page.CanCurate || page.CanShare || page.Mode != mode || page.Count != 1 || len(page.Items) != 0 || strings.Contains(body, p.ID) || strings.Contains(body, p.Title) {
				t.Fatalf("wrong member view: %s", body)
			}
		}
		var link spaGroupPage
		spaGet(t, h, outsider, path+"?mode=add", 200, &link)
		if link.CanCurate || link.CanShare || link.CanDelete || link.Mode != "" || link.Home == "/t/design/" || link.Count != 0 || len(link.Items) != 0 {
			t.Fatalf("wrong link view: %+v", link)
		}
		groupPost(t, h, outsider, path, "action=remove_unavailable&version=1", 404)
		groupPost(t, h, member, path, "action=access&visibility=team&version=1", 404)
		r := httptest.NewRequest(http.MethodGet, shared.Path(), nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), `id="root"`) || strings.Contains(w.Body.String(), p.Title) || !strings.Contains(w.Body.String(), shared.Title) {
			t.Fatalf("anonymous group must remain readable HTML: %d", w.Code)
		}
		if err := e.Identity.LeaveTeam(t.Context(), bob.ID, team.ID); err != nil {
			t.Fatal(err)
		}
		spaGet(t, h, member, root+"?show=collections", 404, nil)
		groupPost(t, h, member, path, "action=remove_unavailable&version=1", 404)
	})
}

func TestSPAGroupChanges(t *testing.T) {
	testkit.Each(t, func(t *testing.T, e *testkit.Env) {
		u := e.Owner(t, "owner", "Owner")
		h := spaTestHandler(e, u)
		a := e.Actor(u.ID)
		persona := e.Persona(t, u.ID, "writer", "Writer")
		first := e.Post(t, posts.CreateInput{Actor: a, Persona: persona.Handle, Title: "First"})
		second := e.Post(t, posts.CreateInput{Actor: a, Persona: persona.Handle, Title: "Second"})
		const root = spaAPI + "groups/"
		const from = "from=show%3Dseries%26sort%3Dtitle"
		newPath := root + "new?kind=series&artifact=" + first.ID + "&group=abc&" + from
		var form spaGroupForm
		spaGet(t, h, "", newPath, 200, &form)
		if form.Artifact != first.Title || form.Back != postURL(first)+"?group=abc&"+from {
			t.Fatalf("wrong origin: %+v", form)
		}
		if target := groupPost(t, h, "", newPath, "title=Reading", 200); target != form.Back {
			t.Fatalf("returned to %s", target)
		}
		var list spaGroupLibrary
		spaGet(t, h, "", spaAPI+"groups?show=series", 200, &list)
		if len(list.Items) != 1 {
			t.Fatalf("groups = %+v", list)
		}
		item := list.Items[0]
		path := root + strings.TrimPrefix(item.Path, "/s/") + "?mode=edit&" + from
		var page spaGroupPage
		spaGet(t, h, "", path, 200, &page)
		if page.CanShare || page.Back != "/?show=series&sort=title" || len(page.Items) != 1 || page.Items[0].ID != first.ID {
			t.Fatalf("wrong local view: %+v", page)
		}
		version := "&version=" + strconv.Itoa(page.Version)
		groupPost(t, h, "", path, "action=access&visibility=link"+version, 400)
		groupPost(t, h, "", path, "action=edit&title="+version, 422)
		groupPost(t, h, "", path, "action=add&artifact="+second.ID+version, 200)
		move := "action=move&artifact=" + second.ID + "&position=1"
		groupPost(t, h, "", path, move+version, 409)
		spaGet(t, h, "", path, 200, &page)
		if len(page.Items) != 2 || page.Items[0].ID != first.ID {
			t.Fatal("stale move changed order")
		}
		if target := groupPost(t, h, "", path, move+"&version="+strconv.Itoa(page.Version), 200); target != item.Path+"?mode=edit&"+from {
			t.Fatalf("move target = %s", target)
		}
		spaGet(t, h, "", path, 200, &page)
		if page.Items[0].ID != second.ID {
			t.Fatal("new order not saved")
		}
	})
}
