package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
)

const spaAPI = "/_/api/v1/"

func spaTestHandler(env *testkit.Env, owner identity.User) http.Handler {
	opts := Options{Posts: env.Posts, Media: env.Media, Identity: env.Identity, Site: ui.Site{BaseURL: "https://example.com"}}
	mux := http.NewServeMux()
	if !env.Local {
		New(opts).Register(mux)
		return authn.New(env.Identity, authn.Options{}).Middleware(mux)
	}
	RegisterLocal(mux, opts, "arto-dev")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := identity.Membership{Team: identity.Team{ID: env.Team()}, Role: identity.TeamAdmin}
		mux.ServeHTTP(w, r.WithContext(authn.WithLocalOwner(r.Context(), owner, m)))
	})
}

func spaGet(t *testing.T, h http.Handler, token, path string, want int, dest any) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		r.AddCookie(&http.Cookie{Name: "arto_session", Value: token})
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != want || w.Header().Get("Cache-Control") != privateCache || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("%s: expected private JSON %d, got %d %v %.300s", path, want, w.Code, w.Header(), body)
	}
	if token != "" && strings.Contains(body, token) || strings.Contains(body, "@example.com") {
		t.Fatalf("%s exposed session or account data", path)
	}
	if dest == nil {
		dest = &spaError{}
	}
	decoder := json.NewDecoder(w.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dest); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if failure, ok := dest.(*spaError); ok && failure.Error != http.StatusText(want) {
		t.Fatalf("%s: unexpected error response %.300s", path, body)
	}
	return body
}

