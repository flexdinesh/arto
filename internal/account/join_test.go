package account_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
)

// teamWith creates a team as admin and returns it with its admin
// invitation token for adminEmail, an address without an account
// (service-issued, as the admin UI will).
func (f *fixture) teamWith(t *testing.T, admin identity.User, name, adminEmail string) (identity.Team, string) {
	t.Helper()
	res, err := f.id.CreateTeam(context.Background(), admin.ID, identity.CreateTeamInput{Name: name, AdminEmail: adminEmail})
	if err != nil || res.Token == "" {
		t.Fatalf("CreateTeam = %+v, %v; want an invitation", res, err)
	}
	return res.Team, res.Token
}

// teamOf creates a team as admin with the existing account owner added as
// its admin.
func (f *fixture) teamOf(t *testing.T, admin identity.User, name string, owner identity.User) identity.Team {
	t.Helper()
	res, err := f.id.CreateTeam(context.Background(), admin.ID, identity.CreateTeamInput{Name: name, AdminEmail: owner.Email})
	if err != nil || res.AddedUserID != owner.ID {
		t.Fatalf("CreateTeam = %+v, %v; want %s added", res, err, owner.ID)
	}
	return res.Team
}

// memberInvite has owner invite email into the team and returns the token.
func (f *fixture) memberInvite(t *testing.T, owner identity.User, teamID, email string) string {
	t.Helper()
	_, token, err := f.id.InviteToTeam(context.Background(), owner.ID, teamID, email, identity.TeamMember)
	if err != nil {
		t.Fatalf("InviteToTeam: %v", err)
	}
	return token
}

// teamless ends every team membership of userID.
func (f *fixture) teamless(t *testing.T, userID string) {
	t.Helper()
	if _, err := f.db.Write.ExecContext(context.Background(), `DELETE FROM team_members WHERE user_id = $1`, userID); err != nil {
		t.Fatal(err)
	}
}

// teams lists userID's memberships other than the installation team (which
// every fixture member joins first): the teams invitations added.
func (f *fixture) teams(t *testing.T, userID string) []identity.Membership {
	t.Helper()
	ms, err := f.id.Memberships(context.Background(), userID)
	if err != nil {
		t.Fatalf("Teams: %v", err)
	}
	var out []identity.Membership
	for _, m := range ms {
		if m.Team.ID != store.DefaultTeamID {
			out = append(out, m)
		}
	}
	return out
}

func (f *fixture) usable(t *testing.T, token string) bool {
	t.Helper()
	_, err := f.id.TeamInviteByToken(context.Background(), token)
	if err != nil && !errors.Is(err, identity.ErrInviteInvalid) && !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("TeamInviteByToken: %v", err)
	}
	return err == nil
}

func joinURL(token string) string { return "/join/" + token }

func joinLoginURL(token string) string { return "/login?next=" + url.QueryEscape(joinURL(token)) }

func wantHeader(t *testing.T, res response, key, want string) {
	t.Helper()
	if got := res.Header.Get(key); got != want {
		t.Errorf("%s %s: %s = %q, want %q", res.Request.Method, res.Request.URL, key, got, want)
	}
}

