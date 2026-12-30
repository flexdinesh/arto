package identity_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

// Team slugs: lowercase letters, digits and single hyphens, starting with a
// letter, 2 to 40 characters, never a reserved word; an empty input is
// derived from the team name.
func TestTeamSlugRules(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw, name, want string // want "" = invalid
	}{
		{"design", "", "design"},
		{"ops-2", "", "ops-2"},
		{"  Design-Crew ", "", "design-crew"},
		{"x", "", ""},
		{strings.Repeat("a", 40), "", strings.Repeat("a", 40)},
		{strings.Repeat("a", 41), "", ""},
		{"2crew", "", ""},
		{"crew--ops", "", ""},
		{"crew-", "", ""},
		{"-crew", "", ""},
		{"crew_ops", "", ""},
		{"", "Default team", "default-team"},
		{"", "  Ünïcode & Co. 2026! ", "n-code-co-2026"},
		{"", "42 Crew", "crew"},
		{"", "!!", ""},
		{"", "Admin", ""},
		{"", strings.Repeat("ab ", 30), strings.Repeat("ab-", 13) + "a"},
	} {
		got, err := identity.ParseTeamSlug(tc.raw, tc.name)
		if tc.want == "" {
			var ve *identity.ValidationError
			if !errors.As(err, &ve) || ve.Field != "slug" || ve.Message != identity.TeamSlugMessage {
				t.Errorf("ParseTeamSlug(%q, %q) = %q, %v; want slug validation error", tc.raw, tc.name, got, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ParseTeamSlug(%q, %q) = %q, %v; want %q", tc.raw, tc.name, got, err, tc.want)
		}
	}
	for _, w := range identity.ReservedTeamSlugs {
		if identity.ValidTeamSlug(w) {
			t.Errorf("reserved %q is valid", w)
		}
		if got := identity.DeriveTeamSlug(w); got != "" {
			t.Errorf("DeriveTeamSlug(%q) = %q, want none", w, got)
		}
	}
}

// Membership reads answer only for an enabled member of an active team:
// another team, an unknown or dormant team, a disabled user and the empty
// cases reveal nothing.
func TestMembershipIsolation(t *testing.T) {
	t.Parallel()
	eachFixture(t, teamsOn, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		alice := f.member(t, admin, "alice@example.com")
		bob := f.member(t, admin, "bob@example.com")
		carol := f.member(t, admin, "carol@example.com")
		mine := f.team(t, admin, "Mine", alice)
		theirs := f.team(t, admin, "Theirs", bob)
		f.join(t, alice, mine.ID, bob)
		f.join(t, alice, mine.ID, carol)
		if err := f.svc.SetDisabled(ctx, admin.ID, carol.ID, true); err != nil {
			t.Fatal(err)
		}

		bySlug := func(svc *identity.Service, user, slug string) error {
			_, err := svc.MembershipBySlug(ctx, user, slug)
			return err
		}
		byTeam := func(svc *identity.Service, user, team string) error {
			_, err := svc.MembershipByTeam(ctx, user, team)
			return err
		}
		roster := func(svc *identity.Service, user, team string) error {
			_, err := svc.TeamRoster(ctx, user, team)
			return err
		}
		off := f.otherService()
		for _, c := range []struct {
			name  string
			err   error
			want  error
			field string
		}{
			{"other team by slug", bySlug(f.svc, alice.ID, theirs.Slug), identity.ErrNotFound, ""},
			{"other team by id", byTeam(f.svc, alice.ID, theirs.ID), identity.ErrNotFound, ""},
			{"other team roster", roster(f.svc, alice.ID, theirs.ID), identity.ErrNotFound, ""},
			{"unknown slug", bySlug(f.svc, alice.ID, "nope"), identity.ErrNotFound, ""},
			{"unknown team", byTeam(f.svc, alice.ID, "nope"), identity.ErrNotFound, ""},
			{"member on admin op", f.svc.RevokeTeamInvite(ctx, bob.ID, mine.ID, "x"), identity.ErrTeamAdminRequired, ""},
			{"empty user roster", roster(f.svc, "", mine.ID), nil, "user"},
			{"empty team roster", roster(f.svc, alice.ID, ""), identity.ErrNotFound, ""},
			{"disabled user by slug", bySlug(f.svc, carol.ID, mine.Slug), identity.ErrNotFound, ""},
			{"disabled user by id", byTeam(f.svc, carol.ID, mine.ID), identity.ErrNotFound, ""},
			{"empty user by slug", bySlug(f.svc, "", mine.Slug), nil, "user"},
			{"empty user by id", byTeam(f.svc, "", mine.ID), nil, "user"},
			{"empty slug", bySlug(f.svc, alice.ID, ""), nil, "team"},
			{"empty team", byTeam(f.svc, alice.ID, ""), nil, "team"},
			{"teams off: dormant team by id", byTeam(off, alice.ID, mine.ID), identity.ErrNotFound, ""},
			{"teams off: dormant team by slug", bySlug(off, alice.ID, mine.Slug), identity.ErrNotFound, ""},
		} {
			if c.field != "" {
				var ve *identity.ValidationError
				if !errors.As(c.err, &ve) || ve.Field != c.field {
					t.Errorf("%s = %v, want validation error on %s", c.name, c.err, c.field)
				}
				continue
			}
			if !errors.Is(c.err, c.want) {
				t.Errorf("%s = %v, want %v", c.name, c.err, c.want)
			}
		}

		if m, err := f.svc.MembershipBySlug(ctx, alice.ID, mine.Slug); err != nil || m.Team.ID != mine.ID || !m.IsAdmin() {
			t.Fatalf("own MembershipBySlug = %+v, %v", m, err)
		}
		names := func(svc *identity.Service, user string) []string {
			t.Helper()
			ms, err := svc.Memberships(ctx, user)
			if err != nil {
				t.Fatalf("Memberships: %v", err)
			}
			var out []string
			for _, m := range ms {
				out = append(out, m.Team.Name)
			}
			return out
		}
		if got := strings.Join(names(f.svc, alice.ID), ","); got != "Default team,Mine" {
			t.Errorf("Memberships = %s", got)
		}
		if got := names(f.svc, carol.ID); len(got) != 0 {
			t.Errorf("disabled Memberships = %v", got)
		}
		_, err := f.svc.Memberships(ctx, "")
		assertValidation(t, err, "user")

		// With teams off only the installation team is active.
		if got := strings.Join(names(off, alice.ID), ","); got != "Default team" {
			t.Errorf("teams off Memberships = %s", got)
		}
		if m, err := off.MembershipByTeam(ctx, alice.ID, store.DefaultTeamID); err != nil || m.Role != identity.TeamMember {
			t.Errorf("teams off installation membership = %+v, %v", m, err)
		}
	})
}

