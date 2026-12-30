package account_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
)

// passwordLink makes a set-password link for userID as admin and returns
// its token.
func (f *fixture) passwordLink(t *testing.T, admin identity.User, userID string) string {
	t.Helper()
	_, token, _, err := f.id.PasswordResetLink(context.Background(), admin.ID, userID)
	if err != nil {
		t.Fatalf("PasswordResetLink: %v", err)
	}
	return token
}

// A set-password link from an admin lets a Google-only member choose a
// password: the page names the account, the form signs them in, and their
// other sessions and app connections end.
func TestSetPasswordLink(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		admin := f.setupAdmin(t)
		m := f.member(t, admin)
		other := f.browser()
		other.session(t, m.ID)
		adminBrowser := f.browser()
		adminBrowser.session(t, admin.ID)
		conn := f.connection(t, m.ID, "cli", "CLI")
		token := f.passwordLink(t, admin, m.ID)

		b := f.browser()
		res := b.get(t, "/set-password?token="+url.QueryEscape(token))
		wantStatus(t, res, http.StatusOK)
		wantBody(t, res, "<strong>"+userEmail+"</strong>")
		if cc := res.Header.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", cc)
		}

		res = b.post(t, "/set-password", url.Values{"token": {token}, "password": {"brand new password"}})
		wantRedirect(t, res, "/")
		sessionCookie(t, res)
		wantBody(t, b.get(t, "/"), "home page for "+userEmail)
		if u, err := f.id.Login(ctx, userEmail, "brand new password"); err != nil || u.ID != m.ID {
			t.Errorf("Login with the new password = %+v, %v", u, err)
		}
		// The member's other session and app connection ended; the admin's
		// session did not.
		wantStatus(t, other.get(t, "/"), http.StatusForbidden)
		wantBody(t, adminBrowser.get(t, "/"), "home page for "+adminEmail)
		if _, err := f.id.CheckOAuthConnection(ctx, conn.ID); err == nil {
			t.Error("app connection survived the password reset")
		}

		// The link is single use.
		for _, res := range []response{
			f.browser().get(t, "/set-password?token="+url.QueryEscape(token)),
			f.browser().post(t, "/set-password", url.Values{"token": {token}, "password": {"another password 1"}}),
		} {
			wantStatus(t, res, http.StatusGone)
			wantBody(t, res, "Link not valid")
			wantNoSession(t, res)
		}
		wantStatus(t, f.browser().get(t, "/set-password?token=nope"), http.StatusGone)

		// A link expires unused.
		late := f.passwordLink(t, admin, m.ID)
		f.clock.Advance(identity.PasswordLinkTTL)
		res = f.browser().post(t, "/set-password", url.Values{"token": {late}, "password": {"too late password"}})
		wantStatus(t, res, http.StatusGone)
		wantNoSession(t, res)
		wantStatus(t, f.browser().get(t, "/set-password"), http.StatusGone)
	})
}

// A user disabled after the link was made cannot use it.
func TestSetPasswordLinkDisabledUser(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		admin := f.setupAdmin(t)
		m := f.member(t, admin)
		token := f.passwordLink(t, admin, m.ID)
		if err := f.id.SetDisabled(ctx, admin.ID, m.ID, true); err != nil {
			t.Fatal(err)
		}
		b := f.browser()
		res := b.get(t, "/set-password?token="+url.QueryEscape(token))
		wantStatus(t, res, http.StatusForbidden)
		wantBody(t, res, "Account disabled")
		res = b.post(t, "/set-password", url.Values{"token": {token}, "password": {"brand new password"}})
		wantStatus(t, res, http.StatusForbidden)
		wantNoSession(t, res)
		if _, err := f.id.Login(ctx, userEmail, "brand new password"); !errors.Is(err, identity.ErrInvalidCredentials) &&
			!errors.Is(err, identity.ErrDisabled) {
			t.Errorf("Login = %v, want no password set", err)
		}
		if _, err := f.id.PasswordLink(ctx, token); err != nil {
			t.Errorf("refused use consumed the link: %v", err)
		}
	})
}
