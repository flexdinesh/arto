package account_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
)

var joinLinkRe = regexp.MustCompile(`http://example\.com/join/([A-Za-z0-9_-]+)`)

// joinToken returns the invitation token on the one-time link page res and
// checks the page is not stored.
func joinToken(t *testing.T, res response) string {
	t.Helper()
	wantStatus(t, res, http.StatusOK)
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("link page Cache-Control = %q, want no-store", got)
	}
	m := joinLinkRe.FindStringSubmatch(res.body)
	if m == nil {
		t.Fatalf("no join link on the page:\n%s", res.body)
	}
	return m[1]
}

func (f *fixture) roleIn(t *testing.T, u identity.User, teamID string) identity.TeamRole {
	t.Helper()
	m, err := f.id.MembershipByTeam(context.Background(), u.ID, teamID)
	if errors.Is(err, identity.ErrNotFound) {
		return ""
	}
	if err != nil {
		t.Fatalf("MembershipByTeam: %v", err)
	}
	return m.Role
}

// override is u's own default visibility in teamID ("" for none).
func (f *fixture) override(t *testing.T, u identity.User, teamID string) posts.Visibility {
	t.Helper()
	v, _, err := f.posts.VisibilityOverride(context.Background(), posts.Actor{UserID: u.ID, TeamID: teamID})
	if err != nil {
		t.Fatalf("VisibilityOverride: %v", err)
	}
	return v
}