// Creating a team adds an existing account as its admin directly and
// invites a new one; only instance admins create teams, slugs are unique.
func TestCreateTeam(t *testing.T) {
	t.Parallel()
	eachFixture(t, teamsOn, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		alice := f.member(t, admin, "alice@example.com")
		gone := f.member(t, admin, "gone@example.com")
		if err := f.svc.SetDisabled(ctx, admin.ID, gone.ID, true); err != nil {
			t.Fatal(err)
		}
		create := func(actor string, in identity.CreateTeamInput) (identity.CreateTeamResult, error) {
			return f.svc.CreateTeam(ctx, actor, in)
		}

		res, err := create(admin.ID, identity.CreateTeamInput{Name: "  Design Crew! ", AdminEmail: "Alice@Example.com"})
		if err != nil || res.AddedUserID != alice.ID || res.Token != "" || res.Invite.ID != "" ||
			res.Team.Name != "Design Crew!" || res.Team.Slug != "design-crew" || res.Team.DefaultVisibility != "private" {
			t.Fatalf("CreateTeam existing admin = %+v, %v", res, err)
		}
		if m, err := f.svc.MembershipByTeam(ctx, alice.ID, res.Team.ID); err != nil || !m.IsAdmin() {
			t.Fatalf("added admin membership = %+v, %v", m, err)
		}
		if n := f.count(t, `SELECT count(*) FROM team_invites WHERE team_id = $1`, res.Team.ID); n != 0 {
			t.Errorf("direct add left %d invitations", n)
		}
		_, err = f.svc.MembershipByTeam(ctx, admin.ID, res.Team.ID)
		assertIs(t, err, identity.ErrNotFound)

		invited, err := create(admin.ID, identity.CreateTeamInput{Name: "Ops", Slug: " Ops-1 ", AdminEmail: "new@example.com"})
		if err != nil || invited.AddedUserID != "" || invited.Token == "" || invited.Team.Slug != "ops-1" ||
			invited.Invite.Role != identity.TeamAdmin || invited.Invite.Email != "new@example.com" {
			t.Fatalf("CreateTeam new admin = %+v, %v", invited, err)
		}
		u, err := f.svc.Signup(ctx, identity.SignupInput{TeamInvite: invited.Token, Google: testkit.Google("new@example.com", "New")})
		if err != nil {
			t.Fatalf("Signup with admin invitation: %v", err)
		}
		if m, err := f.svc.MembershipByTeam(ctx, u.ID, invited.Team.ID); err != nil || !m.IsAdmin() {
			t.Fatalf("invited admin membership = %+v, %v", m, err)
		}

		teams := f.count(t, `SELECT count(*) FROM teams`)
		_, err = create(admin.ID, identity.CreateTeamInput{Name: "Gone", AdminEmail: gone.Email})
		assertIs(t, err, identity.ErrDisabled)
		_, err = create(alice.ID, identity.CreateTeamInput{Name: "Mine", AdminEmail: alice.Email})
		assertIs(t, err, identity.ErrForbidden)
		_, err = create(admin.ID, identity.CreateTeamInput{Name: "Design crew", AdminEmail: alice.Email})
		assertIs(t, err, identity.ErrTeamSlugTaken)
		_, err = create(admin.ID, identity.CreateTeamInput{Name: "Bad", Slug: "admin", AdminEmail: alice.Email})
		assertValidation(t, err, "slug")
		_, err = create(admin.ID, identity.CreateTeamInput{Name: " ", AdminEmail: alice.Email})
		assertValidation(t, err, "name")
		_, err = create(admin.ID, identity.CreateTeamInput{Name: "Mail", AdminEmail: "nope"})
		assertValidation(t, err, "email")
		_, err = f.otherService().CreateTeam(ctx, admin.ID, identity.CreateTeamInput{Name: "Off", AdminEmail: alice.Email})
		assertIs(t, err, identity.ErrTeamsDisabled)
		if n := f.count(t, `SELECT count(*) FROM teams`); n != teams {
			t.Errorf("refused creations left teams: %d, want %d", n, teams)
		}
	})
}