// An existing account joins through its invitation link: looking changes
// nothing, joining needs a same-origin POST by that signed-in account, the
// account keeps its id and personal library, and the used link only says
// what happened.
func TestJoinExistingAccount(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		admin := f.setupAdmin(t)
		alice := f.env.Member(t, admin, "alice@example.com", "Alice")
		f.env.Persona(t, alice.ID, "alice", "Alice Writes")
		post := f.env.Post(t, posts.CreateInput{Actor: f.env.Actor(alice.ID), Persona: "alice", Title: "Mine"})
		bob := f.env.Member(t, admin, "bob@example.com", "Bob")
		team := f.teamOf(t, admin, "Design crew", bob)
		token := f.memberInvite(t, bob, team.ID, "Alice@Example.com")

		anon := f.browser()
		res := anon.get(t, joinURL(token))
		wantStatus(t, res, http.StatusOK)
		wantHeader(t, res, "Cache-Control", "no-store")
		// same-origin, not no-referrer: browsers send "Origin: null" on a
		// POST from a no-referrer page, which the same-origin check refuses.
		wantHeader(t, res, "Referrer-Policy", "same-origin")
		wantHeader(t, res, "X-Robots-Tag", "noindex")
		wantBody(t, res, "Join Design crew", "alice@example.com", "Member",
			`href="`+joinLoginURL(token)+`"`, `href="/auth/google?join=`+token+`"`)
		wantNoBody(t, res, `<meta property="og:url" content="http://example.com/join`)
		wantStatus(t, anon.do(t, http.MethodHead, joinURL(token), nil, nil), http.StatusOK)
		wantRedirect(t, anon.post(t, joinURL(token), url.Values{}), joinLoginURL(token))
		if !f.usable(t, token) || len(f.teams(t, alice.ID)) != 0 {
			t.Fatal("looking at the invitation used it or added a membership")
		}

		b := f.browser()
		wantRedirect(t, b.google(t, "/auth/google?next="+url.QueryEscape(joinURL(token)), profile("alice@example.com", "Alice")), joinURL(token))
		res = b.get(t, joinURL(token))
		wantStatus(t, res, http.StatusOK)
		wantBody(t, res, "Signed in as", "Join Design crew")
		res = b.do(t, http.MethodPost, joinURL(token), url.Values{}, map[string]string{"Sec-Fetch-Site": "cross-site"})
		wantStatus(t, res, http.StatusForbidden)
		if !f.usable(t, token) {
			t.Fatal("a cross-site POST used the invitation")
		}

		done := "/t/" + team.Slug + "/"
		wantRedirect(t, b.post(t, joinURL(token), url.Values{}), done)
		// An old joined link goes to the team library.
		wantRedirect(t, b.get(t, "/join/done?team="+url.QueryEscape(team.ID)), done)
		ms := f.teams(t, alice.ID)
		if len(ms) != 1 || ms[0].Team.ID != team.ID || ms[0].Role != identity.TeamMember {
			t.Fatalf("memberships = %+v", ms)
		}
		if u := f.user(t, alice.ID); u.ID != alice.ID || u.EmailVerified != alice.EmailVerified {
			t.Fatalf("account changed: %+v", u)
		}
		if _, err := f.posts.Persona(ctx, alice.ID, "alice"); err != nil {
			t.Fatalf("persona: %v", err)
		}
		if _, err := f.posts.Get(ctx, f.env.Actor(alice.ID), post.ID); err != nil {
			t.Fatalf("post: %v", err)
		}

		// Replays: the member is told they are in, nobody else learns the
		// team, and nothing is granted twice.
		res = b.get(t, joinURL(token))
		wantStatus(t, res, http.StatusOK)
		wantBody(t, res, "You’re already in Design crew")
		wantStatus(t, b.post(t, joinURL(token), url.Values{}), http.StatusOK)
		res = f.browser().get(t, joinURL(token))
		wantStatus(t, res, http.StatusGone)
		wantBody(t, res, "Invitation already accepted")
		wantNoBody(t, res, "Design crew")
		if len(f.teams(t, alice.ID)) != 1 {
			t.Fatal("replay granted again")
		}
	})
}

// Someone without an account signs up through a member invitation
// (password or Google): the signup uses it, joins the team and lands on the
// team library signed in.
func TestJoinNewAccount(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		alice := f.env.Member(t, admin, "alice@example.com", "Alice")
		team := f.teamOf(t, admin, "Crew", alice)
		wantStatus(t, f.browser().get(t, "/signup"), http.StatusForbidden)

		token := f.memberInvite(t, alice, team.ID, "new@example.com")
		b := f.browser()
		res := b.get(t, joinURL(token))
		wantBody(t, res, `href="`+joinURL(token)+`/signup"`)
		res = b.get(t, joinURL(token)+"/signup")
		wantStatus(t, res, http.StatusOK)
		wantBody(t, res, "new@example.com", "Crew", `href="`+joinLoginURL(token)+`"`)
		wantNoBody(t, res, `action="/signup"`)

		form := url.Values{"email": {"other@example.com"}, "display_name": {"New"}, "password": {"new person password"}}
		res = b.post(t, joinURL(token)+"/signup", form)
		wantStatus(t, res, http.StatusUnprocessableEntity)
		wantBody(t, res, "different email address")
		form.Set("email", "new@example.com")
		done := "/t/" + team.Slug + "/"
		res = b.post(t, joinURL(token)+"/signup", form)
		wantRedirect(t, res, done)
		sessionCookie(t, res)
		u, ok := f.userByEmail(t, admin, "new@example.com")
		if !ok || u.EmailVerified || f.usable(t, token) {
			t.Fatalf("after signup: user %+v (%v), invitation usable %v", u, ok, f.usable(t, token))
		}
		if ms := f.teams(t, u.ID); len(ms) != 1 || ms[0].Team.ID != team.ID || ms[0].Role != identity.TeamMember {
			t.Fatalf("memberships = %+v", ms)
		}
		wantRedirect(t, b.get(t, joinURL(token)+"/signup"), joinURL(token))

		// Google: a new Google account signs up through the invitation;
		// the wrong Google account creates nothing.
		gToken := f.memberInvite(t, alice, team.ID, "gail@example.com")
		g := f.browser()
		res = g.google(t, "/auth/google?join="+gToken, profile("wrong@example.com", "Wrong"))
		wantStatus(t, res, http.StatusForbidden)
		if _, ok := f.userByEmail(t, admin, "wrong@example.com"); ok {
			t.Fatal("wrong Google account got an account")
		}
		res = g.google(t, "/auth/google?join="+gToken, profile("gail@example.com", "Gail"))
		wantRedirect(t, res, done)
		sessionCookie(t, res)
		gail, ok := f.userByEmail(t, admin, "gail@example.com")
		if !ok || !gail.EmailVerified || len(f.teams(t, gail.ID)) != 1 || f.usable(t, gToken) {
			t.Fatalf("Google signup through the invitation: %+v (%v)", gail, ok)
		}

		// A password account with the invited address (email unverified)
		// logs in with the return path and joins; its Google account is
		// never linked by email.
		pat, err := f.id.PasswordSignup(context.Background(), identity.PasswordSignupInput{
			Email: "pat@example.com", DisplayName: "Pat", Password: "pat password 12", TeamInvite: f.invite(t, admin, "pat@example.com"),
		})
		if err != nil {
			t.Fatal(err)
		}
		pToken := f.memberInvite(t, alice, team.ID, "pat@example.com")
		res = f.browser().google(t, "/auth/google?join="+pToken, profile("pat@example.com", "Pat"))
		wantStatus(t, res, http.StatusConflict)
		wantBody(t, res, `href="`+joinLoginURL(pToken)+`"`)
		p := f.browser()
		res = p.post(t, "/login", url.Values{"email": {"pat@example.com"}, "password": {"pat password 12"}, "next": {joinURL(pToken)}})
		wantRedirect(t, res, joinURL(pToken))
		wantRedirect(t, p.post(t, joinURL(pToken), url.Values{}), done)
		if u := f.user(t, pat.ID); u.EmailVerified || len(f.teams(t, pat.ID)) != 1 {
			t.Fatalf("pat after joining: %+v", u)
		}
	})
}