// TestTeamSettingsGating: the settings of a team answer only its members,
// its admin forms only its admins; everyone else gets the 404 and nothing
// changes. Members see names and roles but never emails or invitations.
func TestTeamSettingsGating(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		admin := f.setupAdmin(t)
		member := f.member(t, admin)
		outsider := f.env.Member(t, admin, "pat@example.com", "Pat Peer")
		inst := f.env.InstallationTeam(t)
		second := f.teamOf(t, admin, "Second", outsider)
		if _, err := f.id.RemoveTeamMember(ctx, admin.ID, inst.ID, outsider.ID, false); err != nil {
			t.Fatal(err)
		}
		f.memberInvite(t, admin, inst.ID, "invitee@example.com")
		roster, err := f.id.TeamRoster(ctx, admin.ID, inst.ID)
		if err != nil || len(roster.Invites) != 1 {
			t.Fatalf("TeamRoster = %+v, %v", roster, err)
		}
		page := "/t/" + inst.Slug + "/settings"
		adminPosts := map[string]url.Values{
			page + "/team":    {"name": {"Taken"}, "slug": {"taken"}, "default_visibility": {"team"}},
			page + "/invites": {"email": {"x@example.com"}, "role": {"admin"}},
			page + "/invites/" + roster.Invites[0].ID + "/revoke":              {},
			page + "/members/" + admin.ID + "/role":                            {"role": {"member"}},
			page + "/members/" + member.ID + "/role":                           {"role": {"admin"}},
			page + "/members/" + admin.ID + "/remove":                          {"delete_private": {"yes"}},
			page + "/members/" + member.ID + "/remove":                         {"delete_private": {"yes"}},
			"/t/" + second.Slug + "/settings/members/" + outsider.ID + "/role": {"role": {"member"}},
		}

		a := f.browser()
		a.login(t, adminEmail, adminPass)
		m := f.browser()
		m.loginGoogle(t, memberProfile())
		o := f.browser()
		o.loginGoogle(t, profile("pat@example.com", "Pat Peer"))

		// The outsider (admin of another team) gets the 404 everywhere.
		wantStatus(t, o.get(t, page), http.StatusNotFound)
		wantStatus(t, o.get(t, page+"/members/"+member.ID+"/remove"), http.StatusNotFound)
		for p, form := range adminPosts {
			if p == "/t/"+second.Slug+"/settings/members/"+outsider.ID+"/role" {
				continue
			}
			wantStatus(t, o.post(t, p, form), http.StatusNotFound)
		}
		wantStatus(t, o.post(t, page+"/defaults", url.Values{"visibility": {"team"}}), http.StatusNotFound)
		wantStatus(t, o.post(t, page+"/leave", url.Values{}), http.StatusNotFound)
		wantStatus(t, o.post(t, page+"/notifications", url.Values{}), http.StatusNotFound)

		// The member sees names and roles, never emails or invitations,
		// and gets the 404 from every admin form.
		res := m.get(t, "/t/"+inst.Slug+"/_/api/v1/settings")
		wantStatus(t, res, http.StatusOK)
		wantBody(t, res, "Ada Admin", "Mo Member")
		wantNoBody(t, res, adminEmail, "invitee@example.com", `"admin":`)
		wantStatus(t, m.get(t, page+"/members/"+admin.ID+"/remove"), http.StatusNotFound)
		for p, form := range adminPosts {
			res := m.post(t, p, form)
			wantStatus(t, res, http.StatusNotFound)
			wantNoBody(t, res, "/join/")
		}

		// The admin of one team gets nothing in another.
		wantStatus(t, a.get(t, "/t/"+second.Slug+"/settings"), http.StatusNotFound)
		wantStatus(t, a.post(t, "/t/"+second.Slug+"/settings/members/"+outsider.ID+"/role", url.Values{"role": {"member"}}), http.StatusNotFound)

		// The only admin can neither step down nor leave.
		wantStatus(t, a.post(t, page+"/members/"+admin.ID+"/role", url.Values{"role": {"member"}}), http.StatusUnprocessableEntity)
		wantStatus(t, a.post(t, page+"/leave", url.Values{}), http.StatusUnprocessableEntity)

		// A member's default names its team only by the path.
		wantRedirect(t, m.post(t, page+"/defaults", url.Values{
			"visibility": {"team"}, "user_id": {admin.ID}, "team_id": {second.ID},
		}), page+"?notice=defaults-saved")
		// A member's notification choice is theirs, in the path's team.
		wantRedirect(t, m.post(t, page+"/notifications", url.Values{"user_id": {admin.ID}}), page+"?notice=team-notifications-saved#notifications")
		if on, err := f.env.Notify.TeamPublishes(ctx, member.ID, inst.ID); err != nil || on {
			t.Errorf("member TeamPublishes = %v, %v; want off", on, err)
		}
		if on, err := f.env.Notify.TeamPublishes(ctx, admin.ID, inst.ID); err != nil || !on {
			t.Errorf("admin TeamPublishes = %v, %v; want on", on, err)
		}

		if f.roleIn(t, admin, inst.ID) != identity.TeamAdmin || f.roleIn(t, member, inst.ID) != identity.TeamMember ||
			f.roleIn(t, outsider, second.ID) != identity.TeamAdmin || f.roleIn(t, outsider, inst.ID) != "" {
			t.Fatal("refused requests changed roles")
		}
		if got := f.env.InstallationTeam(t); got.Name != inst.Name || got.Slug != inst.Slug || got.DefaultVisibility != inst.DefaultVisibility {
			t.Errorf("refused requests changed the team: %+v", got)
		}
		if r, _ := f.id.TeamRoster(ctx, admin.ID, inst.ID); len(r.Invites) != 1 {
			t.Errorf("refused requests changed invitations: %+v", r.Invites)
		}
		if f.override(t, member, inst.ID) != posts.VisibilityTeam || f.override(t, admin, inst.ID) != "" {
			t.Error("defaults changed someone else's override")
		}

		// Signed out goes to log in; a cross-site form is refused.
		wantRedirect(t, f.browser().get(t, page), "/login?next="+url.QueryEscape(page))
		res = a.do(t, http.MethodPost, page+"/leave", url.Values{}, map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"})
		wantStatus(t, res, http.StatusForbidden)
	})
}

