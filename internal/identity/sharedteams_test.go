package identity_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/store"
)

var teamsOn = identity.Options{Teams: true}

// team creates a team as admin with the existing account teamAdmin as its
// admin.
func (f fixture) team(t *testing.T, admin identity.User, name string, teamAdmin identity.User) identity.Team {
	t.Helper()
	res, err := f.svc.CreateTeam(context.Background(), admin.ID, identity.CreateTeamInput{Name: name, AdminEmail: teamAdmin.Email})
	if err != nil || res.AddedUserID != teamAdmin.ID {
		t.Fatalf("CreateTeam = %+v, %v", res, err)
	}
	return res.Team
}

// join has the team admin invite user as a member and user accept.
func (f fixture) join(t *testing.T, teamAdmin identity.User, teamID string, user identity.User) {
	t.Helper()
	ctx := context.Background()
	_, token, err := f.svc.InviteToTeam(ctx, teamAdmin.ID, teamID, user.Email, identity.TeamMember)
	if err != nil {
		t.Fatalf("InviteToTeam: %v", err)
	}
	if _, err := f.svc.AcceptTeamInvite(ctx, user.ID, token); err != nil {
		t.Fatalf("AcceptTeamInvite member: %v", err)
	}
}

func (f fixture) teamInviteUsable(t *testing.T, token string) bool {
	t.Helper()
	_, err := f.svc.TeamInviteByToken(context.Background(), token)
	if err != nil && !errors.Is(err, identity.ErrInviteInvalid) {
		t.Fatalf("TeamInviteByToken: %v", err)
	}
	return err == nil
}

func (f fixture) adminTeam(t *testing.T, admin identity.User, id string) identity.AdminTeam {
	t.Helper()
	teams, err := f.svc.AdminTeams(context.Background(), admin.ID)
	if err != nil {
		t.Fatalf("AdminTeams: %v", err)
	}
	for _, a := range teams {
		if a.Team.ID == id {
			return a
		}
	}
	t.Fatalf("AdminTeams lacks %s", id)
	return identity.AdminTeam{}
}

