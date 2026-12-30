package identity_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

func oauthClient(t *testing.T, e *testkit.Env, id string) identity.OAuthClient {
	t.Helper()
	client := identity.OAuthClient{ID: id, Name: "Coding client", RedirectURIs: []string{"http://localhost:4321/callback"},
		GrantTypes: []string{"authorization_code", "refresh_token"}, ExpiresAt: e.Clock.Now().Add(identity.OAuthAbsolute)}
	if err := e.Identity.SaveOAuthClient(context.Background(), client); err != nil {
		t.Fatal(err)
	}
	return client
}

func oauthConnection(t *testing.T, e *testkit.Env, userID, clientID string) identity.OAuthConnection {
	t.Helper()
	c, err := e.Identity.CreateOAuthConnection(context.Background(), userID, store.DefaultTeamID, clientID, "https://arto.local/mcp", []string{"mcp"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func oauthSession(e *testkit.Env, c identity.OAuthConnection, kind identity.OAuthSessionKind, signature string) identity.OAuthSession {
	return identity.OAuthSession{Kind: kind, Signature: signature, RequestID: "request-" + signature,
		ConnectionID: c.ID, UserID: c.UserID, ClientID: c.ClientID, TeamID: c.TeamID, Data: []byte(`{"subject":"safe"}`),
		ExpiresAt: e.Clock.Now().Add(5 * time.Minute)}
}

func TestOAuthPersistenceAcrossServiceRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		u := e.Admin(t, "admin@example.com", "Admin")
		client := oauthClient(t, e, "cli")
		c := oauthConnection(t, e, u.ID, client.ID)
		key, err := e.Identity.OAuthHMACKey(ctx)
		if err != nil || len(key) != 32 {
			t.Fatalf("key size %d, err %v", len(key), err)
		}
		session := oauthSession(e, c, identity.OAuthCode, "not-a-raw-bearer-token")
		if err := e.Identity.CreateOAuthSession(ctx, session); err != nil {
			t.Fatal(err)
		}
		// Open a second set of pools, as a restarted process would do.
		db := e.Reopen(t)
		restarted := identity.NewService(db, identity.Options{Now: e.Clock.Now, HashParams: testkit.CheapHash})
		got, err := restarted.OAuthHMACKey(ctx)
		if err != nil || !bytes.Equal(key, got) {
			t.Fatalf("persistent key mismatch: %v", err)
		}
		storedClient, err := restarted.OAuthClient(ctx, client.ID)
		if err != nil || !slices.Equal(storedClient.GrantTypes, client.GrantTypes) || !slices.Equal(storedClient.RedirectURIs, client.RedirectURIs) {
			t.Fatalf("client = %+v, err %v", storedClient, err)
		}
		stored, err := restarted.OAuthSession(ctx, identity.OAuthCode, session.Signature)
		if err != nil || stored.ConnectionID != c.ID || !bytes.Equal(stored.Data, session.Data) {
			t.Fatalf("session = %+v, err %v", stored, err)
		}
		var signatureHash []byte
		if err := db.Read.QueryRowContext(ctx, `SELECT signature_hash FROM oauth_sessions`).Scan(&signatureHash); err != nil {
			t.Fatal(err)
		}
		want := sha256.Sum256([]byte(session.Signature))
		if !bytes.Equal(signatureHash, want[:]) {
			t.Fatal("credential signature stored without hashing")
		}
	})
}

func TestOAuthKeyConcurrentCreation(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployed(t, func(t *testing.T, e *testkit.Env) {
		var wg sync.WaitGroup
		keys := make(chan []byte, 8)
		for range 8 {
			wg.Go(func() {
				key, err := e.Identity.OAuthHMACKey(context.Background())
				if err != nil {
					t.Error(err)
					return
				}
				keys <- key
			})
		}
		wg.Wait()
		close(keys)
		var first []byte
		for key := range keys {
			if first == nil {
				first = key
			}
			if !bytes.Equal(first, key) {
				t.Fatal("concurrent signing keys diverged")
			}
		}
	})
}