// TestRemoveMemberDeletesPrivate: removal deletes the member's private
// artifacts only when asked, in the same transaction; team artifacts stay.
func TestRemoveMemberDeletesPrivate(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		admin := f.setupAdmin(t)
		mo := f.member(t, admin)
		pat := f.env.Member(t, admin, "pat@example.com", "Pat Peer")
		inst := f.env.InstallationTeam(t)
		page := "/t/" + inst.Slug + "/settings"
		in := func(u identity.User) posts.Actor { return posts.Actor{UserID: u.ID, TeamID: inst.ID} }
		post := func(u identity.User, handle string, v posts.Visibility) posts.Post {
			return f.env.Post(t, posts.CreateInput{Actor: in(u), Persona: handle, Title: "t " + string(v), Visibility: v, Status: posts.StatusPublished})
		}
		f.env.Persona(t, mo.ID, "mo", "Mo")
		f.env.Persona(t, pat.ID, "pat", "Pat")
		post(mo, "mo", posts.VisibilityPrivate)
		moTeam := post(mo, "mo", posts.VisibilityTeam)
		post(pat, "pat", posts.VisibilityPrivate)
		private := func(u identity.User) int {
			n, err := f.posts.PrivateCountByAuthor(ctx, in(admin), u.ID)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}

		a := f.browser()
		a.login(t, adminEmail, adminPass)
		wantStatus(t, a.get(t, page+"/members/"+mo.ID+"/remove"), http.StatusOK)

		// The last admin's refusal leaves the membership and the posts.
		if _, err := f.id.RemoveTeamMember(ctx, admin.ID, inst.ID, admin.ID, true); !errors.Is(err, identity.ErrLastTeamAdmin) {
			t.Fatalf("remove last admin = %v", err)
		}

		wantRedirect(t, a.post(t, page+"/members/"+mo.ID+"/remove", url.Values{"delete_private": {"yes"}}), page+"?notice=team-member-removed-private")
		if f.roleIn(t, mo, inst.ID) != "" || private(mo) != 0 {
			t.Errorf("after removal with deletion: role %q, private %d", f.roleIn(t, mo, inst.ID), private(mo))
		}
		if _, err := f.posts.GetReadable(ctx, admin.ID, moTeam.ID); err != nil {
			t.Errorf("team post after removal: %v", err)
		}

		wantRedirect(t, a.post(t, page+"/members/"+pat.ID+"/remove", url.Values{}), page+"?notice=team-member-removed")
		if f.roleIn(t, pat, inst.ID) != "" || private(pat) != 1 {
			t.Errorf("after removal without deletion: role %q, private %d", f.roleIn(t, pat, inst.ID), private(pat))
		}
	})
}

// TestTeamInviteAdminRole: a team admin invites as admin; accepting lands
// on the team library with the admin role.
func TestTeamInviteAdminRole(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		pat := f.env.Member(t, admin, "pat@example.com", "Pat Peer")
		team := f.teamOf(t, admin, "Crew", admin)
		page := "/t/" + team.Slug + "/settings"

		a := f.browser()
		a.login(t, adminEmail, adminPass)
		token := joinToken(t, a.post(t, page+"/invites", url.Values{"email": {"Pat@example.com"}, "role": {"admin"}}))

		p := f.browser()
		p.loginGoogle(t, profile("pat@example.com", "Pat Peer"))
		wantRedirect(t, p.post(t, "/join/"+token, url.Values{}), "/t/"+team.Slug+"/")
		if got := f.roleIn(t, pat, team.ID); got != identity.TeamAdmin {
			t.Errorf("role after accepting = %q", got)
		}
	})
}

// TestTeamSettingsOff: with [teams] off there are no team settings and the
// profile keeps the default visibility; with teams on that moves to each
// team's settings and the v1 paths are gone.
func TestTeamSettingsOff(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{false, true} {
		eachFixture(t, options{teams: on}, func(t *testing.T, f *fixture) {
			f.setupAdmin(t)
			slug := f.env.InstallationTeam(t).Slug
			b := f.browser()
			b.login(t, adminEmail, adminPass)
			if !on {
				wantStatus(t, b.get(t, "/t/"+slug+"/settings"), http.StatusNotFound)
				wantStatus(t, b.post(t, "/t/"+slug+"/settings/leave", url.Values{}), http.StatusNotFound)
				wantStatus(t, b.post(t, "/t/"+slug+"/settings/notifications", url.Values{"publish_push": {"on"}}), http.StatusNotFound)
			}
			wantStatus(t, b.get(t, "/settings/teams"), http.StatusNotFound)
			res := b.post(t, "/settings/posts", url.Values{"default_visibility": {"link"}})
			if on {
				wantStatus(t, res, http.StatusNotFound)
			} else {
				wantRedirect(t, res, "/settings?notice=posts-saved")
			}
		})
	}
}