// Team admins change a team's name, slug and default visibility; instance
// admins only its name and slug; members and outsiders nothing.
func TestUpdateTeam(t *testing.T) {
	t.Parallel()
	eachFixture(t, teamsOn, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		alice := f.member(t, admin, "alice@example.com")
		bob := f.member(t, admin, "bob@example.com")
		carol := f.member(t, admin, "carol@example.com")
		crew := f.team(t, admin, "Crew", alice)
		f.team(t, admin, "Other", carol)
		f.join(t, alice, crew.ID, bob)
		str := func(s string) *string { return &s }

		got, err := f.svc.UpdateTeam(ctx, alice.ID, crew.ID, identity.TeamUpdate{Name: str(" Crew 2 "), Slug: str("crew-2"), DefaultVisibility: str("team")})
		if err != nil || got.Name != "Crew 2" || got.Slug != "crew-2" || got.DefaultVisibility != "team" || got.ID != crew.ID {
			t.Fatalf("team admin UpdateTeam = %+v, %v", got, err)
		}
		if m, err := f.svc.MembershipBySlug(ctx, bob.ID, "crew-2"); err != nil || m.Team != got {
			t.Fatalf("after update = %+v, %v; want %+v", m.Team, err, got)
		}
		_, err = f.svc.UpdateTeam(ctx, alice.ID, crew.ID, identity.TeamUpdate{DefaultVisibility: str("link")})
		assertValidation(t, err, "default_visibility")
		_, err = f.svc.UpdateTeam(ctx, alice.ID, crew.ID, identity.TeamUpdate{Slug: str("other")})
		assertIs(t, err, identity.ErrTeamSlugTaken)

		if got, err := f.svc.UpdateTeam(ctx, admin.ID, crew.ID, identity.TeamUpdate{Name: str("Renamed")}); err != nil || got.Name != "Renamed" {
			t.Fatalf("instance admin rename = %+v, %v", got, err)
		}
		_, err = f.svc.UpdateTeam(ctx, admin.ID, crew.ID, identity.TeamUpdate{DefaultVisibility: str("private")})
		assertIs(t, err, identity.ErrTeamAdminRequired)
		_, err = f.svc.UpdateTeam(ctx, bob.ID, crew.ID, identity.TeamUpdate{Name: str("Mine")})
		assertIs(t, err, identity.ErrTeamAdminRequired)
		_, err = f.svc.UpdateTeam(ctx, carol.ID, crew.ID, identity.TeamUpdate{Name: str("Mine")})
		assertIs(t, err, identity.ErrNotFound)
		_, err = f.svc.UpdateTeam(ctx, carol.ID, crew.ID, identity.TeamUpdate{DefaultVisibility: str("private")})
		assertIs(t, err, identity.ErrNotFound)
		_, err = f.otherService().UpdateTeam(ctx, alice.ID, crew.ID, identity.TeamUpdate{Name: str("Off")})
		assertIs(t, err, identity.ErrTeamsDisabled)
		if m, err := f.svc.MembershipByTeam(ctx, alice.ID, crew.ID); err != nil || m.Team.Name != "Renamed" || m.Team.DefaultVisibility != "team" {
			t.Fatalf("refused updates changed the team: %+v, %v", m.Team, err)
		}
	})
}