// An instance admin creates a team without joining it: an existing account
// becomes its admin at once, a new address gets an admin invitation that
// activates a pending team; team admins manage the roster; members see only
// the team and their role; the last enabled admin stays.
func TestTeamProvisioningAndRoster(t *testing.T) {
	t.Parallel()
	eachFixture(t, teamsOn, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		alice := f.member(t, admin, "alice@example.com")
		bob := f.member(t, admin, "bob@example.com")

		pending, err := f.svc.CreateTeam(ctx, admin.ID, identity.CreateTeamInput{Name: "Pending", AdminEmail: "Owner@Example.com"})
		if err != nil || pending.Invite.Role != identity.TeamAdmin || pending.Invite.Email != "owner@example.com" ||
			!pending.Invite.ExpiresAt.Equal(pending.Invite.CreatedAt.Add(identity.InviteTTL)) {
			t.Fatalf("CreateTeam pending = %+v, %v", pending, err)
		}
		if a := f.adminTeam(t, admin, pending.Team.ID); a.State != identity.TeamPending || a.Members != 0 || a.AdminInvite.ID != pending.Invite.ID {
			t.Fatalf("pending team = %+v", a)
		}
		// Only the installation team's membership, from setup.
		if ms, err := f.svc.Memberships(ctx, admin.ID); err != nil || len(ms) != 1 || ms[0].Team.ID != store.DefaultTeamID {
			t.Fatalf("admin Memberships = %v, %v", ms, err)
		}

		team := f.team(t, admin, "  Design crew  ", alice)
		if team.Name != "Design crew" {
			t.Fatalf("team = %+v", team)
		}
		if a := f.adminTeam(t, admin, team.ID); a.State != identity.TeamActive || a.EnabledAdmins != 1 || a.AdminInvite.ID != "" {
			t.Fatalf("active team = %+v", a)
		}
		_, _, err = f.svc.IssueAdminInvite(ctx, admin.ID, team.ID, "x@example.com")
		assertIs(t, err, identity.ErrTeamHasAdmin)
		_, err = f.svc.MembershipByTeam(ctx, admin.ID, team.ID)
		assertIs(t, err, identity.ErrNotFound)

		_, _, err = f.svc.InviteToTeam(ctx, alice.ID, team.ID, alice.Email, identity.TeamMember)
		assertIs(t, err, identity.ErrTeamMember)
		f.join(t, alice, team.ID, bob)
		m, err := f.svc.MembershipByTeam(ctx, bob.ID, team.ID)
		if err != nil || m.Team.Name != "Design crew" || m.Role != identity.TeamMember {
			t.Fatalf("member MembershipByTeam = %+v, %v", m, err)
		}
		// By name: the installation team ("Default team"), then Design crew.
		if ms, err := f.svc.Memberships(ctx, bob.ID); err != nil || len(ms) != 2 || ms[0].Team.ID != store.DefaultTeamID || ms[1].Team.ID != team.ID {
			t.Fatalf("member Memberships = %+v, %v", ms, err)
		}
		// A member reads the roster: names and roles, no emails, no
		// invitations.
		if r, err := f.svc.TeamRoster(ctx, bob.ID, team.ID); err != nil || len(r.Members) != 2 || r.Invites != nil ||
			r.Members[0].UserID != alice.ID || r.Members[0].Role != identity.TeamAdmin || r.Members[0].Email != "" || r.Members[1].Email != "" {
			t.Fatalf("member TeamRoster = %+v, %v", r, err)
		}
		_, _, err = f.svc.InviteToTeam(ctx, bob.ID, team.ID, "carol@example.com", identity.TeamMember)
		assertIs(t, err, identity.ErrTeamAdminRequired)
		assertIs(t, f.remove(bob, team.ID, alice), identity.ErrTeamAdminRequired)
		// A team admin invites as admin and revokes that invitation.
		adminInv, _, err := f.svc.InviteToTeam(ctx, alice.ID, team.ID, "carol@example.com", identity.TeamAdmin)
		if err != nil {
			t.Fatalf("admin invite: %v", err)
		}
		if err := f.svc.RevokeTeamInvite(ctx, alice.ID, team.ID, adminInv.ID); err != nil {
			t.Fatalf("revoke admin invite: %v", err)
		}
		if r := f.roster(t, alice, team.ID); len(r.Invites) != 0 {
			t.Fatalf("pending after revoking the admin invite = %+v", r.Invites)
		}

		r := f.roster(t, alice, team.ID)
		roles := map[string]identity.TeamRole{}
		for _, m := range r.Members {
			roles[m.Email] = m.Role
		}
		if len(r.Members) != 2 || roles[bob.Email] != identity.TeamMember || roles[alice.Email] != identity.TeamAdmin {
			t.Fatalf("TeamRoster = %+v", r)
		}

		assertIs(t, f.svc.LeaveTeam(ctx, alice.ID, team.ID), identity.ErrLastTeamAdmin)
		assertIs(t, f.remove(alice, team.ID, alice), identity.ErrLastTeamAdmin)
		assertIs(t, f.svc.SetTeamMemberRole(ctx, alice.ID, team.ID, alice.ID, identity.TeamMember), identity.ErrLastTeamAdmin)
		if err := f.svc.SetTeamMemberRole(ctx, alice.ID, team.ID, bob.ID, identity.TeamAdmin); err != nil {
			t.Fatalf("promote: %v", err)
		}
		if err := f.svc.SetTeamMemberRole(ctx, bob.ID, team.ID, alice.ID, identity.TeamMember); err != nil {
			t.Fatalf("demote: %v", err)
		}
		if err := f.svc.LeaveTeam(ctx, alice.ID, team.ID); err != nil {
			t.Fatalf("LeaveTeam: %v", err)
		}
		_, err = f.svc.MembershipByTeam(ctx, alice.ID, team.ID)
		assertIs(t, err, identity.ErrNotFound)
		assertIs(t, f.svc.LeaveTeam(ctx, bob.ID, team.ID), identity.ErrLastTeamAdmin)

		// Disabling the sole admin is never blocked; recovery replaces
		// pending admin invitations and promotes an existing member.
		f.join(t, bob, team.ID, alice)
		if err := f.svc.SetDisabled(ctx, admin.ID, bob.ID, true); err != nil {
			t.Fatalf("disable sole admin: %v", err)
		}
		_, stale, err := f.svc.IssueAdminInvite(ctx, admin.ID, team.ID, "someone@example.com")
		if err != nil {
			t.Fatalf("IssueAdminInvite: %v", err)
		}
		_, recovery, err := f.svc.IssueAdminInvite(ctx, admin.ID, team.ID, alice.Email)
		if err != nil {
			t.Fatalf("IssueAdminInvite recovery: %v", err)
		}
		if f.teamInviteUsable(t, stale) {
			t.Error("recovery left an earlier admin invitation usable")
		}
		if m, err := f.svc.AcceptTeamInvite(ctx, alice.ID, recovery); err != nil || m.Role != identity.TeamAdmin {
			t.Fatalf("accept recovery = %+v, %v", m, err)
		}
		_, err = f.svc.MembershipByTeam(ctx, admin.ID, team.ID)
		assertIs(t, err, identity.ErrNotFound)
		if err := f.remove(alice, team.ID, bob); err != nil {
			t.Fatalf("remove disabled admin: %v", err)
		}
	})
}

