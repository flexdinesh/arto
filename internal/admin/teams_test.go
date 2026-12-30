package admin_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

var joinLinkRe = regexp.MustCompile(regexp.QuoteMeta(baseURL) + `/join/([A-Za-z0-9_-]+)`)

// joinToken returns the invitation token in the one-time link page r, and
// checks the page is not stored.
func joinToken(t *testing.T, r response) string {
	t.Helper()
	wantStatus(t, r, http.StatusOK)
	if got := r.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("link page Cache-Control = %q, want no-store", got)
	}
	m := joinLinkRe.FindStringSubmatch(r.body)
	if m == nil {
		t.Fatalf("no join link in the page:\n%s", r.body)
	}
	return m[1]
}

// adminTeam returns the shared team named name as admins see it.
func (f *fixture) adminTeam(t *testing.T, name string) identity.AdminTeam {
	t.Helper()
	teams, err := f.identity.AdminTeams(context.Background(), f.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tm := range teams {
		if tm.Team.Name == name {
			return tm
		}
	}
	t.Fatalf("no team %q in %+v", name, teams)
	return identity.AdminTeam{}
}

// TestTeamProvisioning: an admin creates a team for an existing account,
// which joins at once, or for a new address, which gets the invitation link
// once; renames name and slug; sees every team, the installation team
// included, with counts but never titles; recovery is offered only while the
// team has no enabled team admin; the admin never joins and never sees
// members.
func TestTeamProvisioning(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		member := f.member(t, "mo@example.com", "Mo Member")
		lead := f.member(t, "lee@example.com", "Lee Lead")

		r := f.post(t, "/admin/teams", url.Values{"name": {"  "}, "email": {"olga@example.com"}})
		wantStatus(t, r, http.StatusUnprocessableEntity)
		wantContains(t, r.body, "Team name is required.")

		// An existing account becomes the team admin without a link.
		r = f.post(t, "/admin/teams", url.Values{"name": {"Infra"}, "email": {"Lee@example.com"}})
		infra := f.adminTeam(t, "Infra")
		wantRedirect(t, r, "/admin/teams/"+infra.Team.ID)
		wantNotContains(t, r.body, "/join/")
		if infra.State != identity.TeamActive || infra.EnabledAdmins != 1 || infra.Team.Slug != "infra" {
			t.Fatalf("infra = %+v", infra)
		}
		if m, err := f.identity.MembershipByTeam(ctx, lead.ID, infra.Team.ID); err != nil || !m.IsAdmin() {
			t.Fatalf("lead membership = %+v, %v", m, err)
		}
		wantContains(t, f.get(t, "/admin/teams/"+infra.Team.ID).body, "Created Infra")
		// Users counts memberships: the installation team and Infra.
		users, err := f.identity.Users(ctx, f.admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range users {
			if want := map[string]int{lead.ID: 2, member.ID: 1}[u.ID]; u.ID != f.admin.ID && u.Teams != want {
				t.Errorf("%s teams = %d, want %d", u.Email, u.Teams, want)
			}
		}
		r = f.post(t, "/admin/teams", url.Values{"name": {"Infra two"}, "slug": {"infra"}, "email": {"x@example.com"}})
		wantStatus(t, r, http.StatusUnprocessableEntity)
		wantContains(t, r.body, "Another team already uses this slug")
		wantStatus(t, f.post(t, "/admin/teams", url.Values{"name": {"Infra two"}, "slug": {"Not a slug!"}, "email": {"x@example.com"}}), http.StatusUnprocessableEntity)

		// Renaming changes name and slug; a refused slug keeps the old ones.
		wantRedirect(t, f.post(t, "/admin/teams/"+infra.Team.ID, url.Values{"name": {"Infra ops"}, "slug": {"ops"}}), "/admin/teams/"+infra.Team.ID)
		wantContains(t, f.get(t, "/admin/teams/"+infra.Team.ID).body, "Saved Infra ops")
		if got := f.adminTeam(t, "Infra ops"); got.Team.Slug != "ops" {
			t.Fatalf("renamed = %+v", got)
		}
		wantStatus(t, f.post(t, "/admin/teams/"+infra.Team.ID, url.Values{"name": {"Infra ops"}, "slug": {"Not a slug!"}}), http.StatusUnprocessableEntity)
		if got := f.adminTeam(t, "Infra ops"); got.Team.Slug != "ops" {
			t.Fatalf("refused rename changed the team: %+v", got)
		}

		// Counts, never content: the team's artifact shows as a number only.
		f.env.Persona(t, lead.ID, "lee", "Lee")
		secret := f.env.Post(t, posts.CreateInput{Actor: posts.Actor{UserID: lead.ID, TeamID: infra.Team.ID}, Persona: "lee", Title: "Secret roadmap", Visibility: posts.VisibilityTeam})
		for _, path := range []string{"/admin", "/admin/teams", "/admin/teams/" + infra.Team.ID} {
			r := f.get(t, apiPrefix+path)
			wantStatus(t, r, http.StatusOK)
			wantContains(t, r.body, "Infra ops", `"published":1`)
			wantNotContains(t, r.body, "Secret roadmap", secret.ID, lead.Email, lead.DisplayName)
		}

		// The installation team is listed and can be renamed too.
		inst := f.adminTeam(t, f.env.InstallationTeam(t).Name)
		if !inst.Installation || inst.Team.ID != store.DefaultTeamID {
			t.Fatalf("installation team = %+v", inst)
		}
		wantStatus(t, f.get(t, "/admin/teams/"+inst.Team.ID), http.StatusOK)

		// Anyone else gets an invitation, shown once.
		token := joinToken(t, f.post(t, "/admin/teams", url.Values{"name": {"Platform"}, "email": {"Olga@example.com"}}))
		team := f.adminTeam(t, "Platform")
		if team.State != identity.TeamPending {
			t.Fatalf("team = %+v", team)
		}
		// The link never shows again; the pending admin address is the one
		// email admins see.
		list := f.get(t, apiPrefix+"/admin/teams")
		wantStatus(t, list, http.StatusOK)
		wantContains(t, list.body, "Platform", `"state":"pending"`)
		detail := f.get(t, apiPrefix+"/admin/teams/"+team.Team.ID)
		wantStatus(t, detail, http.StatusOK)
		wantContains(t, detail.body, "olga@example.com", `"canIssue":true`)
		for _, page := range []response{list, detail} {
			wantNotContains(t, page.body, token, "/join/")
		}

		// Olga signs up through it and invites a member: the team is
		// active, and admin pages name neither of them.
		owner, err := f.identity.Signup(ctx, identity.SignupInput{TeamInvite: token, Google: testkit.Google("olga@example.com", "Olga Owner")})
		if err != nil {
			t.Fatal(err)
		}
		_, mt, err := f.identity.InviteToTeam(ctx, owner.ID, team.Team.ID, member.Email, identity.TeamMember)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.identity.AcceptTeamInvite(ctx, member.ID, mt); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/admin/teams", "/admin/teams/" + team.Team.ID} {
			r := f.get(t, apiPrefix+path)
			wantStatus(t, r, http.StatusOK)
			wantContains(t, r.body, `"state":"active"`)
			wantNotContains(t, r.body, owner.Email, owner.DisplayName, member.Email, member.DisplayName)
		}
		wantContains(t, f.get(t, apiPrefix+"/admin/teams/"+team.Team.ID).body, `"canIssue":false`)
		r = f.post(t, "/admin/teams/"+team.Team.ID+"/admin-invite", url.Values{"email": {"admin2@example.com"}})
		wantStatus(t, r, http.StatusUnprocessableEntity)
		wantContains(t, r.body, "This team has an enabled team admin")
		wantNotContains(t, r.body, "/join/")

		// Recovery: with its only team admin disabled the team needs one.
		if err := f.identity.SetDisabled(ctx, f.admin.ID, owner.ID, true); err != nil {
			t.Fatal(err)
		}
		detail = f.get(t, apiPrefix+"/admin/teams/"+team.Team.ID)
		wantContains(t, detail.body, `"enabledAdmins":0`, `"canIssue":true`)
		recovery := joinToken(t, f.post(t, "/admin/teams/"+team.Team.ID+"/admin-invite", url.Values{"email": {member.Email}}))
		inv := f.adminTeam(t, "Platform").AdminInvite
		if inv.Email != member.Email {
			t.Fatalf("admin invite = %+v", inv)
		}

		// Cancelling it stops the link; the team keeps its members.
		wantRedirect(t, f.post(t, "/admin/teams/"+team.Team.ID+"/admin-invite/"+inv.ID+"/revoke", nil), "/admin/teams/"+team.Team.ID)
		wantContains(t, f.get(t, "/admin/teams/"+team.Team.ID).body, "Admin invitation for Platform cancelled")
		if _, err := f.identity.TeamInviteByToken(ctx, recovery); !errors.Is(err, identity.ErrInviteInvalid) {
			t.Errorf("cancelled invitation: %v", err)
		}
		if got := f.adminTeam(t, "Platform"); got.Members != 2 {
			t.Errorf("members after cancel = %d", got.Members)
		}

		// The admin got no membership from any of it (only the installation
		// team's, from setup).
		if ms, err := f.identity.Memberships(ctx, f.admin.ID); err != nil || len(ms) != 1 || ms[0].Team.ID != store.DefaultTeamID {
			t.Errorf("admin teams = %+v, %v", ms, err)
		}
		if _, err := f.identity.MembershipByTeam(ctx, f.admin.ID, team.Team.ID); !errors.Is(err, identity.ErrNotFound) {
			t.Errorf("admin membership = %v", err)
		}
	})
}