// Signing up through a team invitation, with a password or Google, uses it
// and adds the membership with its role in the signup's transaction; a
// refused signup leaves it usable.
func TestInviteSignupJoinsTeam(t *testing.T) {
	t.Parallel()
	methods := map[string]func(svc *identity.Service, email, token string) (identity.User, error){
		"password": func(svc *identity.Service, email, token string) (identity.User, error) {
			return svc.PasswordSignup(context.Background(), identity.PasswordSignupInput{
				Email: email, DisplayName: "New", Password: "new password 12", TeamInvite: token,
			})
		},
		"google": func(svc *identity.Service, email, token string) (identity.User, error) {
			return svc.Signup(context.Background(), identity.SignupInput{TeamInvite: token, Google: testkit.Google(email, "New")})
		},
	}
	for name, signup := range methods {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eachFixture(t, teamsOn, func(t *testing.T, f fixture) {
				ctx := context.Background()
				admin := f.setup(t)
				alice := f.member(t, admin, "alice@example.com")
				crew := f.team(t, admin, "Crew", alice)
				invite := func(email string, role identity.TeamRole) string {
					t.Helper()
					_, token, err := f.svc.InviteToTeam(ctx, alice.ID, crew.ID, email, role)
					if err != nil {
						t.Fatalf("InviteToTeam: %v", err)
					}
					return token
				}
				users := func() int { return f.count(t, `SELECT count(*) FROM users`) }

				_, err := signup(f.svc, "x@example.com", "")
				assertIs(t, err, identity.ErrInviteRequired)

				token := invite("dave@example.com", identity.TeamAdmin)
				before := users()
				_, err = signup(f.svc, "carol@example.com", token)
				assertIs(t, err, identity.ErrInviteEmail)
				// A taken email or linked Google account does not use it.
				taken := invite(adminEmail, identity.TeamMember)
				_, err = signup(f.svc, adminEmail, taken)
				assertIs(t, err, identity.ErrEmailTaken)
				if users() != before || !f.inviteActive(t, token) || !f.inviteActive(t, taken) {
					t.Fatal("refused signups changed accounts or invitations")
				}
				// A set-password link is no team invitation.
				_, link, _, err := f.svc.PasswordResetLink(ctx, admin.ID, alice.ID)
				if err != nil {
					t.Fatal(err)
				}
				_, err = signup(f.svc, alice.Email, link)
				assertIs(t, err, identity.ErrInviteInvalid)

				dave, err := signup(f.svc, "Dave@Example.com", token)
				if err != nil {
					t.Fatalf("signup: %v", err)
				}
				if dave.Role != identity.RoleMember {
					t.Errorf("new account = %+v", dave)
				}
				if m, err := f.svc.MembershipByTeam(ctx, dave.ID, crew.ID); err != nil || !m.IsAdmin() {
					t.Fatalf("membership = %+v, %v", m, err)
				}
				// A shared-team signup joins only the invitation's team.
				if _, err := f.svc.MembershipByTeam(ctx, dave.ID, store.DefaultTeamID); !errors.Is(err, identity.ErrNotFound) {
					t.Fatalf("installation membership err = %v, want ErrNotFound", err)
				}
				_, err = f.svc.TeamInviteByToken(ctx, token)
				assertIs(t, err, identity.ErrTeamInviteUsed)
				_, err = signup(f.svc, "dave2@example.com", token)
				assertIs(t, err, identity.ErrTeamInviteUsed)

				// An installation-team invitation joins only that team.
				erin, err := signup(f.svc, "erin@example.com", f.invite(t, admin, "erin@example.com"))
				if err != nil {
					t.Fatalf("installation signup: %v", err)
				}
				if ms, err := f.svc.Memberships(ctx, erin.ID); err != nil || len(ms) != 1 || ms[0].Team.ID != store.DefaultTeamID || ms[0].Role != identity.TeamMember {
					t.Fatalf("installation signup memberships = %+v, %v", ms, err)
				}

				// With teams off another team's invitation is dormant.
				other := invite("frank@example.com", identity.TeamMember)
				_, err = signup(f.otherService(), "frank@example.com", other)
				assertIs(t, err, identity.ErrNotFound)
				if !f.inviteActive(t, other) {
					t.Error("refused signup used the invitation")
				}

				if name == "password" {
					f.settings(t, admin, identity.Settings{})
					_, err = signup(f.svc, "frank@example.com", other)
					assertIs(t, err, identity.ErrPasswordSignupDisabled)
				} else {
					gail := invite("gail@example.com", identity.TeamMember)
					_, err = f.svc.Signup(ctx, identity.SignupInput{TeamInvite: gail, Google: identity.GoogleProfile{
						Subject: testkit.Google("erin@example.com", "").Subject, Email: "gail@example.com", EmailVerified: true,
					}})
					assertIs(t, err, identity.ErrGoogleLinked)
					if !f.inviteActive(t, gail) {
						t.Error("linked Google account used the invitation")
					}
				}
			})
		})
	}
}

