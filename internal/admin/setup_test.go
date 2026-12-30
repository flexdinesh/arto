package admin_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/testkit"
)

// wantSession checks r set the app's session cookie and returns it.
func wantSession(t *testing.T, r response) *http.Cookie {
	t.Helper()
	c := setCookie(r, sessionCookie)
	if c == nil || c.Value == "" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("session cookie = %+v", c)
	}
	return c
}

func TestSetup(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{noAdmin: true}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		token := f.env.SetupToken(t)

		for _, path := range []string{"/setup", "/setup?token=wrong"} {
			r := f.get(t, path)
			wantStatus(t, r, http.StatusNotFound)
		}
		r := f.get(t, "/setup?token="+token)
		wantStatus(t, r, http.StatusOK)
		wantContains(t, r.body, `action="/setup"`, `name="token" value="`+token+`"`)

		r = f.post(t, "/setup", url.Values{"token": {"wrong"}, "email": {adminEmail}, "display_name": {"Root"}, "password": {testkit.Password}, "team_name": {"Acme"}})
		wantStatus(t, r, http.StatusNotFound)

		r = f.post(t, "/setup", url.Values{"token": {token}, "email": {adminEmail}, "display_name": {"Root Admin"}, "password": {testkit.Password}, "team_name": {"Acme"}})
		wantRedirect(t, r, "/admin")
		wantSession(t, r)
		r = f.get(t, "/admin")
		wantStatus(t, r, http.StatusOK)
		wantContains(t, r.body, `id="root"`)
		// The same session works across the web app.
		wantContains(t, f.get(t, "/elsewhere").body, "signed in as root@example.com")
		u, err := f.identity.UserByEmail(ctx, adminEmail)
		if err != nil || !u.IsAdmin() {
			t.Fatalf("setup user = %+v, %v", u, err)
		}
		if ps, err := f.env.Posts.Personas(ctx, u.ID, false); err != nil || len(ps) != 1 {
			t.Errorf("setup admin personas = %v, %v; want the default one", ps, err)
		}

		// Only once: signed in or not.
		wantStatus(t, f.get(t, "/setup?token="+token), http.StatusNotFound)
		f.signOut()
		wantStatus(t, f.get(t, "/setup?token="+token), http.StatusNotFound)
		r = f.post(t, "/setup", url.Values{"token": {token}, "email": {"two@example.com"}, "display_name": {"Two"}, "password": {testkit.Password}, "team_name": {"Acme"}})
		wantStatus(t, r, http.StatusNotFound)
	})
}

// TestSetupLinkExpires: a setup link stops working after
// identity.SetupTokenTTL, and a reissued one replaces it.
func TestSetupLinkExpires(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{noAdmin: true}, func(t *testing.T, f *fixture) {
		old := f.env.SetupToken(t)
		f.env.Clock.Advance(identity.SetupTokenTTL - time.Minute)
		wantStatus(t, f.get(t, "/setup?token="+old), http.StatusOK)

		f.env.Clock.Advance(2 * time.Minute)
		wantStatus(t, f.get(t, "/setup?token="+old), http.StatusNotFound)
		r := f.post(t, "/setup", url.Values{"token": {old}, "email": {adminEmail}, "display_name": {"Root"}, "password": {testkit.Password}, "team_name": {"Acme"}})
		wantStatus(t, r, http.StatusNotFound)
		if need, err := f.identity.NeedsSetup(context.Background()); err != nil || !need {
			t.Fatalf("expired link created an account: NeedsSetup = %v, %v", need, err)
		}

		token := f.env.SetupToken(t)
		wantStatus(t, f.get(t, "/setup?token="+token), http.StatusOK)
		r = f.post(t, "/setup", url.Values{"token": {token}, "email": {adminEmail}, "display_name": {"Root"}, "password": {testkit.Password}, "team_name": {"Acme"}})
		wantRedirect(t, r, "/admin")
	})
}

// TestSetupSignsIn: setup with a stale session cookie (from a wiped
// database, say) replaces it with the new admin's session.
func TestSetupSignsIn(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{noAdmin: true}, func(t *testing.T, f *fixture) {
		f.cookies[sessionCookie] = &http.Cookie{Name: sessionCookie, Value: "stale"}
		token := f.env.SetupToken(t)
		r := f.post(t, "/setup", url.Values{"token": {token}, "email": {adminEmail}, "display_name": {"Root"}, "password": {testkit.Password}, "team_name": {"Acme"}})
		wantRedirect(t, r, "/admin")
		if c := wantSession(t, r); c.Value == "stale" {
			t.Error("setup kept the stale session cookie")
		}
		wantStatus(t, f.get(t, "/admin"), http.StatusOK)
	})
}