func TestOAuthConnectionOwnerIsolationAndConsent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "admin@example.com", "Admin")
		member := e.Member(t, admin, "member@example.com", "Member")
		client := oauthClient(t, e, "cli")
		a := oauthConnection(t, e, admin.ID, client.ID)
		b := oauthConnection(t, e, member.ID, client.ID)
		for _, c := range []identity.OAuthConnection{a, b} {
			if err := e.Identity.RememberOAuthConsent(ctx, c.UserID, store.DefaultTeamID, client.ID, []string{"mcp"}); err != nil {
				t.Fatal(err)
			}
		}
		for _, pair := range [][2]string{{admin.ID, b.ID}, {member.ID, a.ID}} {
			_, err := e.Identity.OAuthConnection(ctx, pair[0], pair[1])
			assertIs(t, err, identity.ErrNotFound)
			assertIs(t, e.Identity.RevokeOAuthConnection(ctx, pair[0], pair[1]), identity.ErrNotFound)
		}
		list, err := e.Identity.OAuthConnections(ctx, member.ID)
		if err != nil || len(list) != 1 || list[0].ID != b.ID {
			t.Fatalf("connections = %+v, %v", list, err)
		}
		if err := e.Identity.RevokeOAuthConnection(ctx, admin.ID, a.ID); err != nil {
			t.Fatal(err)
		}
		if err := e.Identity.RevokeOAuthConnection(ctx, admin.ID, a.ID); err != nil {
			t.Fatal(err)
		}
		_, err = e.Identity.CheckOAuthConnection(ctx, a.ID)
		assertIs(t, err, identity.ErrNotFound)
		if _, err := e.Identity.CheckOAuthConnection(ctx, b.ID); err != nil {
			t.Fatal(err)
		}
		for _, owner := range []string{admin.ID, member.ID} {
			has, err := e.Identity.HasOAuthConsent(ctx, owner, store.DefaultTeamID, client.ID, []string{"mcp"})
			if err != nil || has != (owner == member.ID) {
				t.Fatalf("consent for %s = %v, %v", owner, has, err)
			}
		}
		other := oauthClient(t, e, "other-client")
		has, err := e.Identity.HasOAuthConsent(ctx, member.ID, store.DefaultTeamID, other.ID, []string{"mcp"})
		if err != nil || has {
			t.Fatalf("unremembered client consent = %v, %v", has, err)
		}
		// Owner read includes its revoked record for settings.
		got, err := e.Identity.OAuthConnection(ctx, admin.ID, a.ID)
		if err != nil || got.RevokedAt.IsZero() {
			t.Fatalf("revoked record = %+v, %v", got, err)
		}
		_, err = e.Identity.OAuthConnections(ctx, "")
		assertValidation(t, err, "user")
		_, err = e.Identity.OAuthConnection(ctx, "", a.ID)
		assertValidation(t, err, "user")
		assertValidation(t, e.Identity.RevokeOAuthConnection(ctx, "", a.ID), "user")
		_, err = e.Identity.HasOAuthConsent(ctx, "", store.DefaultTeamID, client.ID, []string{"mcp"})
		assertValidation(t, err, "user")
		assertValidation(t, e.Identity.RememberOAuthConsent(ctx, "", store.DefaultTeamID, client.ID, []string{"mcp"}), "user")
		_, err = e.Identity.CreateOAuthConnection(ctx, "", store.DefaultTeamID, client.ID, "https://arto.local/mcp", []string{"mcp"})
		assertValidation(t, err, "user")
	})
}

// TestOAuthConnectionPerTeam: a grant and its remembered consent belong to
// one team; using it needs current membership of that active team.
func TestOAuthConnectionPerTeam(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "admin@example.com", "Admin")
		lead := e.Member(t, admin, "lead@example.com", "Lead")
		user := e.Member(t, admin, "user@example.com", "User")
		a := e.SharedTeam(t, admin, "Team A", lead, user)
		b := e.SharedTeam(t, admin, "Team B", admin)
		client := oauthClient(t, e, "cli")
		mcp := []string{"mcp"}

		c, err := e.Identity.CreateOAuthConnection(ctx, user.ID, a.ID, client.ID, "https://arto.local/mcp", mcp)
		if err != nil || c.TeamID != a.ID || !c.InTeam {
			t.Fatalf("connection in team A = %+v, %v", c, err)
		}
		_, err = e.Identity.CreateOAuthConnection(ctx, user.ID, b.ID, client.ID, "https://arto.local/mcp", mcp)
		assertIs(t, err, identity.ErrNotFound)
		if err := e.Identity.RememberOAuthConsent(ctx, user.ID, a.ID, client.ID, mcp); err != nil {
			t.Fatal(err)
		}
		for team, want := range map[string]bool{a.ID: true, b.ID: false} {
			if has, err := e.Identity.HasOAuthConsent(ctx, user.ID, team, client.ID, mcp); err != nil || has != want {
				t.Fatalf("consent in %s = %v, %v; want %v", team, has, err, want)
			}
		}
		_, err = e.Identity.HasOAuthConsent(ctx, user.ID, "", client.ID, mcp)
		assertValidation(t, err, "team")
		assertValidation(t, e.Identity.RememberOAuthConsent(ctx, user.ID, "", client.ID, mcp), "team")
		_, err = e.Identity.CreateOAuthConnection(ctx, user.ID, "", client.ID, "https://arto.local/mcp", mcp)
		assertValidation(t, err, "team")

		// Removal leaves the connection, unusable; rejoining restores it.
		if _, err := e.Identity.RemoveTeamMember(ctx, lead.ID, a.ID, user.ID, false); err != nil {
			t.Fatal(err)
		}
		_, err = e.Identity.CheckOAuthConnection(ctx, c.ID)
		assertIs(t, err, identity.ErrNotFound)
		if has, err := e.Identity.HasOAuthConsent(ctx, user.ID, a.ID, client.ID, mcp); err != nil || has {
			t.Fatalf("consent after removal = %v, %v", has, err)
		}
		list, err := e.Identity.OAuthConnections(ctx, user.ID)
		if err != nil || len(list) != 1 || list[0].InTeam || list[0].TeamName != "Team A" || !list[0].RevokedAt.IsZero() {
			t.Fatalf("connections after removal = %+v, %v", list, err)
		}
		e.JoinTeam(t, lead, a.ID, user)
		if _, err := e.Identity.CheckOAuthConnection(ctx, c.ID); err != nil {
			t.Fatalf("after rejoin: %v", err)
		}

		// Teams off: only the installation team is active.
		inst, err := e.Identity.CreateOAuthConnection(ctx, user.ID, store.DefaultTeamID, client.ID, "https://arto.local/mcp", mcp)
		if err != nil {
			t.Fatal(err)
		}
		off := identity.NewService(e.Reopen(t), identity.Options{Now: e.Clock.Now, HashParams: testkit.CheapHash})
		_, err = off.CheckOAuthConnection(ctx, c.ID)
		assertIs(t, err, identity.ErrNotFound)
		if _, err := off.CheckOAuthConnection(ctx, inst.ID); err != nil {
			t.Fatalf("installation team connection with teams off: %v", err)
		}
	})
}

