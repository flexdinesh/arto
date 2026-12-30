package account_test

import (
	"net/http"
	"net/url"
	"testing"
)

// Accounts are invite-only: an old signup invite link goes to its team
// invitation, and /signup without one says an invitation is required.
func TestSignupRedirects(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		token := f.invite(t, admin, "ivy@example.com")
		b := f.browser()
		wantRedirect(t, b.get(t, "/signup?invite="+url.QueryEscape(token)), joinURL(token))
		res := b.get(t, "/signup")
		wantStatus(t, res, http.StatusForbidden)
		wantBody(t, res, "Invite required")
		wantStatus(t, b.post(t, "/signup", url.Values{"email": {"ivy@example.com"}}), http.StatusMethodNotAllowed)
	})
}