// Team tokens are their own kind, email-bound, single-use, expiring,
// superseded on reissue, never mark the email verified, and work only while
// their issuer keeps the authority to issue them.
func TestTeamInviteTokens(t *testing.T) {
	t.Parallel()
	eachFixture(t, teamsOn, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		f.settings(t, admin, identity.DefaultSettings)
		alice := f.member(t, admin, "alice@example.com")
		carol := f.member(t, admin, "carol@example.com")
		dave, err := f.svc.PasswordSignup(ctx, identity.PasswordSignupInput{
			Email: "Dave@example.com", DisplayName: "Dave", Password: "dave password 1",
			TeamInvite: f.invite(t, admin, "dave@example.com"),
		})
		if err != nil {
			t.Fatalf("PasswordSignup: %v", err)
		}
		team := f.team(t, admin, "Crew", alice)

		_, oldToken, err := f.svc.InviteToTeam(ctx, alice.ID, team.ID, "dave@example.com", identity.TeamMember)
		if err != nil {
			t.Fatalf("InviteTeamMember: %v", err)
		}
		inv, token, err := f.svc.InviteToTeam(ctx, alice.ID, team.ID, "DAVE@example.com", identity.TeamMember)
		if err != nil {
			t.Fatalf("reissue: %v", err)
		}
		if f.teamInviteUsable(t, oldToken) {
			t.Error("reissue left the old token usable")
		}
		if r, err := f.svc.TeamRoster(ctx, alice.ID, team.ID); err != nil || len(r.Invites) != 1 || r.Invites[0].ID != inv.ID {
			t.Fatalf("pending invites = %+v, %v", r.Invites, err)
		}

		// Kinds never cross.
		_, link, _, err := f.svc.PasswordResetLink(ctx, admin.ID, dave.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.svc.AcceptTeamInvite(ctx, dave.ID, link)
		assertIs(t, err, identity.ErrInviteInvalid)
		_, err = f.svc.PasswordLink(ctx, token)
		assertIs(t, err, identity.ErrInviteInvalid)

		// Looking up and refused attempts change nothing.
		v, err := f.svc.TeamInviteByToken(ctx, token)
		if err != nil || v.TeamName != "Crew" || v.Role != identity.TeamMember || v.Email != "dave@example.com" {
			t.Fatalf("TeamInviteByToken = %+v, %v", v, err)
		}
		_, err = f.svc.AcceptTeamInvite(ctx, carol.ID, token)
		assertIs(t, err, identity.ErrInviteEmail)
		if err := f.svc.SetDisabled(ctx, admin.ID, dave.ID, true); err != nil {
			t.Fatal(err)
		}
		_, err = f.svc.AcceptTeamInvite(ctx, dave.ID, token)
		assertIs(t, err, identity.ErrDisabled)
		if err := f.svc.SetDisabled(ctx, admin.ID, dave.ID, false); err != nil {
			t.Fatal(err)
		}
		if n := f.count(t, `SELECT count(*) FROM team_members WHERE user_id = $1 AND team_id = $2`, dave.ID, team.ID); n != 0 {
			t.Fatalf("dave memberships before accepting = %d", n)
		}

		// The issuer's authority is checked on use: absent while disabled
		// or demoted, back once restored.
		if err := f.svc.SetDisabled(ctx, admin.ID, alice.ID, true); err != nil {
			t.Fatal(err)
		}
		if f.teamInviteUsable(t, token) {
			t.Error("invitation usable while its issuer is disabled")
		}
		if err := f.svc.SetDisabled(ctx, admin.ID, alice.ID, false); err != nil {
			t.Fatal(err)
		}
		f.join(t, alice, team.ID, carol)
		if err := f.svc.SetTeamMemberRole(ctx, alice.ID, team.ID, carol.ID, identity.TeamAdmin); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.SetTeamMemberRole(ctx, carol.ID, team.ID, alice.ID, identity.TeamMember); err != nil {
			t.Fatal(err)
		}
		_, err = f.svc.AcceptTeamInvite(ctx, dave.ID, token)
		assertIs(t, err, identity.ErrInviteInvalid)
		if err := f.svc.SetTeamMemberRole(ctx, carol.ID, team.ID, alice.ID, identity.TeamAdmin); err != nil {
			t.Fatal(err)
		}

		m, err := f.svc.AcceptTeamInvite(ctx, dave.ID, token)
		if err != nil || m.Role != identity.TeamMember || m.Team.ID != team.ID {
			t.Fatalf("AcceptTeamInvite = %+v, %v", m, err)
		}
		_, err = f.svc.AcceptTeamInvite(ctx, dave.ID, token)
		assertIs(t, err, identity.ErrInviteInvalid)
		if u, err := f.svc.User(ctx, dave.ID); err != nil || u.EmailVerified {
			t.Fatalf("accepting verified the email: %+v, %v", u, err)
		}

		// Expired and revoked invitations, and instance-admin-issued admin
		// invitations whose issuer lost the role.
		late, lateToken, err := f.svc.InviteToTeam(ctx, carol.ID, team.ID, "late@example.com", identity.TeamMember)
		if err != nil {
			t.Fatal(err)
		}
		_, revokedToken, err := f.svc.InviteToTeam(ctx, carol.ID, team.ID, "gone@example.com", identity.TeamMember)
		if err != nil {
			t.Fatal(err)
		}
		r, err := f.svc.TeamRoster(ctx, carol.ID, team.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range r.Invites {
			if i.Email == "gone@example.com" {
				if err := f.svc.RevokeTeamInvite(ctx, carol.ID, team.ID, i.ID); err != nil {
					t.Fatal(err)
				}
				assertIs(t, f.svc.AdminRevokeTeamInvite(ctx, admin.ID, i.ID), identity.ErrNotFound)
			}
		}
		if f.teamInviteUsable(t, revokedToken) {
			t.Error("revoked invitation usable")
		}
		f.clock.Advance(identity.InviteTTL)
		if late.Status(f.clock.Now()) != identity.InviteExpired || f.teamInviteUsable(t, lateToken) {
			t.Error("expired invitation usable")
		}

		admin2 := f.member(t, admin, "admin2@example.com")
		f.promote(t, admin, admin2.ID)
		created, err := f.svc.CreateTeam(ctx, admin2.ID, identity.CreateTeamInput{Name: "Pending", AdminEmail: "owner@example.com"})
		if err != nil {
			t.Fatal(err)
		}
		pending, pendingToken := created.Team, created.Token
		if err := f.svc.SetRole(ctx, admin.ID, admin2.ID, identity.RoleMember); err != nil {
			t.Fatal(err)
		}
		if f.teamInviteUsable(t, pendingToken) {
			t.Error("admin invitation usable after its instance admin was demoted")
		}
		_, adminToken, err := f.svc.IssueAdminInvite(ctx, admin.ID, pending.ID, "owner@example.com")
		if err != nil || !f.teamInviteUsable(t, adminToken) {
			t.Fatalf("reissue pending admin invitation: %v", err)
		}
		pendingInvite := f.adminTeam(t, admin, pending.ID).AdminInvite
		if err := f.svc.AdminRevokeTeamInvite(ctx, admin.ID, pendingInvite.ID); err != nil {
			t.Fatal(err)
		}
		if a := f.adminTeam(t, admin, pending.ID); a.State != identity.TeamPending || a.AdminInvite.ID != "" || f.teamInviteUsable(t, adminToken) {
			t.Fatalf("cancelled pending team = %+v", a)
		}
	})
}

// remove has actor remove target from teamID, keeping their posts.
func (f fixture) remove(actor identity.User, teamID string, target identity.User) error {
	_, err := f.svc.RemoveTeamMember(context.Background(), actor.ID, teamID, target.ID, false)
	return err
}

func (f fixture) roster(t *testing.T, teamAdmin identity.User, teamID string) identity.TeamRoster {
	t.Helper()
	r, err := f.svc.TeamRoster(context.Background(), teamAdmin.ID, teamID)
	if err != nil {
		t.Fatalf("TeamRoster: %v", err)
	}
	return r
}

// With [teams] off the multi-team operations are refused, other teams are
// dormant (their invitations and memberships answer ErrNotFound) and the
// rows stay for when it is turned on again.
func TestTeamsDisabled(t *testing.T) {
	t.Parallel()
	eachFixture(t, teamsOn, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		alice := f.member(t, admin, "alice@example.com")
		team := f.team(t, admin, "Crew", alice)
		_, token, err := f.svc.InviteToTeam(ctx, alice.ID, team.ID, "bob@example.com", identity.TeamMember)
		if err != nil {
			t.Fatal(err)
		}

		off := f.otherService()
		name := "X"
		disabled := map[string]error{}
		_, disabled["CreateTeam"] = off.CreateTeam(ctx, admin.ID, identity.CreateTeamInput{Name: "X", AdminEmail: "x@example.com"})
		_, disabled["UpdateTeam"] = off.UpdateTeam(ctx, alice.ID, team.ID, identity.TeamUpdate{Name: &name})
		_, disabled["AdminTeams"] = off.AdminTeams(ctx, admin.ID)
		_, _, disabled["IssueAdminInvite"] = off.IssueAdminInvite(ctx, admin.ID, team.ID, "x@example.com")
		_, disabled["TeamRoster"] = off.TeamRoster(ctx, alice.ID, team.ID)
		disabled["RevokeTeamInvite"] = off.RevokeTeamInvite(ctx, alice.ID, team.ID, "x")
		disabled["SetTeamMemberRole"] = off.SetTeamMemberRole(ctx, alice.ID, team.ID, alice.ID, identity.TeamMember)
		_, disabled["RemoveTeamMember"] = off.RemoveTeamMember(ctx, alice.ID, team.ID, alice.ID, false)
		disabled["LeaveTeam"] = off.LeaveTeam(ctx, alice.ID, team.ID)
		for op, err := range disabled {
			if !errors.Is(err, identity.ErrTeamsDisabled) {
				t.Errorf("%s = %v, want ErrTeamsDisabled", op, err)
			}
		}
		dormant := map[string]error{}
		_, dormant["TeamInviteByToken"] = off.TeamInviteByToken(ctx, token)
		_, dormant["AcceptTeamInvite"] = off.AcceptTeamInvite(ctx, alice.ID, token)
		_, dormant["TeamInviteMembership"] = off.TeamInviteMembership(ctx, alice.ID, token)
		_, _, dormant["InviteToTeam"] = off.InviteToTeam(ctx, alice.ID, team.ID, "x@example.com", identity.TeamMember)
		_, dormant["MembershipByTeam"] = off.MembershipByTeam(ctx, alice.ID, team.ID)
		_, dormant["PasswordSignup"] = off.PasswordSignup(ctx, identity.PasswordSignupInput{
			Email: "bob@example.com", DisplayName: "Bob", Password: "bob password 1", TeamInvite: token,
		})
		for op, err := range dormant {
			if !errors.Is(err, identity.ErrNotFound) {
				t.Errorf("%s = %v, want ErrNotFound", op, err)
			}
		}
		if m, err := f.svc.MembershipByTeam(ctx, alice.ID, team.ID); err != nil || m.Role != identity.TeamAdmin {
			t.Fatalf("MembershipByTeam after off = %+v, %v", m, err)
		}
		if !f.teamInviteUsable(t, token) {
			t.Error("invitation lost while teams were off")
		}
	})
}