func TestOAuthConnectionIdleAbsoluteAndTouch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		u := e.Admin(t, "admin@example.com", "Admin")
		client := oauthClient(t, e, "cli")
		c := oauthConnection(t, e, u.ID, client.ID)
		for range 3 {
			e.Clock.Advance(29 * 24 * time.Hour)
			if err := e.Identity.TouchOAuthConnection(ctx, c.ID); err != nil {
				t.Fatal(err)
			}
			before, err := e.Identity.OAuthConnection(ctx, u.ID, c.ID)
			if err != nil || !before.ExpiresAt.Equal(c.ExpiresAt) || !before.LastUsedAt.Equal(e.Clock.Now()) {
				t.Fatalf("touch renewed grant: %+v, %v", before, err)
			}
			c, err = e.Identity.RefreshOAuthConnection(ctx, c.ID)
			if err != nil {
				t.Fatal(err)
			}
		}
		if !c.ExpiresAt.Equal(c.AbsoluteExpiresAt) {
			t.Fatalf("refresh not capped at absolute expiry: %+v", c)
		}
		e.Clock.Advance(3 * 24 * time.Hour)
		_, err := e.Identity.RefreshOAuthConnection(ctx, c.ID)
		assertIs(t, err, identity.ErrNotFound)
		_, err = e.Identity.CheckOAuthConnection(ctx, c.ID)
		assertIs(t, err, identity.ErrNotFound)
		// A new connection receives its own idle deadline; touching does not renew it.
		client = oauthClient(t, e, "new-cli")
		idle := oauthConnection(t, e, u.ID, client.ID)
		e.Clock.Advance(identity.OAuthRefreshIdle)
		assertIs(t, e.Identity.TouchOAuthConnection(ctx, idle.ID), identity.ErrNotFound)
		_, err = e.Identity.RefreshOAuthConnection(ctx, idle.ID)
		assertIs(t, err, identity.ErrNotFound)
	})
}

func TestOAuthSessionReplayCommitsOnlyRevocation(t *testing.T) {
	t.Parallel()
	for _, kind := range []identity.OAuthSessionKind{identity.OAuthCode, identity.OAuthRefresh} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
				u := e.Admin(t, "admin@example.com", "Admin")
				client := oauthClient(t, e, "cli")
				c := oauthConnection(t, e, u.ID, client.ID)
				other := oauthConnection(t, e, u.ID, client.ID)
				if err := e.Identity.RememberOAuthConsent(ctx, u.ID, store.DefaultTeamID, client.ID, []string{"mcp"}); err != nil {
					t.Fatal(err)
				}
				s := oauthSession(e, c, kind, "old-signature")
				if err := e.Identity.CreateOAuthSession(ctx, s); err != nil {
					t.Fatal(err)
				}
				if err := e.Identity.ConsumeOAuthSession(ctx, kind, s.Signature); err != nil {
					t.Fatal(err)
				}
				failure := errors.New("adapter invalid_grant")
				err := e.Identity.OAuthTransaction(ctx, func(ctx context.Context) error {
					// A failed exchange must not leave credentials issued before detecting replay.
					if err := e.Identity.CreateOAuthSession(ctx, oauthSession(e, other, identity.OAuthAccess, "rolled-back")); err != nil {
						return err
					}
					got, err := e.Identity.OAuthSession(ctx, kind, s.Signature)
					if !errors.Is(err, identity.ErrOAuthUsed) || got.ConnectionID != c.ID || got.UsedAt.IsZero() {
						t.Fatalf("replay = %+v, %v", got, err)
					}
					return failure
				})
				assertIs(t, err, failure)
				_, err = e.Identity.CheckOAuthConnection(ctx, c.ID)
				assertIs(t, err, identity.ErrNotFound)
				if _, err := e.Identity.CheckOAuthConnection(ctx, other.ID); err != nil {
					t.Fatal("replay revoked unrelated family:", err)
				}
				_, err = e.Identity.OAuthSession(ctx, identity.OAuthAccess, "rolled-back")
				assertIs(t, err, identity.ErrNotFound)
				has, err := e.Identity.HasOAuthConsent(ctx, u.ID, store.DefaultTeamID, client.ID, []string{"mcp"})
				if err != nil || has {
					t.Fatalf("replay preserved consent = %v, %v", has, err)
				}
			})
		})
	}
}