// Signed in as another account, the invitation offers switching account
// back to it, and joining is refused without using it.
func TestJoinWrongAccount(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		_, token := f.teamWith(t, admin, "Crew", "carol@example.com")

		b := f.browser()
		b.login(t, adminEmail, adminPass)
		res := b.get(t, joinURL(token))
		wantStatus(t, res, http.StatusOK)
		wantBody(t, res, "This invitation is for carol@example.com", `action="/logout"`, `name="next" value="`+joinURL(token)+`"`)
		wantStatus(t, b.post(t, joinURL(token), url.Values{}), http.StatusForbidden)
		if !f.usable(t, token) || len(f.teams(t, admin.ID)) != 0 {
			t.Fatal("the wrong account used the invitation")
		}
		wantRedirect(t, b.post(t, "/logout", url.Values{"next": {joinURL(token)}}), joinLoginURL(token))
		wantRedirect(t, f.browser().post(t, "/logout", url.Values{"next": {"//evil.example"}}), "/login")
	})
}

// Expired, cancelled, unknown and other kinds of tokens say so, naming no
// team; a disabled account cannot join; a token joins only its own team.
func TestJoinDeadLinks(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		admin := f.setupAdmin(t)
		alice := f.env.Member(t, admin, "alice@example.com", "Alice")
		carol := f.env.Member(t, admin, "carol@example.com", "Carol")
		teamA := f.teamOf(t, admin, "Team A", alice)
		_, tokenB := f.teamWith(t, admin, "Team B", "bob@example.com")

		cancelled := f.memberInvite(t, alice, teamA.ID, "carol@example.com")
		replacement := f.memberInvite(t, alice, teamA.ID, "carol@example.com")
		late := f.memberInvite(t, alice, teamA.ID, "late@example.com")

		b := f.browser()
		for _, c := range []struct{ name, token, want string }{
			{"replaced", cancelled, "Invitation not valid"},
			{"unknown", "nope", "Invitation not valid"},
		} {
			res := b.get(t, joinURL(c.token))
			wantStatus(t, res, http.StatusGone)
			wantBody(t, res, c.want)
			wantNoBody(t, res, "Team A")
		}
		// An old signup link goes to its invitation.
		wantRedirect(t, b.get(t, "/signup?invite="+tokenB), joinURL(tokenB))

		// Carol's link joins only Team A, once.
		c := f.browser()
		c.loginGoogle(t, profile("carol@example.com", "Carol"))
		wantRedirect(t, c.post(t, joinURL(replacement), url.Values{}), "/t/"+teamA.Slug+"/")
		if ms := f.teams(t, carol.ID); len(ms) != 1 || ms[0].Team.ID != teamA.ID {
			t.Fatalf("carol memberships = %+v", ms)
		}

		f.clock.Advance(identity.InviteTTL)
		res := b.get(t, joinURL(late))
		wantStatus(t, res, http.StatusGone)
		wantBody(t, res, "Invitation expired")

		// A disabled account cannot sign in to accept.
		dToken := f.memberInvite(t, alice, teamA.ID, "dan@example.com")
		dan := f.env.Member(t, admin, "dan@example.com", "Dan")
		if err := f.id.SetDisabled(ctx, admin.ID, dan.ID, true); err != nil {
			t.Fatal(err)
		}
		res = f.browser().google(t, "/auth/google?join="+dToken, profile("dan@example.com", "Dan"))
		wantStatus(t, res, http.StatusForbidden)
		wantBody(t, res, "Account disabled")
		if !f.usable(t, dToken) {
			t.Fatal("disabled account used the invitation")
		}
	})
}