// Under concurrent writers on both engines a token is redeemed once, and two
// admins demoting, removing or leaving at once leave exactly one admin.
func TestTeamRaces(t *testing.T) {
	t.Parallel()
	eachEngineFixture(t, teamsOn, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		alice := f.member(t, admin, "alice@example.com")
		bob := f.member(t, admin, "bob@example.com")
		team := f.team(t, admin, "Crew", alice)
		_, token, err := f.svc.InviteToTeam(ctx, alice.ID, team.ID, bob.Email, identity.TeamMember)
		if err != nil {
			t.Fatal(err)
		}

		const n = 4
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() { _, errs[i] = f.svc.AcceptTeamInvite(ctx, bob.ID, token) })
		}
		wg.Wait()
		accepted := 0
		for _, err := range errs {
			switch {
			case err == nil:
				accepted++
			case !errors.Is(err, identity.ErrInviteInvalid):
				t.Errorf("racing accept = %v, want ErrInviteInvalid", err)
			}
		}
		if accepted != 1 || f.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1`, team.ID) != 2 {
			t.Fatalf("racing accepts: %d accepted", accepted)
		}

		ops := map[string]func(actor, other identity.User) error{
			"leave": func(a, _ identity.User) error { return f.svc.LeaveTeam(ctx, a.ID, team.ID) },
			"demote": func(a, o identity.User) error {
				return f.svc.SetTeamMemberRole(ctx, a.ID, team.ID, o.ID, identity.TeamMember)
			},
			"remove": func(a, o identity.User) error { return f.remove(a, team.ID, o) },
		}
		for name, op := range ops {
			// Both admins again, both in the team.
			for _, u := range []identity.User{alice, bob} {
				if f.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2`, team.ID, u.ID) == 0 {
					if _, err := f.db.Write.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at, updated_at)
						VALUES ($1, $2, 'admin', $3, $3)`, team.ID, u.ID, f.db.TimeArg(f.clock.Now())); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err := f.db.Write.ExecContext(ctx, `UPDATE team_members SET role = 'admin' WHERE team_id = $1`, team.ID); err != nil {
				t.Fatal(err)
			}
			pair := [2][2]identity.User{{alice, bob}, {bob, alice}}
			raceErrs := make([]error, 2)
			for i, p := range pair {
				wg.Go(func() { raceErrs[i] = op(p[0], p[1]) })
			}
			wg.Wait()
			ok := 0
			for _, err := range raceErrs {
				switch {
				case err == nil:
					ok++
				case errors.Is(err, identity.ErrLastTeamAdmin), errors.Is(err, identity.ErrTeamAdminRequired), errors.Is(err, identity.ErrNotFound):
				default:
					t.Errorf("%s: racing op = %v", name, err)
				}
			}
			if ok != 1 || f.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND role = 'admin'`, team.ID) != 1 {
				t.Fatalf("%s: %d succeeded, want exactly one admin left", name, ok)
			}
		}
	})
}