func TestOAuthSessionConcurrentRedemptionAndRollback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachEngineDeployed(t, func(t *testing.T, e *testkit.Env) {
		u := e.Admin(t, "admin@example.com", "Admin")
		client := oauthClient(t, e, "cli")
		c := oauthConnection(t, e, u.ID, client.ID)
		s := oauthSession(e, c, identity.OAuthCode, "code-signature")
		if err := e.Identity.CreateOAuthSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		failure := errors.New("issuance failed")
		err := e.Identity.OAuthTransaction(ctx, func(ctx context.Context) error {
			if err := e.Identity.ConsumeOAuthSession(ctx, s.Kind, s.Signature); err != nil {
				return err
			}
			if err := e.Identity.CreateOAuthSession(ctx, oauthSession(e, c, identity.OAuthAccess, "aborted-access")); err != nil {
				return err
			}
			return failure
		})
		assertIs(t, err, failure)
		if _, err := e.Identity.OAuthSession(ctx, s.Kind, s.Signature); err != nil {
			t.Fatal("rollback consumed code:", err)
		}
		_, err = e.Identity.OAuthSession(ctx, identity.OAuthAccess, "aborted-access")
		assertIs(t, err, identity.ErrNotFound)
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for range 2 {
			wg.Go(func() { errs <- e.Identity.ConsumeOAuthSession(ctx, s.Kind, s.Signature) })
		}
		wg.Wait()
		close(errs)
		success, replay := 0, 0
		for err := range errs {
			if err == nil {
				success++
			} else if errors.Is(err, identity.ErrOAuthUsed) {
				replay++
			} else {
				t.Error(err)
			}
		}
		if success != 1 || replay != 1 {
			t.Fatalf("redemptions success=%d replay=%d", success, replay)
		}
		_, err = e.Identity.CheckOAuthConnection(ctx, c.ID)
		assertIs(t, err, identity.ErrNotFound)
	})
}

func TestOAuthReplayTombstonesSurviveExpiryAndCleanup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		u := e.Admin(t, "admin@example.com", "Admin")
		client := oauthClient(t, e, "cli")
		c := oauthConnection(t, e, u.ID, client.ID)
		for _, kind := range []identity.OAuthSessionKind{identity.OAuthCode, identity.OAuthRefresh, identity.OAuthAccess, identity.OAuthPKCE} {
			s := oauthSession(e, c, kind, string(kind))
			if err := e.Identity.CreateOAuthSession(ctx, s); err != nil {
				t.Fatal(err)
			}
			if kind == identity.OAuthCode || kind == identity.OAuthRefresh {
				if err := e.Identity.DeleteOAuthSession(ctx, kind, s.Signature); err != nil {
					t.Fatal(err)
				}
			}
		}
		e.Clock.Advance(31 * 24 * time.Hour)
		if err := e.Identity.CleanupOAuth(ctx); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []identity.OAuthSessionKind{identity.OAuthCode, identity.OAuthRefresh, identity.OAuthAccess, identity.OAuthPKCE} {
			got, err := e.Identity.OAuthSession(ctx, kind, string(kind))
			if kind == identity.OAuthCode || kind == identity.OAuthRefresh {
				assertIs(t, err, identity.ErrOAuthUsed)
				if !got.RetainUntil.Equal(c.AbsoluteExpiresAt) {
					t.Fatal("tombstone lost family deadline")
				}
			} else {
				assertIs(t, err, identity.ErrNotFound)
			}
		}
		e.Clock.Advance(59 * 24 * time.Hour)
		if err := e.Identity.CleanupOAuth(ctx); err != nil {
			t.Fatal(err)
		}
		_, err := e.Identity.OAuthSession(ctx, identity.OAuthRefresh, "refresh")
		assertIs(t, err, identity.ErrNotFound)
	})
}

func TestOAuthPendingBindingExpiryAndSingleUse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachEngineDeployed(t, func(t *testing.T, e *testkit.Env) {
		client := oauthClient(t, e, "cli")
		binding := sha256.Sum256([]byte("browser-one"))
		other := sha256.Sum256([]byte("browser-two"))
		p, err := e.Identity.CreateOAuthPending(ctx, identity.OAuthPending{ClientID: client.ID, BrowserHash: binding[:], Data: []byte(`{"scope":"mcp"}`)})
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.Identity.OAuthPending(ctx, p.ID, other[:])
		assertIs(t, err, identity.ErrNotFound)
		_, err = e.Identity.ConsumeOAuthPending(ctx, p.ID, other[:])
		assertIs(t, err, identity.ErrNotFound)
		if _, err := e.Identity.OAuthPending(ctx, p.ID, binding[:]); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for range 2 {
			wg.Go(func() { _, err := e.Identity.ConsumeOAuthPending(ctx, p.ID, binding[:]); errs <- err })
		}
		wg.Wait()
		close(errs)
		success, missing := 0, 0
		for err := range errs {
			if err == nil {
				success++
			} else if errors.Is(err, identity.ErrNotFound) {
				missing++
			} else {
				t.Error(err)
			}
		}
		if success != 1 || missing != 1 {
			t.Fatalf("pending consumed %d times, missing %d", success, missing)
		}
		p.ID = ""
		p, err = e.Identity.CreateOAuthPending(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		e.Clock.Advance(identity.OAuthPendingTTL)
		_, err = e.Identity.OAuthPending(ctx, p.ID, binding[:])
		assertIs(t, err, identity.ErrNotFound)
		_, err = e.Identity.ConsumeOAuthPending(ctx, p.ID, binding[:])
		assertIs(t, err, identity.ErrNotFound)
	})
}

