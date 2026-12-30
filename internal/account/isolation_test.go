package account_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/store"
)

func (f *fixture) connection(t *testing.T, ownerID, clientID, name string) identity.OAuthConnection {
	t.Helper()
	ctx := context.Background()
	if err := f.id.SaveOAuthClient(ctx, identity.OAuthClient{
		ID: clientID, Name: name, RedirectURIs: []string{"http://127.0.0.1:4500/callback"},
		GrantTypes: []string{"authorization_code", "refresh_token"}, ExpiresAt: f.clock.Now().Add(90 * 24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	c, err := f.id.CreateOAuthConnection(ctx, ownerID, store.DefaultTeamID, clientID, "https://example.com/mcp", []string{identity.ScopeMCP})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (f *fixture) user(t *testing.T, id string) identity.User {
	t.Helper()
	u, err := f.id.User(context.Background(), id)
	if err != nil {
		t.Fatalf("User: %v", err)
	}
	return u
}

// device subscribes a push device for userID through the service, as the
// browser of one of their sessions would.
func (f *fixture) device(t *testing.T, userID, endpoint, agent string) notify.Device {
	t.Helper()
	var sub struct {
		Endpoint string
		Keys     struct{ P256dh, Auth string }
	}
	if err := json.Unmarshal([]byte(pushSubscription(t, endpoint)), &sub); err != nil {
		t.Fatal(err)
	}
	d, err := f.env.Notify.Subscribe(context.Background(), notify.SubscribeInput{
		UserID: userID, SessionKey: identity.SessionKey(f.env.Session(t, userID)),
		Endpoint: sub.Endpoint, P256dh: sub.Keys.P256dh, Auth: sub.Keys.Auth, UserAgent: agent,
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Settings act only on the session user's own data: another user's
// personas, app connections, devices and teams are not listed, and acting
// on them is a 404 that changes nothing, while the same action on one's own
// works. Form fields never pick the user.
func TestOtherUsersSettingsAreInvisible(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{teams: true}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		admin := f.setupAdmin(t)
		member := f.member(t, admin)
		// Each owns a team with a pending member invitation.
		myTeam := f.teamOf(t, admin, "My Crew", admin)
		myInvite := f.memberInvite(t, admin, myTeam.ID, "pat@example.com")
		theirTeam := f.teamOf(t, admin, "Their Crew", member)
		theirInvite := f.memberInvite(t, member, theirTeam.ID, "pat@example.com")
		inviteID := func(owner identity.User, teamID string) string {
			r, err := f.id.TeamRoster(ctx, owner.ID, teamID)
			if err != nil || len(r.Invites) != 1 {
				t.Fatalf("TeamRoster = %+v, %v", r, err)
			}
			return r.Invites[0].ID
		}
		myInviteID, theirInviteID := inviteID(admin, myTeam.ID), inviteID(member, theirTeam.ID)

		f.env.Persona(t, admin.ID, "mine", "My Voice")
		f.env.Persona(t, member.ID, "secret", "Member Secret")
		myConn := f.connection(t, admin.ID, "client-a", "Ada Agent")
		theirConn := f.connection(t, member.ID, "client-b", "Other Agent")
		myDevice := f.device(t, admin.ID, fcm+"mine", "Mozilla/5.0 (Macintosh) Safari/604.1")
		theirDevice := f.device(t, member.ID, fcm+"member", "Mozilla/5.0 (Windows NT 10.0) Firefox/131.0")

		b := f.browser()
		b.login(t, adminEmail, adminPass)
		for _, tc := range []struct {
			name         string
			page, hidden string
			theirs       string // POST target on the member's data
			intact       func() error
			mine, done   string // the same action on the admin's own, and where it lands
			gone         func() error
		}{
			{
				name: "personas", page: "/settings/personas", hidden: "Member Secret",
				theirs: "/settings/personas/secret/archive",
				intact: func() error {
					if p, err := f.posts.Persona(ctx, member.ID, "secret"); err != nil || p.Archived {
						return errors.Join(err, errors.New("member persona archived"))
					}
					return nil
				},
				mine: "/settings/personas/mine/archive", done: "/settings/personas/mine?notice=persona-archived",
				gone: func() error {
					if p, err := f.posts.Persona(ctx, admin.ID, "mine"); err != nil || !p.Archived {
						return errors.Join(err, errors.New("own persona not archived"))
					}
					return nil
				},
			},
			{
				name: "connections", page: "/settings/connections", hidden: "Other Agent",
				theirs: "/settings/connections/" + theirConn.ID + "/revoke",
				intact: func() error { _, err := f.id.CheckOAuthConnection(ctx, theirConn.ID); return err },
				mine:   "/settings/connections/" + myConn.ID + "/revoke", done: "/settings/connections?notice=connection-revoked",
				gone: func() error {
					if _, err := f.id.CheckOAuthConnection(ctx, myConn.ID); !errors.Is(err, identity.ErrNotFound) {
						return errors.Join(err, errors.New("own connection still valid"))
					}
					return nil
				},
			},
			{
				name: "teams", page: "/t/" + myTeam.Slug + "/settings", hidden: "Their Crew",
				theirs: "/t/" + theirTeam.Slug + "/settings/invites/" + theirInviteID + "/revoke",
				intact: func() error {
					if !f.usable(t, theirInvite) {
						return errors.New("member's team invitation revoked")
					}
					return nil
				},
				mine: "/t/" + myTeam.Slug + "/settings/invites/" + myInviteID + "/revoke",
				done: "/t/" + myTeam.Slug + "/settings?notice=team-invite-revoked",
				gone: func() error {
					if f.usable(t, myInvite) {
						return errors.New("own team invitation still usable")
					}
					return nil
				},
			},
			{
				name: "devices", page: "/settings/notifications", hidden: theirDevice.ID,
				theirs: "/settings/notifications/devices/" + theirDevice.ID + "/remove",
				intact: func() error {
					if got, err := f.env.Notify.Devices(ctx, member.ID, nil); err != nil || len(got) != 1 {
						return errors.Join(err, errors.New("member device removed"))
					}
					return nil
				},
				mine: "/settings/notifications/devices/" + myDevice.ID + "/remove", done: "/settings/notifications?notice=device-removed",
				gone: func() error {
					if got, err := f.env.Notify.Devices(ctx, admin.ID, nil); err != nil || len(got) != 0 {
						return errors.Join(err, errors.New("own device not removed"))
					}
					return nil
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res := b.get(t, tc.page)
				wantStatus(t, res, http.StatusOK)
				wantNoBody(t, res, tc.hidden)
				wantStatus(t, b.post(t, tc.theirs, url.Values{"confirm": {"yes"}}), http.StatusNotFound)
				if err := tc.intact(); err != nil {
					t.Errorf("after the foreign request: %v", err)
				}
				wantRedirect(t, b.post(t, tc.mine, url.Values{"confirm": {"yes"}}), tc.done)
				if err := tc.gone(); err != nil {
					t.Error(err)
				}
			})
		}
		wantStatus(t, b.get(t, "/settings/personas/secret"), http.StatusNotFound)
		wantStatus(t, b.get(t, "/t/"+theirTeam.Slug+"/settings"), http.StatusNotFound)
		// Another team's invitation through one's own team is not found either.
		wantStatus(t, b.post(t, "/t/"+myTeam.Slug+"/settings/invites/"+theirInviteID+"/revoke", url.Values{}), http.StatusNotFound)
		wantStatus(t, b.post(t, "/settings/personas/secret/delete", url.Values{"confirm": {"yes"}}), http.StatusNotFound)

		// The member's profile form names the admin; only the session user
		// changes. (Team defaults: TestTeamSettingsGating.)
		m := f.browser()
		m.loginGoogle(t, memberProfile())
		wantRedirect(t, m.post(t, "/settings/profile", url.Values{"display_name": {"Evil"}, "user_id": {admin.ID}, "id": {admin.ID}}), "/settings?notice=profile-saved")
		if u := f.user(t, member.ID); u.DisplayName != "Evil" {
			t.Errorf("member name = %q, want Evil", u.DisplayName)
		}
		if u := f.user(t, admin.ID); u.DisplayName != "Ada Admin" {
			t.Errorf("admin changed by the member's form: %+v", u)
		}
		wantNoBody(t, b.get(t, "/settings"), "Evil")
	})
}
