package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestSPAMediaIsolation(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "admin@example.com", "Admin")
		alice := e.Member(t, admin, "alice@example.com", "Alice")
		bob := e.Member(t, admin, "bob@example.com", "Bob")
		team := e.SharedTeam(t, admin, "Design", alice, bob)
		owner := media.Owner{TeamID: team.ID, UserID: bob.ID}
		img := e.Image(t, owner, 8, 4, "Team diagram")
		other := e.Image(t, e.MediaOwner(bob.ID), 4, 4, "Elsewhere")
		actor := posts.Actor{UserID: alice.ID, TeamID: team.ID}
		persona := e.Persona(t, alice.ID, "author", "Author")
		embed := func(vis posts.Visibility) posts.Post {
			return e.Post(t, posts.CreateInput{Actor: actor, Persona: persona.Handle, Visibility: vis, Status: posts.StatusPublished, BodyMarkdown: "![diagram](" + img.Path() + ")"})
		}
		embed(posts.VisibilityPrivate)
		shared := embed(posts.VisibilityTeam)
		h := spaTestHandler(e, identity.User{})
		aliceToken, bobToken := e.Session(t, alice.ID), e.Session(t, bob.ID)
		const root = "/t/design" + spaAPI + "media"
		view := root + "/" + img.ID
		for _, path := range []string{root, view} {
			spaGet(t, h, "", path, 401, nil)
		}
		spaGet(t, h, aliceToken, view, 404, nil)
		spaGet(t, h, bobToken, root+"/"+other.ID, 404, nil)
		var empty spaMedia
		spaGet(t, h, aliceToken, root, 200, &empty)
		if empty.Total != 0 || empty.Items == nil || len(empty.Items) != 0 {
			t.Fatalf("team admin saw another user's images: %+v", empty)
		}
		var detail spaMediaView
		spaGet(t, h, bobToken, view, 200, &detail)
		if detail.Image.ID != img.ID || detail.UseTotal != 1 || len(detail.Uses) != 1 || detail.Uses[0].Path != postURL(shared) || detail.Total != 1 || detail.Newer != "" || detail.Older != "" {
			t.Fatalf("wrong visible image or uses: %+v", detail)
		}
		if err := e.Identity.LeaveTeam(t.Context(), bob.ID, team.ID); err != nil {
			t.Fatal(err)
		}
		spaGet(t, h, bobToken, root, 404, nil)
		spaGet(t, h, bobToken, view, 404, nil)
	})
}

func TestSPAMediaLocal(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, e *testkit.Env) {
		user := e.Owner(t, "owner", "Owner")
		owner := e.MediaOwner(user.ID)
		for i := 1; i <= mediaPageSize+1; i++ {
			e.Image(t, owner, i, 2, "Example")
		}
		h := spaTestHandler(e, user)
		const root = spaAPI + "media"
		var page spaMedia
		spaGet(t, h, "", root+"?offset=1", 200, &page)
		if page.Offset != 1 || page.Total != mediaPageSize+1 || page.Limit != mediaPageSize || len(page.Items) != mediaPageSize {
			t.Fatalf("wrong page: %+v", page)
		}
		last := page.Items[len(page.Items)-1]
		var detail spaMediaView
		spaGet(t, h, "", root+"/"+last.ID, 200, &detail)
		if detail.Image != last || detail.Newer != page.Items[len(page.Items)-2].ID || detail.Older != "" || detail.Offset != mediaPageSize || detail.Position != page.Total || detail.Uses == nil {
			t.Fatalf("last image: %+v", detail)
		}
	})
}

func TestSPAMediaDelete(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		user := e.Owner(t, "owner", "Owner")
		img := e.Image(t, e.MediaOwner(user.ID), 5, 3, "Sunset")
		h := spaTestHandler(e, user)
		session := &http.Cookie{Name: "arto_session", Value: e.Session(t, user.ID)}
		call := func(method, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, path, nil)
			r.AddCookie(session)
			for _, c := range cookies {
				r.AddCookie(c)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w
		}
		path := "/media/" + img.ID
		if w := call("GET", path+"/view"); w.Code != 200 || !strings.Contains(w.Body.String(), "/static/spa/") {
			t.Fatalf("viewer document: %d", w.Code)
		}
		redirect := call("POST", path+"/delete")
		if redirect.Code != 303 || redirect.Header().Get("Location") != "/media" {
			t.Fatalf("delete: %d %v", redirect.Code, redirect.Header())
		}
		list := call("GET", "/media", redirect.Result().Cookies()...)
		if list.Code != 200 || !strings.Contains(list.Body.String(), "/static/spa/") || !strings.Contains(list.Body.String(), img.Title()) {
			t.Fatalf("missing delete notice in React document: %d", list.Code)
		}
		if w := call("GET", path+"/view"); w.Code != 404 {
			t.Fatalf("deleted viewer status %d", w.Code)
		}
		spaGet(t, h, session.Value, spaAPI+"media/"+img.ID, 404, nil)
	})
}