func TestOAuthAccountLifecycleRevokesAndDoesNotRestore(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"password", "reset", "disable"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
				admin := e.Admin(t, "admin@example.com", "Admin")
				member := e.Member(t, admin, "member@example.com", "Member")
				// Only the admin has a password; only a member can be disabled.
				target, other := admin, member
				if action == "disable" {
					target, other = member, admin
				}
				client := oauthClient(t, e, "cli")
				c := oauthConnection(t, e, target.ID, client.ID)
				unaffected := oauthConnection(t, e, other.ID, client.ID)
				if err := e.Identity.RememberOAuthConsent(ctx, target.ID, store.DefaultTeamID, client.ID, []string{"mcp"}); err != nil {
					t.Fatal(err)
				}
				access := oauthSession(e, c, identity.OAuthAccess, "access")
				if err := e.Identity.CreateOAuthSession(ctx, access); err != nil {
					t.Fatal(err)
				}
				browser := e.Session(t, target.ID)
				switch action {
				case "password":
					if err := e.Identity.ChangePassword(ctx, target.ID, testkit.Password, "new correct horse password", browser); err != nil {
						t.Fatal(err)
					}
				case "reset":
					// Another admin makes the link for the target admin.
					if err := e.Identity.SetRole(ctx, admin.ID, member.ID, identity.RoleAdmin); err != nil {
						t.Fatal(err)
					}
					_, token, _, err := e.Identity.PasswordResetLink(ctx, member.ID, admin.ID)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := e.Identity.SetPasswordWithLink(ctx, token, "new correct horse password"); err != nil {
						t.Fatal(err)
					}
				case "disable":
					if err := e.Identity.SetDisabled(ctx, admin.ID, target.ID, true); err != nil {
						t.Fatal(err)
					}
					if err := e.Identity.SetDisabled(ctx, admin.ID, target.ID, false); err != nil {
						t.Fatal(err)
					}
				}
				_, err := e.Identity.CheckOAuthConnection(ctx, c.ID)
				assertIs(t, err, identity.ErrNotFound)
				_, err = e.Identity.OAuthSession(ctx, access.Kind, access.Signature)
				assertIs(t, err, identity.ErrNotFound)
				if _, err := e.Identity.CheckOAuthConnection(ctx, unaffected.ID); err != nil {
					t.Fatal("other user's grant revoked:", err)
				}
				has, err := e.Identity.HasOAuthConsent(ctx, target.ID, store.DefaultTeamID, client.ID, []string{"mcp"})
				if err != nil || has {
					t.Fatalf("consent retained: %v, %v", has, err)
				}
				stored, err := e.Identity.OAuthConnection(ctx, target.ID, c.ID)
				if err != nil || stored.RevokedAt.IsZero() {
					t.Fatalf("revocation missing: %+v, %v", stored, err)
				}
			})
		})
	}
}

func TestOAuthLogoutPreservesConnection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		u := e.Admin(t, "admin@example.com", "Admin")
		client := oauthClient(t, e, "cli")
		c := oauthConnection(t, e, u.ID, client.ID)
		browser := e.Session(t, u.ID)
		if err := e.Identity.EndSession(ctx, browser); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Identity.CheckOAuthConnection(ctx, c.ID); err != nil {
			t.Fatal("logout revoked OAuth:", err)
		}
	})
}

func TestOAuthStorageBoundsCleanupAndValidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		u := e.Admin(t, "admin@example.com", "Admin")
		client := oauthClient(t, e, "cli")
		// Fill through the real database without performing 1024 separate transactions.
		_, err := e.DB.Write.ExecContext(ctx, `
			WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1024)
			INSERT INTO oauth_pending (id, client_id, browser_hash, data, created_at, expires_at)
			SELECT 'pending-' || i, $1, $2, $3, $4, $5 FROM n`,
			client.ID, make([]byte, 32), []byte(`{}`), e.DB.TimeArg(e.Clock.Now()), e.DB.TimeArg(e.Clock.Now().Add(time.Minute)))
		if err != nil {
			t.Fatal(err)
		}
		p := identity.OAuthPending{ClientID: client.ID, BrowserHash: make([]byte, 32), Data: []byte(`{}`)}
		// A full table makes room by dropping its oldest request.
		latest, err := e.Identity.CreateOAuthPending(ctx, p)
		if err != nil {
			t.Fatal("full table refused a request:", err)
		}
		if _, err := e.Identity.OAuthPending(ctx, latest.ID, p.BrowserHash); err != nil {
			t.Fatal("new request was dropped:", err)
		}
		var stored int
		if err := e.DB.Read.QueryRowContext(ctx, `SELECT count(*) FROM oauth_pending`).Scan(&stored); err != nil || stored != 1024 {
			t.Fatalf("stored requests = %d, %v, want 1024", stored, err)
		}
		for range 100 {
			oauthConnection(t, e, u.ID, client.ID)
		}
		_, err = e.Identity.CreateOAuthConnection(ctx, u.ID, store.DefaultTeamID, client.ID, "https://arto.local/mcp", []string{"mcp"})
		assertIs(t, err, identity.ErrOAuthLimit)
		for _, raw := range []string{"http://external.example/cb", "https://example.com/cb#", "https://*.example.com/cb", "http://localhost:0/cb", "http://localhost:65536/cb", "http://localhost:/cb", "https://example.com/a\tb", "http://[fe80::1%25en0]/cb"} {
			bad := client
			bad.ID = fmt.Sprintf("bad-%s", raw)
			bad.RedirectURIs = []string{raw}
			if err := e.Identity.SaveOAuthClient(ctx, bad); err == nil {
				t.Fatalf("accepted redirect %q", raw)
			}
		}
		_, err = e.Identity.CreateOAuthConnection(ctx, u.ID, store.DefaultTeamID, client.ID, "https://arto.local/mcp", []string{"all"})
		assertValidation(t, err, "scope")
	})
}