// An account without an active team cannot sign in, and its sessions and
// OAuth grants stop working; an instance admin without a team still signs in
// (to reach admin), but its grants do not work.
func TestTeamlessBlocked(t *testing.T) {
	t.Parallel()
	for _, teams := range []bool{true, false} {
		name := "teams off"
		if teams {
			name = "teams on"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testkit.EachDeployedWith(t, testkit.Options{Teams: teams}, func(t *testing.T, env *testkit.Env) {
				ctx := context.Background()
				svc := env.Identity
				admin := env.Admin(t, adminEmail, "Admin")
				_, token, err := svc.InviteToTeam(ctx, admin.ID, store.DefaultTeamID, "bob@example.com", identity.TeamMember)
				if err != nil {
					t.Fatal(err)
				}
				bob, err := svc.PasswordSignup(ctx, identity.PasswordSignupInput{
					Email: "bob@example.com", DisplayName: "Bob", Password: testkit.Password, TeamInvite: token,
				})
				if err != nil {
					t.Fatal(err)
				}
				gail := env.Member(t, admin, "gail@example.com", "Gail")
				client := oauthClient(t, env, "client")
				sessions := map[string]string{}
				grants := map[string]identity.OAuthConnection{}
				for _, u := range []identity.User{admin, bob, gail} {
					sessions[u.ID] = env.Session(t, u.ID)
					grants[u.ID] = oauthConnection(t, env, u.ID, client.ID)
				}

				// Teams on: no membership at all. Teams off: only a dormant team.
				exec := func(q string, args ...any) {
					t.Helper()
					if _, err := env.DB.Write.ExecContext(ctx, q, args...); err != nil {
						t.Fatal(err)
					}
				}
				if teams {
					exec(`DELETE FROM team_members`)
				} else {
					exec(`INSERT INTO teams (id, slug, name, created_at, updated_at) VALUES ('dormant', 'dormant', 'Dormant', $1, $1)`, env.DB.TimeArg(env.Clock.Now()))
					exec(`UPDATE team_members SET team_id = 'dormant'`)
				}

				_, err = svc.Login(ctx, "bob@example.com", "wrong password!")
				assertIs(t, err, identity.ErrInvalidCredentials)
				_, err = svc.Login(ctx, "bob@example.com", testkit.Password)
				var nte *identity.NoTeamError
				if !errors.As(err, &nte) || !errors.Is(err, identity.ErrNoTeam) || nte.User.ID != bob.ID {
					t.Fatalf("teamless Login = %v, want NoTeamError for bob", err)
				}
				_, err = svc.GoogleSignIn(ctx, testkit.Google("gail@example.com", "Gail"))
				assertIs(t, err, identity.ErrNoTeam)
				for _, u := range []identity.User{bob, gail} {
					_, err = svc.Authenticate(ctx, sessions[u.ID])
					assertIs(t, err, identity.ErrNotFound)
					if n := countRows(t, env, `SELECT count(*) FROM sessions WHERE user_id = $1`, u.ID); n != 0 {
						t.Errorf("teamless session kept: %d", n)
					}
					_, err = svc.CheckOAuthConnection(ctx, grants[u.ID].ID)
					assertIs(t, err, identity.ErrNotFound)
				}

				if u, err := svc.Login(ctx, adminEmail, testkit.Password); err != nil || u.ID != admin.ID {
					t.Fatalf("teamless admin Login = %+v, %v", u, err)
				}
				if u, err := svc.Authenticate(ctx, sessions[admin.ID]); err != nil || u.ID != admin.ID {
					t.Fatalf("teamless admin Authenticate = %+v, %v", u, err)
				}
				_, err = svc.CheckOAuthConnection(ctx, grants[admin.ID].ID)
				assertIs(t, err, identity.ErrNotFound)
			})
		})
	}
}