func TestSPAIsolation(t *testing.T) {
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "admin@example.com", "Admin")
		alice := e.Member(t, admin, "alice@example.com", "Alice")
		bob := e.Member(t, admin, "bob@example.com", "Bob")
		design := e.SharedTeam(t, admin, "Design", alice, bob)
		ops := e.SharedTeam(t, admin, "Ops", alice)
		h := spaTestHandler(e, identity.User{})
		bobToken, adminToken := e.Session(t, bob.ID), e.Session(t, admin.ID)
		author := posts.Actor{UserID: alice.ID, TeamID: design.ID}
		persona := e.Persona(t, alice.ID, "writer", "Writer")
		makePost := func(team string, vis posts.Visibility, status posts.Status, title string) posts.Post {
			t.Helper()
			return e.Post(t, posts.CreateInput{
				Actor: posts.Actor{UserID: alice.ID, TeamID: team}, Persona: persona.Handle,
				Title: title, Status: status, Visibility: vis, BodyMarkdown: "**prose** <script>alert(1)</script>",
			})
		}
		shared := makePost(design.ID, posts.VisibilityTeam, posts.StatusPublished, "Shared document")
		private := makePost(design.ID, posts.VisibilityPrivate, posts.StatusPublished, "Secret document")
		draft := makePost(design.ID, posts.VisibilityTeam, posts.StatusDraft, "Draft document")
		other := makePost(ops.ID, posts.VisibilityTeam, posts.StatusPublished, "Outside document")
		link := makePost(ops.ID, posts.VisibilityLink, posts.StatusPublished, "Linked document")
		for title, visibility := range map[string]posts.Visibility{
			"Hidden document group": posts.VisibilityPrivate,
			"Shared document group": posts.VisibilityTeam,
		} {
			if _, err := e.Posts.ChangeGroup(t.Context(), posts.GroupChange{
				Action: "create", Actor: author, Title: title, Kind: posts.Collection, Visibility: visibility, PostID: shared.ID,
			}); err != nil {
				t.Fatal(err)
			}
		}
		const root = "/t/design" + spaAPI
		for _, path := range []string{
			spaAPI + "session?slug=ops", spaAPI + "session?slug=absent", "/t/ops" + spaAPI + "library",
			"/t/ops" + spaAPI + "recent", "/t/ops" + spaAPI + "search?q=document",
			spaAPI + "artifacts/" + private.ID, spaAPI + "artifacts/" + draft.ID, spaAPI + "artifacts/" + other.ID,
			spaAPI + "artifacts/" + private.ID + "/source", spaAPI + "artifacts/" + draft.ID + "/source",
			spaAPI + "artifacts/" + other.ID + "/source",
		} {
			spaGet(t, h, bobToken, path, 404, nil)
		}
		spaGet(t, h, adminToken, spaAPI+"artifacts/"+shared.ID, 404, nil)
		spaGet(t, h, adminToken, spaAPI+"artifacts/"+shared.ID+"/source", 404, nil)
		spaGet(t, h, adminToken, spaAPI+"session?slug=design", 404, nil)
		for _, path := range []string{"session", "library", "recent", "search", "artifacts/" + link.ID, "artifacts/" + link.ID + "/source"} {
			spaGet(t, h, "", spaAPI+path, 401, nil)
		}
		for _, path := range []string{"session?slug=design", "artifacts/" + shared.ID + "/source"} {
			r := httptest.NewRequest(http.MethodGet, spaAPI+path, nil)
			r.Header.Set("Origin", "https://other.example")
			r.AddCookie(&http.Cookie{Name: "arto_session", Value: bobToken})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 403 || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Cache-Control") != privateCache {
				t.Fatalf("cross-site %s = %d %v", path, w.Code, w.Header())
			}
		}
		for _, p := range []posts.Post{shared, link} {
			var source spaSource
			spaGet(t, h, bobToken, spaAPI+"artifacts/"+p.ID+"/source", 200, &source)
			if len(source.Lines) != 1 || strings.Contains(source.Lines[0].HTML, "<script") {
				t.Fatalf("unsafe or missing source: %+v", source)
			}
		}
		var session spaSession
		spaGet(t, h, bobToken, spaAPI+"session?slug=design", 200, &session)
		if session.TeamID != design.ID || session.Home != "/t/design/" || len(session.Teams) != 2 || !session.TeamsEnabled || session.Admin {
			t.Fatalf("session = %+v", session)
		}
		var library spaLibrary
		var search spaSearch
		var recent spaRecent
		for path, dest := range map[string]any{"library": &library, "search?q=document": &search, "recent": &recent} {
			body := spaGet(t, h, bobToken, root+path, 200, dest)
			for _, secret := range []string{"Hidden document", private.ID, other.ID, draft.ID, link.ID, alice.ID, "prose", "alert(1)"} {
				if strings.Contains(body, secret) {
					t.Errorf("%s leaked %q", path, secret)
				}
			}
		}
		if library.Total != 1 || len(library.Items) != 1 || library.Items[0].ID != shared.ID || library.Items[0].Author != alice.DisplayName ||
			len(library.Items[0].Groups) != 1 || len(search.Groups) != 1 || library.Items[0].Groups[0] != (spaPlace{spaGroup: search.Groups[0], Total: 1}) ||
			search.Total != 1 || len(search.Items) != 1 || search.Items[0].ID != shared.ID || len(recent.Items) != 1 || recent.Items[0].ID != shared.ID {
			t.Fatalf("wrong visible items or groups: %+v %+v %+v", library, search, recent)
		}
		spaGet(t, h, bobToken, root+"library?scope=mine", 200, &library)
		if library.Total != 0 || library.Items == nil || len(library.Items) != 0 {
			t.Fatalf("mine = %+v", library)
		}
		var artifact spaArtifact
		spaGet(t, h, bobToken, spaAPI+"artifacts/"+strings.TrimPrefix(postURL(shared), "/p/"), 200, &artifact)
		if artifact.Order == nil || len(artifact.Order.Groups) != 1 || artifact.Order.Groups[0] != search.Groups[0] || len(artifact.Order.Items) != 1 {
			t.Fatalf("wrong visible reading order: %+v", artifact.Order)
		}
		if artifact.CanEdit || artifact.CanDelete || artifact.CopyURL != "" || artifact.Home != session.Home ||
			artifact.BodyHTML != shared.BodyHTML || artifact.BodyHTML == "" || strings.Contains(artifact.BodyHTML, "<script") {
			t.Fatalf("team reader = %+v", artifact)
		}
		artifact = spaArtifact{}
		spaGet(t, h, bobToken, spaAPI+"artifacts/"+link.ID, 200, &artifact)
		if artifact.CanEdit || artifact.CanDelete || artifact.Order != nil || artifact.Home == "/t/ops/" {
			t.Fatalf("link reader = %+v", artifact)
		}
		bobPost := e.Post(t, posts.CreateInput{Actor: posts.Actor{UserID: bob.ID, TeamID: design.ID},
			Persona: e.Persona(t, bob.ID, "author", "Author").Handle, Visibility: posts.VisibilityTeam, Status: posts.StatusPublished})
		spaGet(t, h, e.Session(t, alice.ID), spaAPI+"artifacts/"+bobPost.ID, 200, &artifact)
		if artifact.CanEdit || !artifact.CanDelete {
			t.Fatalf("team admin = %+v", artifact)
		}
		ownLink := e.Post(t, posts.CreateInput{Actor: posts.Actor{UserID: bob.ID, TeamID: design.ID},
			Persona: bobPost.Persona.Handle, Visibility: posts.VisibilityLink, Status: posts.StatusPublished})
		if err := e.Identity.LeaveTeam(t.Context(), bob.ID, design.ID); err != nil {
			t.Fatal(err)
		}
		spaGet(t, h, bobToken, root+"library", 404, nil)
		spaGet(t, h, bobToken, spaAPI+"artifacts/"+shared.ID, 404, nil)
		spaGet(t, h, bobToken, spaAPI+"artifacts/"+shared.ID+"/source", 404, nil)
		artifact = spaArtifact{}
		spaGet(t, h, bobToken, spaAPI+"artifacts/"+ownLink.ID, 200, &artifact)
		if artifact.CanDelete || artifact.CanEdit || artifact.Order != nil {
			t.Fatalf("former member still has team controls: %+v", artifact)
		}

		if err := e.Identity.SetTeamMemberRole(t.Context(), admin.ID, e.Team(), alice.ID, identity.TeamAdmin); err != nil {
			t.Fatal(err)
		}
		if err := e.Identity.LeaveTeam(t.Context(), admin.ID, e.Team()); err != nil {
			t.Fatal(err)
		}
		spaGet(t, h, adminToken, spaAPI+"session", 200, &session)
		if !session.Admin || session.Home != "/admin" || session.TeamID != "" || session.Teams == nil || len(session.Teams) != 0 {
			t.Fatalf("teamless = %+v", session)
		}
		spaGet(t, h, adminToken, spaAPI+"library", 404, nil)
		spaGet(t, h, adminToken, spaAPI+"artifacts/"+link.ID, 200, &artifact)
		if artifact.Home != "/admin" || artifact.CanEdit || artifact.CanDelete {
			t.Fatalf("teamless link reader = %+v", artifact)
		}
	})
}

