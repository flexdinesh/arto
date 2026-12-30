package web_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

// teamWeb is the web fixture with [teams] enabled: alice admins Design with
// bob as a member; dave admins Ops with alice as a member. Everyone but dave
// is also in the installation team ("Default team").
type teamWeb struct {
	fixture
	dave        account
	design, ops identity.Team
}

func newTeamWeb(t *testing.T) teamWeb {
	t.Helper()
	f := teamWeb{fixture: newFixtureWith(t, testkit.Options{Teams: true})}
	user := func(id string) identity.User {
		t.Helper()
		u, err := f.env.Identity.User(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	admin := user(f.adminID)
	ops, err := f.env.Identity.CreateTeam(context.Background(), admin.ID, identity.CreateTeamInput{Name: "Ops", AdminEmail: "dave@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := f.env.Identity.Signup(context.Background(), identity.SignupInput{TeamInvite: ops.Token, Google: testkit.Google("dave@example.com", "Dave Outside")})
	if err != nil {
		t.Fatal(err)
	}
	f.env.Persona(t, u.ID, "claude-ops", "Claude Ops")
	f.dave = account{id: u.ID, name: u.DisplayName, email: u.Email, session: f.env.Session(t, u.ID)}
	f.ops = ops.Team
	f.env.JoinTeam(t, u, f.ops.ID, user(f.alice.id))
	f.design = f.env.SharedTeam(t, admin, "Design", user(f.alice.id), user(f.bob.id))
	return f
}

// teamPost creates a post by a in team with visibility v and status.
func (f teamWeb) teamPost(t *testing.T, a account, team string, v posts.Visibility, status posts.Status, title string) posts.Post {
	t.Helper()
	return f.create(t, posts.CreateInput{Actor: posts.Actor{UserID: a.id, TeamID: team}, Visibility: v, Status: status, Title: title})
}

func (f teamWeb) postAs(t *testing.T, a *account, target string, form url.Values) response {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return f.do(t, a, req)
}

// getWithTeam is getAs carrying the last-team cookie set to teamID.
func (f teamWeb) getWithTeam(t *testing.T, a *account, target, teamID string) response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.AddCookie(&http.Cookie{Name: "arto_team", Value: teamID})
	return f.do(t, a, req)
}

// mainOf is the page's <main> element, without the shell around it.
func mainOf(body string) string {
	if i := strings.Index(body, "<main"); i >= 0 {
		body = body[i:]
	}
	if i := strings.Index(body, "</main>"); i >= 0 {
		body = body[:i]
	}
	return body
}

func wantLocation(t *testing.T, r response, want string) {
	t.Helper()
	r.wantStatus(t, http.StatusSeeOther)
	if got := r.header.Get("Location"); got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
}

// TestTeamIsolation: team pages, artifact pages, actions and thumbnails
// admit only what the read rule allows; a teammate reads but never
// changes; a team admin deletes a teammate's readable artifact.
func TestTeamIsolation(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	pub, draft := posts.StatusPublished, posts.StatusDraft
	shared := f.teamPost(t, f.alice, f.design.ID, posts.VisibilityTeam, pub, "Alice shared")
	linked := f.teamPost(t, f.alice, f.design.ID, posts.VisibilityLink, pub, "Alice linked")
	private := f.teamPost(t, f.alice, f.design.ID, posts.VisibilityPrivate, pub, "Alice private")
	teamDraft := f.teamPost(t, f.alice, f.design.ID, posts.VisibilityTeam, draft, "Alice team draft")
	opsPost := f.teamPost(t, f.dave, f.ops.ID, posts.VisibilityTeam, pub, "Dave ops")
	bobOwn := f.teamPost(t, f.bob, f.design.ID, posts.VisibilityPrivate, draft, "Bob own")
	bobShared := f.teamPost(t, f.bob, f.design.ID, posts.VisibilityTeam, pub, "Bob shared")

	for _, tc := range []struct {
		name   string
		target string
		hidden string
	}{
		{"other team library", "/t/ops/", "Dave ops"},
		{"other team media", "/t/ops/media", ""},
		{"other team new group", "/t/ops/groups/new?kind=series", ""},
		{"add a teammate's private post", "/p/" + private.ID + "/add-to", "Alice private"},
		{"other team search", "/t/ops/_/api/v1/search?q=Dave", "Dave ops"},
		{"other team recent", "/t/ops/_/api/v1/recent", "Dave ops"},
		{"unknown slug", "/t/nope/", ""},
		{"invalid slug", "/t/Nope!/", ""},
		{"other team post", postPath(opsPost), "Dave ops"},
		{"teammate private", postPath(private), "Alice private"},
		{"teammate team draft", postPath(teamDraft), "Alice team draft"},
		{"teammate revisions", "/p/" + shared.ID + "/revisions/1", "Body of Alice shared"},
		{"private thumbnail", "/_/thumbs/" + linkpreview.CardFile(private.ID), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.getAs(t, &f.bob, tc.target)
			r.wantStatus(t, http.StatusNotFound)
			if tc.hidden != "" {
				r.wantNotContains(t, tc.hidden)
			}
		})
	}
	// A non-member's slug and an unknown slug answer the same page.
	if a, b := f.getAs(t, &f.bob, "/t/ops/"), f.getAs(t, &f.bob, "/t/nope/"); a.body != b.body {
		t.Error("non-member and unknown team pages differ")
	}

	// The navigation lists the team's readable artifacts and the reader's own.
	recent := f.getAs(t, &f.bob, "/t/design/_/api/v1/recent")
	recent.wantStatus(t, http.StatusOK)
	recent.wantContains(t, "Alice shared", "Alice linked", "Bob own", "Bob shared")
	recent.wantNotContains(t, "Alice private", "Alice team draft", "Dave ops")

	// A teammate reads a published team post without author controls.
	r := f.getAs(t, &f.bob, "/_/api/v1/artifacts/"+shared.ID)
	r.wantStatus(t, http.StatusOK)
	r.wantContains(t, "Alice shared", f.alice.name, `"canEdit":false`, `"canDelete":false`)
	f.getAs(t, &f.bob, "/_/thumbs/"+linkpreview.CardFile(shared.ID)).wantStatus(t, http.StatusOK)

	// A teammate changes nothing.
	for _, action := range []struct {
		path string
		form url.Values
	}{
		{"/p/" + shared.ID + "/status", url.Values{"status": {"draft"}}},
		{"/p/" + shared.ID + "/visibility", url.Values{"visibility": {"private"}}},
		{"/p/" + shared.ID + "/delete", nil},
	} {
		f.postAs(t, &f.bob, action.path, action.form).wantStatus(t, http.StatusNotFound)
	}
	got, err := f.svc.Get(context.Background(), posts.Actor{UserID: f.alice.id, TeamID: f.design.ID}, shared.ID)
	if err != nil || got.Version != shared.Version || got.Status != pub || got.Visibility != posts.VisibilityTeam {
		t.Fatalf("after teammate actions: %+v, %v", got, err)
	}

	// The team library lists everything bob reads in Design (the rail's
	// Recent too); Mine lists only his.
	r = f.getAs(t, &f.bob, "/t/design/_/api/v1/library")
	r.wantStatus(t, http.StatusOK)
	r.wantContains(t, postPath(shared), postPath(linked), postPath(bobOwn), postPath(bobShared))
	r.wantNotContains(t, postPath(private), postPath(teamDraft), postPath(opsPost))
	r = f.getAs(t, &f.bob, "/t/design/_/api/v1/library?scope=mine")
	r.wantStatus(t, http.StatusOK)
	r.wantContains(t, postPath(bobOwn), postPath(bobShared))
	r.wantNotContains(t, postPath(shared), postPath(linked))

	// Signed out, a team page asks for a login.
	r = f.getAs(t, nil, "/t/design/")
	r.wantStatus(t, http.StatusSeeOther)
	if loc := r.header.Get("Location"); !strings.HasPrefix(loc, "/login") {
		t.Errorf("signed out Location = %q", loc)
	}

	// alice admins Design: she deletes bob's team post.
	wantLocation(t, f.postAs(t, &f.alice, "/p/"+bobShared.ID+"/delete", nil), "/t/design/")
	if _, err := f.svc.GetReadable(context.Background(), f.alice.id, bobShared.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Fatalf("after admin delete: %v", err)
	}
}

func TestTeamMediaActions(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	design := media.Owner{TeamID: f.design.ID, UserID: f.alice.id}
	ops := media.Owner{TeamID: f.ops.ID, UserID: f.alice.id}
	older := f.env.Image(t, design, 2, 2, "First draft")
	f.clock.Advance(time.Minute)
	newer := f.env.Image(t, design, 3, 3, "Design diagram")
	// The same bytes have an independent entry in the other team.
	f.env.Image(t, ops, 3, 3, "Ops diagram")

	view := func(team string, img media.Image) string { return "/t/" + team + "/media/" + img.ID + "/view" }
	f.get(t, view("design", newer)).wantStatus(t, http.StatusOK)
	// An image of the same user's other team and an unknown one are the same 404.
	f.get(t, view("ops", older)).wantStatus(t, http.StatusNotFound)
	f.get(t, "/t/design/media/0123456789abcdef01234567/view").wantStatus(t, http.StatusNotFound)
	wantLocation(t, f.getWithTeam(t, &f.alice, "/media/"+newer.ID+"/view", f.ops.ID), view("ops", newer))
	wantLocation(t, f.postAs(t, &f.alice, "/t/design/media/"+newer.ID+"/delete", nil), "/t/design/media")
	r := f.get(t, "/t/design/_/api/v1/media")
	r.wantContains(t, older.Path())
	r.wantNotContains(t, newer.Path())
	f.get(t, "/t/ops/_/api/v1/media").wantContains(t, newer.Path(), "Ops diagram")
}

// TestTeamHomeRedirect: the plain paths go to the current team: the last
// team visited while still a member, else the first by name; a teamless
// instance admin goes to Admin.
func TestTeamHomeRedirect(t *testing.T) {
	t.Parallel()
	f := newTeamWeb(t)
	wantLocation(t, f.getAs(t, &f.alice, "/"), "/t/default-team/")
	wantLocation(t, f.getAs(t, &f.alice, "/?q=plan"), "/t/default-team/?q=plan")
	if r := f.getAs(t, &f.alice, "/t/ops"); r.status != http.StatusTemporaryRedirect || r.header.Get("Location") != "/t/ops/" {
		t.Errorf("/t/ops = %d %q, want 307 /t/ops/ (ServeMux)", r.status, r.header.Get("Location"))
	}

	r := f.getAs(t, &f.alice, "/t/ops/")
	r.wantStatus(t, http.StatusOK)
	var cookie string
	for _, c := range r.header.Values("Set-Cookie") {
		if strings.HasPrefix(c, "arto_team="+f.ops.ID+";") {
			cookie = c
		}
	}
	if cookie == "" {
		t.Fatalf("no team cookie in %q", r.header.Values("Set-Cookie"))
	}
	wantLocation(t, f.getWithTeam(t, &f.alice, "/", f.ops.ID), "/t/ops/")
	wantLocation(t, f.getWithTeam(t, &f.alice, "/media", f.ops.ID), "/t/ops/media")
	// A team id that is not the user's is only a hint.
	wantLocation(t, f.getWithTeam(t, &f.bob, "/", f.ops.ID), "/t/default-team/")

	if err := f.env.Identity.LeaveTeam(context.Background(), f.alice.id, f.ops.ID); err != nil {
		t.Fatal(err)
	}
	wantLocation(t, f.getWithTeam(t, &f.alice, "/", f.ops.ID), "/t/default-team/")

	admin := account{id: f.adminID, session: f.env.Session(t, f.adminID)}
	if _, err := f.env.DB.Write.ExecContext(t.Context(), `DELETE FROM team_members WHERE user_id = $1`, f.adminID); err != nil {
		t.Fatal(err)
	}
	wantLocation(t, f.getAs(t, &admin, "/"), "/admin")
	wantLocation(t, f.getAs(t, &admin, "/media"), "/admin")
	f.getAs(t, &admin, "/_/api/v1/recent").wantStatus(t, http.StatusNotFound)
}

// TestTeamsOffHidesTeamPages: with [teams] off every /t/ path is the 404
// and the library stays at "/".
func TestTeamsOffHidesTeamPages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.getAs(t, &f.alice, "/t/default-team/").wantStatus(t, http.StatusNotFound)
	f.getAs(t, &f.alice, "/t/default-team/media").wantStatus(t, http.StatusNotFound)
	f.getAs(t, &f.alice, "/t/default-team/_/api/v1/search?q=x").wantStatus(t, http.StatusNotFound)
	f.getAs(t, &f.alice, "/t/default-team/_/api/v1/recent").wantStatus(t, http.StatusNotFound)
	f.getAs(t, &f.alice, "/").wantStatus(t, http.StatusOK)
}