func countRows(t *testing.T, env *testkit.Env, query string, args ...any) int {
	t.Helper()
	var n int
	if err := env.DB.Read.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

// With teams off instance admins invite members into the installation team
// (/admin/invites), list and revoke those invitations; nobody else does.
func TestInstallationInvites(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		bob := f.member(t, admin, "bob@example.com")
		ada := f.member(t, admin, "ada@example.com")
		f.promote(t, admin, ada.ID) // instance admin, team member
		f.clock.Advance(time.Minute)

		inv, token, err := f.svc.InviteToTeam(ctx, ada.ID, store.DefaultTeamID, " New@Example.com ", identity.TeamMember)
		if err != nil || inv.Email != "new@example.com" || inv.Role != identity.TeamMember || inv.TeamID != store.DefaultTeamID {
			t.Fatalf("instance admin InviteToTeam = %+v, %v", inv, err)
		}
		_, _, err = f.svc.InviteToTeam(ctx, ada.ID, store.DefaultTeamID, "x@example.com", identity.TeamAdmin)
		assertIs(t, err, identity.ErrTeamAdminRequired)
		_, _, err = f.svc.InviteToTeam(ctx, bob.ID, store.DefaultTeamID, "x@example.com", identity.TeamMember)
		assertIs(t, err, identity.ErrTeamAdminRequired)
		_, _, err = f.svc.InviteToTeam(ctx, admin.ID, store.DefaultTeamID, bob.Email, identity.TeamMember)
		assertIs(t, err, identity.ErrTeamMember)
		_, _, err = f.svc.InviteToTeam(ctx, admin.ID, "nope", "x@example.com", identity.TeamMember)
		assertIs(t, err, identity.ErrNotFound)
		_, _, err = f.svc.InviteToTeam(ctx, admin.ID, store.DefaultTeamID, "nope", identity.TeamMember)
		assertValidation(t, err, "email")

		invs, err := f.svc.InstallationInvites(ctx, admin.ID)
		if err != nil || len(invs) != 3 || invs[0].ID != inv.ID {
			t.Fatalf("InstallationInvites = %+v, %v", invs, err)
		}
		if err := f.svc.AdminRevokeTeamInvite(ctx, admin.ID, inv.ID); err != nil {
			t.Fatalf("AdminRevokeTeamInvite: %v", err)
		}
		if f.inviteActive(t, token) {
			t.Error("revoked invitation usable")
		}
		invs, err = f.svc.InstallationInvites(ctx, admin.ID)
		if err != nil || invs[0].Status(f.clock.Now()) != identity.InviteRevoked {
			t.Fatalf("after revoke = %+v, %v", invs, err)
		}
		_, err = f.svc.InstallationInvites(ctx, bob.ID)
		assertIs(t, err, identity.ErrForbidden)
		assertIs(t, f.svc.AdminRevokeTeamInvite(ctx, bob.ID, inv.ID), identity.ErrForbidden)

		// With teams on, instance admins invite only where they are team
		// admins.
		on := identity.NewService(f.db, identity.Options{Now: f.clock.Now, HashParams: testkit.CheapHash, Teams: true})
		_, _, err = on.InviteToTeam(ctx, ada.ID, store.DefaultTeamID, "y@example.com", identity.TeamMember)
		assertIs(t, err, identity.ErrTeamAdminRequired)
	})
}