func TestSPALibraryAndReader(t *testing.T) {
	t.Run("local", func(t *testing.T) { testkit.Each(t, checkSPALibrary) })
	t.Run("deployed", func(t *testing.T) { testkit.EachDeployed(t, checkSPALibrary) })
}

func checkSPALibrary(t *testing.T, e *testkit.Env) {
	user := e.Owner(t, "owner", "Owner")
	h := spaTestHandler(e, user)
	token := ""
	if !e.Local {
		token = e.Session(t, user.ID)
	}
	var session spaSession
	spaGet(t, h, token, spaAPI+"session", 200, &session)
	if session.Local != e.Local || session.TeamsEnabled || session.Teams == nil || len(session.Teams) != 0 || session.Home != "/" || session.TeamID != e.Team() {
		t.Fatalf("session = %+v", session)
	}
	spaGet(t, h, token, spaAPI+"session?slug=design", 404, nil)
	spaGet(t, h, token, "/t/design"+spaAPI+"library", 404, nil)
	persona := e.Persona(t, user.ID, "agent", "Agent")
	input := posts.CreateInput{
		Actor: e.Actor(user.ID), Persona: persona.Handle, Title: "Bravo", Status: posts.StatusDraft,
		Format: posts.FormatMarkdown, BodyMarkdown: "**Hello**",
	}
	md := e.Post(t, input)
	input.Title, input.Format = "Alpha", posts.FormatPage
	e.Post(t, input)
	input.Title, input.Format = "Charlie", posts.FormatHTML
	input.ArtifactHTML = "<!doctype html><html><head><title>Test</title></head><body><script>window.untrusted = true</script></body></html>"
	html := e.Post(t, input)
	if !e.Local {
		other := e.Owner(t, "other", "Other")
		otherToken := e.Session(t, other.ID)
		spaGet(t, h, otherToken, spaAPI+"artifacts/"+md.ID, 404, nil)
		var otherList spaLibrary
		spaGet(t, h, otherToken, spaAPI+"library?scope=team", 200, &otherList)
		if otherList.Total != 0 || len(otherList.Items) != 0 {
			t.Fatal("teams-off library exposed another author's work")
		}
	}
	spaGet(t, h, token, spaAPI+"library?type=page&type=unknown", 400, nil)
	spaGet(t, h, token, spaAPI+"library?show=series", 400, nil)
	var list spaLibrary
	spaGet(t, h, token, spaAPI+"library?type=markdown&type=page&type=page&sort=title&offset=1&status=draft&visibility=private", 200, &list)
	if list.Total != 2 || list.Offset != 1 || list.Limit != libraryPageSize || len(list.Items) != 1 ||
		list.Items[0].ID != md.ID || list.Items[0].Author != "" || list.Items[0].Groups == nil || list.Items[0].UpdatedAt.IsZero() {
		t.Fatalf("filtered library = %+v", list)
	}
	var got spaArtifact
	spaGet(t, h, token, spaAPI+"artifacts/"+md.ID, 200, &got)
	if !strings.Contains(got.Byline, persona.Name) || !got.CanEdit || !got.CanDelete || got.BodyHTML != md.BodyHTML || got.Path != postURL(md) || got.Version != md.Version || got.Home != "/" ||
		(e.Local && got.CopyURL != "arto-dev://artifact/"+md.ID) || (!e.Local && got.CopyURL != "") {
		t.Fatalf("owner = %+v", got)
	}
	if _, err := e.Posts.ChangeGroup(t.Context(), posts.GroupChange{
		Action: "create", Actor: input.Actor, Title: "Examples", Kind: posts.Series, PostID: html.ID,
	}); err != nil {
		t.Fatal(err)
	}
	body := spaGet(t, h, token, spaAPI+"artifacts/"+html.ID, 200, &got)
	if got.Order == nil || got.Order.Part != 1 || len(got.Order.Items) != 1 || got.Order.Items[0].Path != postURL(html) {
		t.Fatalf("HTML reading order = %+v", got.Order)
	}
	if got.BodyHTML != html.BodyHTML || got.BodyHTML == "" || strings.Contains(body, "untrusted") ||
		!got.HasSource || !got.CanCopy || got.DownloadURL != "/_/source/"+html.ID {
		t.Fatalf("HTML artifact leaked source: %s", body)
	}
}