// Old joined links redirect only into the session user's own team.
func TestJoinedIsolation(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		alice := f.env.Member(t, admin, "alice@example.com", "Alice")
		bob := f.env.Member(t, admin, "bob@example.com", "Bob")
		mine := f.teamOf(t, admin, "Mine", alice)
		theirs := f.teamOf(t, admin, "Theirs", bob)

		b := f.browser()
		b.loginGoogle(t, profile("alice@example.com", "Alice"))
		for _, team := range []string{theirs.ID, "nope", ""} {
			res := b.get(t, "/join/done?team="+url.QueryEscape(team))
			wantStatus(t, res, http.StatusNotFound)
			wantNoBody(t, res, "Theirs")
		}
		wantRedirect(t, b.get(t, "/join/done?team="+url.QueryEscape(mine.ID)), "/t/"+mine.Slug+"/")
		wantRedirect(t, f.browser().get(t, "/join/done?team="+url.QueryEscape(mine.ID)),
			"/login?next="+url.QueryEscape("/join/done?team="+mine.ID))
	})
}

// With [teams] off the installation team's invitations work (signing up
// joins it), other teams' are not found, and an account without team access
// signs in only by following an invitation, which it then joins.
func TestJoinTeamsOff(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		admin := f.setupAdmin(t)
		token := f.invite(t, admin, "new@example.com")
		b := f.browser()
		wantBody(t, b.get(t, joinURL(token)), "Join "+f.env.InstallationTeam(t).Name)
		res := b.post(t, joinURL(token)+"/signup", url.Values{"email": {"new@example.com"}, "display_name": {"N"}, "password": {"n person password"}})
		wantRedirect(t, res, "/")
		wantRedirect(t, b.get(t, "/join/done?team=default"), "/")

		// A team left dormant by turning [teams] off.
		if _, err := f.db.Write.ExecContext(ctx, `INSERT INTO teams (id, slug, name, default_visibility, created_at, updated_at)
			VALUES ('dormant', 'dormant', 'Dormant', 'private', $1, $1)`, f.db.TimeArg(f.clock.Now())); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Write.ExecContext(ctx, `INSERT INTO team_invites (id, token_hash, team_id, role, email_normalized, created_by, created_at, expires_at)
			VALUES ('d', $1, 'dormant', 'member', 'd@example.com', $2, $3, $4)`, identity.SessionKey("dormant-token"), admin.ID,
			f.db.TimeArg(f.clock.Now()), f.db.TimeArg(f.clock.Now().Add(identity.InviteTTL))); err != nil {
			t.Fatal(err)
		}
		c := f.browser()
		wantStatus(t, c.get(t, joinURL("dormant-token")), http.StatusNotFound)
		wantStatus(t, c.get(t, joinURL("dormant-token")+"/signup"), http.StatusNotFound)
		wantStatus(t, c.post(t, joinURL("dormant-token")+"/signup", url.Values{"email": {"d@example.com"}, "display_name": {"D"}, "password": {"d person password"}}), http.StatusNotFound)
		wantStatus(t, b.get(t, "/join/done?team=dormant"), http.StatusNotFound)

		// Without team access, logging in is refused unless it follows an
		// invitation for the account.
		pat, err := f.id.PasswordSignup(ctx, identity.PasswordSignupInput{
			Email: "pat@example.com", DisplayName: "Pat", Password: "pat password 12", TeamInvite: f.invite(t, admin, "pat@example.com"),
		})
		if err != nil {
			t.Fatal(err)
		}
		f.teamless(t, pat.ID)
		creds := url.Values{"email": {"pat@example.com"}, "password": {"pat password 12"}}
		res = f.browser().post(t, "/login", creds)
		wantStatus(t, res, http.StatusForbidden)
		wantBody(t, res, "no team access")
		wantNoSession(t, res)
		creds.Set("next", joinURL(f.invite(t, admin, "other@example.com")))
		wantStatus(t, f.browser().post(t, "/login", creds), http.StatusForbidden)
		creds.Set("next", joinURL(f.invite(t, admin, "pat@example.com")))
		p := f.browser()
		res = p.post(t, "/login", creds)
		wantRedirect(t, res, "/")
		sessionCookie(t, res)
	})
}