func TestOAuthSessionBindingAndCredentialExpiry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "admin@example.com", "Admin")
		member := e.Member(t, admin, "member@example.com", "Member")
		client := oauthClient(t, e, "cli")
		otherClient := oauthClient(t, e, "other-cli")
		c := oauthConnection(t, e, admin.ID, client.ID)
		for _, wrong := range []string{"owner", "client", "connection", "empty-owner"} {
			s := oauthSession(e, c, identity.OAuthAccess, wrong)
			switch wrong {
			case "owner":
				s.UserID = member.ID
			case "client":
				s.ClientID = otherClient.ID
			case "connection":
				s.ConnectionID = "missing"
			case "empty-owner":
				s.UserID = ""
			}
			err := e.Identity.CreateOAuthSession(ctx, s)
			if wrong == "empty-owner" {
				assertValidation(t, err, "user")
			} else {
				assertIs(t, err, identity.ErrNotFound)
			}
		}
		for _, resource := range []string{"http://localhost:1234/mcp", "http://127.0.0.1:1234/mcp", "http://[::1]:1234/mcp", "http://LOCALHOST:1234/mcp"} {
			if _, err := e.Identity.CreateOAuthConnection(ctx, admin.ID, store.DefaultTeamID, client.ID, resource, []string{"mcp"}); err != nil {
				t.Fatalf("loopback resource %q: %v", resource, err)
			}
		}
		for _, kind := range []identity.OAuthSessionKind{identity.OAuthCode, identity.OAuthAccess, identity.OAuthRefresh, identity.OAuthPKCE} {
			s := oauthSession(e, c, kind, string(kind))
			s.ExpiresAt = c.AbsoluteExpiresAt.Add(time.Hour)
			if err := e.Identity.CreateOAuthSession(ctx, s); err != nil {
				t.Fatal(err)
			}
			got, err := e.Identity.OAuthSession(ctx, kind, s.Signature)
			if err != nil || !got.ExpiresAt.Equal(c.ExpiresAt) {
				t.Fatalf("expiry cap = %+v, %v", got, err)
			}
		}
		e.Clock.Advance(identity.OAuthRefreshIdle)
		for _, kind := range []identity.OAuthSessionKind{identity.OAuthCode, identity.OAuthAccess, identity.OAuthRefresh, identity.OAuthPKCE} {
			_, err := e.Identity.OAuthSession(ctx, kind, string(kind))
			assertIs(t, err, identity.ErrNotFound)
		}
	})
}

func TestOAuthSessionRequestInvalidationPreservesReplayEvidence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		u := e.Admin(t, "admin@example.com", "Admin")
		client := oauthClient(t, e, "cli")
		c := oauthConnection(t, e, u.ID, client.ID)
		for _, kind := range []identity.OAuthSessionKind{identity.OAuthCode, identity.OAuthAccess, identity.OAuthRefresh, identity.OAuthPKCE} {
			s := oauthSession(e, c, kind, string(kind))
			s.RequestID = "shared-request"
			if err := e.Identity.CreateOAuthSession(ctx, s); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := e.Identity.DeleteOAuthRequestSessions(ctx, kind, s.RequestID); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, kind := range []identity.OAuthSessionKind{identity.OAuthAccess, identity.OAuthPKCE, identity.OAuthCode, identity.OAuthRefresh} {
			_, err := e.Identity.OAuthSession(ctx, kind, string(kind))
			if kind == identity.OAuthCode || kind == identity.OAuthRefresh {
				assertIs(t, err, identity.ErrOAuthUsed)
			} else {
				assertIs(t, err, identity.ErrNotFound)
			}
		}
	})
}