// TestTeamRoutesAdminOnly: team routes follow the admin gate: anonymous
// requests go to login, members get the 404, cross-site posts are refused,
// and none of them creates or changes anything. Unknown teams and another
// team's invitation are the 404.
func TestTeamRoutesAdminOnly(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		m := f.member(t, "mia@example.com", "Mia Member")
		ra, err := f.identity.CreateTeam(ctx, f.admin.ID, identity.CreateTeamInput{Name: "Alpha", AdminEmail: "a@example.com"})
		if err != nil {
			t.Fatal(err)
		}
		rb, err := f.identity.CreateTeam(ctx, f.admin.ID, identity.CreateTeamInput{Name: "Beta", AdminEmail: "b@example.com"})
		if err != nil {
			t.Fatal(err)
		}
		a, b, bInv := ra.Team, rb.Team, rb.Invite
		gets := []string{"/admin/teams", "/admin/teams/" + a.ID}
		paths := []string{"/admin/teams", "/admin/teams/" + a.ID, "/admin/teams/" + a.ID + "/admin-invite", "/admin/teams/" + b.ID + "/admin-invite/" + bInv.ID + "/revoke"}
		form := url.Values{"name": {"Gamma"}, "slug": {"gamma"}, "email": {"x@example.com"}}
		untouched := func(who string) {
			t.Helper()
			teams, err := f.identity.AdminTeams(ctx, f.admin.ID)
			invites, names := map[string]string{}, map[string]string{}
			for _, tm := range teams {
				invites[tm.Team.ID] = tm.AdminInvite.Email
				names[tm.Team.ID] = tm.Team.Name + "/" + tm.Team.Slug
			}
			// Two created teams and the installation team.
			if err != nil || len(teams) != 3 || invites[a.ID] != "a@example.com" || invites[b.ID] != "b@example.com" || names[a.ID] != "Alpha/alpha" {
				t.Errorf("%s changed teams: %+v, %v", who, teams, err)
			}
		}

		f.signOut()
		for _, p := range gets {
			r := f.get(t, p)
			if r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Header().Get("Location"), "/login?next=") {
				t.Errorf("anonymous GET %s: %d %q", p, r.Code, r.Header().Get("Location"))
			}
		}
		for _, p := range paths {
			wantRedirect(t, f.post(t, p, form), "/login")
		}
		untouched("anonymous")

		f.signIn(t, m.ID)
		for _, p := range gets {
			r := f.get(t, p)
			wantStatus(t, r, http.StatusNotFound)
			wantNotContains(t, r.body, "Alpha", "a@example.com")
		}
		for _, p := range paths {
			r := f.post(t, p, form)
			wantStatus(t, r, http.StatusNotFound)
			wantNotContains(t, r.body, "/join/")
		}
		untouched("member")

		f.signIn(t, f.admin.ID)
		for _, p := range paths {
			r := f.do(t, http.MethodPost, p, form, map[string]string{"Sec-Fetch-Site": "cross-site"})
			wantStatus(t, r, http.StatusForbidden)
		}
		untouched("cross-site")
		// The invitation must belong to the team in the path.
		wantStatus(t, f.post(t, "/admin/teams/"+a.ID+"/admin-invite/"+bInv.ID+"/revoke", nil), http.StatusNotFound)
		wantStatus(t, f.get(t, "/admin/teams/nosuchteam"), http.StatusNotFound)
		untouched("admin with a mismatched invitation")
	})
}

// TestTeamsOff: with [teams] off the section is gone: accounts carry no team
// count, and every team path is the admin 404.
func TestTeamsOff(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		r := f.get(t, apiPrefix+"/admin/users")
		wantStatus(t, r, http.StatusOK)
		wantNotContains(t, r.body, `"teams":`)
		wantStatus(t, f.get(t, "/admin/teams"), http.StatusNotFound)
		wantStatus(t, f.get(t, "/admin/teams/abc"), http.StatusNotFound)
		r = f.post(t, "/admin/teams", url.Values{"name": {"Platform"}, "email": {"o@example.com"}})
		wantStatus(t, r, http.StatusNotFound)
		wantNotContains(t, r.body, "/join/")
		wantStatus(t, f.post(t, "/admin/teams/"+store.DefaultTeamID, url.Values{"name": {"Renamed"}, "slug": {"renamed"}}), http.StatusNotFound)
		if got := f.env.InstallationTeam(t); got.Name == "Renamed" {
			t.Errorf("renamed with teams off: %+v", got)
		}
	})
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		wantContains(t, f.get(t, apiPrefix+"/admin/users").body, `"teams":1`)
	})
}