func TestOAuthStorageFailureRollsBackRedemption(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		u := e.Admin(t, "admin@example.com", "Admin")
		client := oauthClient(t, e, "cli")
		c := oauthConnection(t, e, u.ID, client.ID)
		s := oauthSession(e, c, identity.OAuthCode, "code")
		if err := e.Identity.CreateOAuthSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		_, err := e.DB.Write.ExecContext(ctx, `
			CREATE TRIGGER fail_oauth_access BEFORE INSERT ON oauth_sessions
				FOR EACH ROW WHEN NEW.kind = 'access' BEGIN SELECT RAISE(ABORT, 'test issuance storage failure'); END`)
		if err != nil {
			t.Fatal(err)
		}
		err = e.Identity.OAuthTransaction(ctx, func(ctx context.Context) error {
			if err := e.Identity.ConsumeOAuthSession(ctx, s.Kind, s.Signature); err != nil {
				return err
			}
			return e.Identity.CreateOAuthSession(ctx, oauthSession(e, c, identity.OAuthAccess, "access"))
		})
		if err == nil {
			t.Fatal("issuance survived storage failure")
		}
		if _, err := e.Identity.OAuthSession(ctx, s.Kind, s.Signature); err != nil {
			t.Fatal("SQL failure consumed code:", err)
		}
		if _, err := e.Identity.CheckOAuthConnection(ctx, c.ID); err != nil {
			t.Fatal("SQL failure revoked connection:", err)
		}
		_, err = e.Identity.OAuthSession(ctx, identity.OAuthAccess, "access")
		assertIs(t, err, identity.ErrNotFound)
	})
}

func TestOAuthLifecycleStorageFailureRollsBackAccountChange(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"password", "reset", "disable"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
				admin := e.Admin(t, "admin@example.com", "Admin")
				member := e.Member(t, admin, "member@example.com", "Member")
				// Only the admin has a password; only a member can be disabled.
				target := admin
				if action == "disable" {
					target = member
				}
				client := oauthClient(t, e, "cli")
				c := oauthConnection(t, e, target.ID, client.ID)
				browser := e.Session(t, target.ID)
				_, err := e.DB.Write.ExecContext(ctx, `
					CREATE TRIGGER fail_oauth_revocation BEFORE UPDATE OF revoked_at ON oauth_connections
						FOR EACH ROW BEGIN SELECT RAISE(ABORT, 'test revocation storage failure'); END`)
				if err != nil {
					t.Fatal(err)
				}
				switch action {
				case "password":
					err = e.Identity.ChangePassword(ctx, target.ID, testkit.Password, "replacement password good", browser)
				case "reset":
					if linkErr := e.Identity.SetRole(ctx, admin.ID, member.ID, identity.RoleAdmin); linkErr != nil {
						t.Fatal(linkErr)
					}
					_, token, _, linkErr := e.Identity.PasswordResetLink(ctx, member.ID, admin.ID)
					if linkErr != nil {
						t.Fatal(linkErr)
					}
					_, err = e.Identity.SetPasswordWithLink(ctx, token, "replacement password good")
					if _, linkErr := e.Identity.PasswordLink(ctx, token); linkErr != nil {
						t.Fatal("failed reset consumed link:", linkErr)
					}
				case "disable":
					err = e.Identity.SetDisabled(ctx, admin.ID, target.ID, true)
				}
				if err == nil {
					t.Fatal("account mutation survived OAuth revocation failure")
				}
				if _, err := e.Identity.Login(ctx, admin.Email, testkit.Password); err != nil {
					t.Fatal("original account credentials changed:", err)
				}
				if u, err := e.Identity.User(ctx, target.ID); err != nil || u.Disabled {
					t.Fatalf("failed lifecycle mutation changed account: %+v, %v", u, err)
				}
				if _, err := e.Identity.Authenticate(ctx, browser); err != nil {
					t.Fatal("failed lifecycle mutation ended browser session:", err)
				}
				if _, err := e.Identity.CheckOAuthConnection(ctx, c.ID); err != nil {
					t.Fatal("failed lifecycle mutation changed grant:", err)
				}
			})
		})
	}
}

func TestOAuthClientSessionBindingBeforeReplay(t *testing.T) {
	t.Parallel()
	for _, kind := range []identity.OAuthSessionKind{identity.OAuthCode, identity.OAuthRefresh} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
				u := e.Admin(t, "admin@example.com", "Admin")
				other := e.Member(t, u, "other@example.com", "Other")
				client := oauthClient(t, e, "owner-client")
				otherClient := oauthClient(t, e, "other-client")
				c := oauthConnection(t, e, u.ID, client.ID)
				_ = oauthConnection(t, e, other.ID, otherClient.ID)
				if err := e.Identity.RememberOAuthConsent(ctx, u.ID, store.DefaultTeamID, client.ID, []string{"mcp"}); err != nil {
					t.Fatal(err)
				}
				s := oauthSession(e, c, kind, "credential")
				if err := e.Identity.CreateOAuthSession(ctx, s); err != nil {
					t.Fatal(err)
				}
				for _, consumed := range []bool{false, true} {
					if consumed {
						if err := e.Identity.ConsumeOAuthSession(ctx, kind, s.Signature); err != nil {
							t.Fatal(err)
						}
					}
					for _, id := range []string{"", otherClient.ID} {
						_, err := e.Identity.OAuthClientSession(ctx, id, kind, s.Signature)
						assertIs(t, err, identity.ErrNotFound)
					}
					if _, err := e.Identity.CheckOAuthConnection(ctx, c.ID); err != nil {
						t.Fatal("other client revoked connection:", err)
					}
					if ok, err := e.Identity.HasOAuthConsent(ctx, u.ID, store.DefaultTeamID, client.ID, []string{"mcp"}); err != nil || !ok {
						t.Fatalf("other client removed consent: %v", err)
					}
				}
				_, err := e.Identity.OAuthClientSession(ctx, client.ID, kind, s.Signature)
				assertIs(t, err, identity.ErrOAuthUsed)
				_, err = e.Identity.CheckOAuthConnection(ctx, c.ID)
				assertIs(t, err, identity.ErrNotFound)
			})
		})
	}
}

// Postgres only: filling 100,000 sessions takes about a minute on SQLite
// under the race detector. The caps are the same SQL on both engines.
func TestOAuthClientAndSessionCapacity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := testkit.New(t, testkit.Options{})
	u := e.Admin(t, "admin@example.com", "Admin")
	client := oauthClient(t, e, "cli")
	c := oauthConnection(t, e, u.ID, client.ID)
	_, err := e.DB.Write.ExecContext(ctx, `
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 4095)
		INSERT INTO oauth_clients (id, name, metadata_url, redirect_uris, grant_types, created_at, expires_at)
		SELECT 'client-' || i, 'client', '', '["https://example.com/cb"]', '["authorization_code"]', $1, $2 FROM n`,
		e.DB.TimeArg(e.Clock.Now()), e.DB.TimeArg(e.Clock.Now().Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	next := client
	next.ID = "capacity"
	// A full table drops its oldest unused registration, never a connected one.
	if err := e.Identity.SaveOAuthClient(ctx, next); err != nil {
		t.Fatal("full table refused a registration:", err)
	}
	for _, id := range []string{client.ID, next.ID} {
		if _, err := e.Identity.OAuthClient(ctx, id); err != nil {
			t.Fatalf("registration %q was dropped: %v", id, err)
		}
	}
	// Existing registrations can update at capacity.
	client.Name = "updated"
	if err := e.Identity.SaveOAuthClient(ctx, client); err != nil {
		t.Fatal(err)
	}
	e.Clock.Advance(time.Minute)
	// A distinct 32-byte signature hash per row: i zero-padded to 32 digits.
	_, err = e.DB.Write.ExecContext(ctx, `
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 100000)
		INSERT INTO oauth_sessions (kind, signature_hash, request_id, connection_id, user_id, client_id, data, created_at, expires_at, retain_until)
		SELECT 'access', convert_to(lpad(i::text, 32, '0'), 'UTF8'), 'request', $1, $2, $3, $4, $5, $6, $6 FROM n`,
		c.ID, c.UserID, c.ClientID, []byte(`{}`), e.DB.TimeArg(e.Clock.Now()), e.DB.TimeArg(e.Clock.Now().Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	s := oauthSession(e, c, identity.OAuthAccess, "at-capacity")
	assertIs(t, e.Identity.CreateOAuthSession(ctx, s), identity.ErrOAuthLimit)
	e.Clock.Advance(time.Minute)
	if err := e.Identity.CreateOAuthSession(ctx, s); err != nil {
		t.Fatal("expired access sessions blocked capacity:", err)
	}
}

// Identity's other writes inside an OAuth transaction would run on another
// connection, outside it (not atomic, possibly waiting on its row locks), so
// they must fail at once. OAuth calls still join it.
func TestOAuthTransactionRejectsOtherWrites(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "ada@example.com", "Ada")
		session := e.Session(t, admin.ID)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		writes := map[string]func(context.Context) error{
			"StartSession (transaction)": func(ctx context.Context) error {
				_, err := e.Identity.StartSession(ctx, admin.ID, "test")
				return err
			},
			"EndSession (single write)": func(ctx context.Context) error {
				return e.Identity.EndSession(ctx, session)
			},
		}
		for name, write := range writes {
			var inner error
			err := e.Identity.OAuthTransaction(ctx, func(ctx context.Context) error {
				inner = write(ctx)
				return nil
			})
			if err != nil {
				t.Fatalf("%s: OAuthTransaction: %v", name, err)
			}
			if !errors.Is(inner, identity.ErrOAuthNestedWrite) {
				t.Errorf("%s inside OAuthTransaction = %v, want ErrOAuthNestedWrite", name, inner)
			}
		}
		err := e.Identity.OAuthTransaction(ctx, func(ctx context.Context) error {
			return e.Identity.CleanupOAuth(ctx)
		})
		if err != nil {
			t.Errorf("OAuth call inside OAuthTransaction: %v", err)
		}
		if _, err := e.Identity.StartSession(ctx, admin.ID, "test"); err != nil {
			t.Errorf("StartSession after the transaction: %v", err)
		}
	})
}

// Identity writes go through Service.writer, exec or tx so they fail fast
// inside an OAuth transaction instead of escaping it.
func TestWritesUseGuardedHelpers(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "oauth.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.Contains(line, "s.db.Write") || strings.Contains(line, "s.db.Tx(") {
				t.Errorf("%s:%d: %s: use s.writer, s.exec or s.tx", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
