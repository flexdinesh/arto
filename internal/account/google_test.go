package account_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
)

const flowCookieName = "arto_google"

// setCookie returns the Set-Cookie named name in res.
func setCookie(t *testing.T, res response, name string) *http.Cookie {
	t.Helper()
	for _, c := range res.Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("%s %s: no %s cookie set: %v", res.Request.Method, res.Request.URL, name, res.Cookies())
	return nil
}

// wantFlowCleared checks the response deletes the Google flow cookie.
func wantFlowCleared(t *testing.T, res response, name string) {
	t.Helper()
	if c := setCookie(t, res, name); c.MaxAge >= 0 || c.Value != "" {
		t.Errorf("%s %s: flow cookie not cleared: %+v", res.Request.Method, res.Request.URL, c)
	}
}

func (f *fixture) userByEmail(t *testing.T, admin identity.User, email string) (identity.User, bool) {
	t.Helper()
	users, err := f.id.Users(context.Background(), admin.ID)
	if err != nil {
		t.Fatalf("Users: %v", err)
	}
	for _, u := range users {
		if strings.EqualFold(u.Email, email) {
			return u, true
		}
	}
	return identity.User{}, false
}

func TestGoogleStartSetsFlowCookie(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		f.setupAdmin(t)

		b := f.browser()
		res := b.get(t, "/auth/google?next=%2Fsettings")
		wantStatus(t, res, http.StatusSeeOther)
		wantNoSession(t, res)
		loc, err := url.Parse(res.Header.Get("Location"))
		if err != nil || !strings.HasPrefix(loc.String(), googleAuthURL+"?") {
			t.Fatalf("Location = %q, want Google", res.Header.Get("Location"))
		}
		state, verifier := loc.Query().Get("state"), loc.Query().Get("challenge")
		if len(state) < 32 || len(verifier) < 32 {
			t.Errorf("state = %q, verifier = %q; want long random values", state, verifier)
		}
		c := setCookie(t, res, flowCookieName)
		if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure || c.Domain != "" || c.MaxAge != 600 || c.Value == "" {
			t.Errorf("flow cookie = %+v", c)
		}

		// Every start is a fresh flow.
		state2, verifier2 := f.browser().startGoogle(t, "/auth/google")
		if state2 == state || verifier2 == verifier {
			t.Error("two flows share a state or verifier")
		}
	})
}

// On an https site the flow and session cookies are Secure with __Host- names.
func TestGoogleSecureCookieNames(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{secure: true}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		f.member(t, admin)

		b := f.browser()
		res := b.get(t, "/auth/google")
		wantStatus(t, res, http.StatusSeeOther)
		c := setCookie(t, res, "__Host-"+flowCookieName)
		if !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode {
			t.Errorf("flow cookie = %+v", c)
		}
		for _, c := range res.Cookies() {
			if c.Name == flowCookieName {
				t.Errorf("insecure flow cookie name on an https site: %+v", c)
			}
		}
		loc, err := url.Parse(res.Header.Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		state := loc.Query().Get("state")
		res = b.callback(t, url.Values{"state": {state}, "code": {f.google.code(t, state, memberProfile())}})
		wantRedirect(t, res, "/")
		wantFlowCleared(t, res, "__Host-"+flowCookieName)
		if s := sessionCookie(t, res); s.Name != "__Host-arto_session" || !s.Secure {
			t.Errorf("session cookie = %+v", s)
		}
		wantBody(t, b.get(t, "/_/api/v1/settings"), userEmail)
	})
}

func TestGoogleCallbackStateMismatch(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		f.member(t, admin)

		b := f.browser()
		state, _ := b.startGoogle(t, "/auth/google")
		code := f.google.code(t, state, memberProfile())
		res := b.callback(t, url.Values{"state": {"forged-" + state}, "code": {code}})
		wantStatus(t, res, http.StatusBadRequest)
		wantBody(t, res, "Sign-in expired", `href="/login"`)
		wantFlowCleared(t, res, flowCookieName)
		wantNoSession(t, res)

		// The flow is spent: the right state no longer works either.
		res = b.callback(t, url.Values{"state": {state}, "code": {code}})
		wantStatus(t, res, http.StatusBadRequest)
		wantBody(t, res, "Sign-in expired")
		wantNoSession(t, res)
		wantRedirect(t, b.get(t, "/settings"), "/login?next=%2Fsettings")

		// A callback the browser never started (login CSRF): no flow cookie.
		other := f.browser()
		state, _ = other.startGoogle(t, "/auth/google")
		victim := f.browser()
		res = victim.callback(t, url.Values{"state": {state}, "code": {f.google.code(t, state, memberProfile())}})
		wantStatus(t, res, http.StatusBadRequest)
		wantNoSession(t, res)

		// A malformed flow cookie is refused and cleared.
		bad := f.browser()
		bad.cookies[flowCookieName] = &http.Cookie{Name: flowCookieName, Value: "not*base64"}
		res = bad.callback(t, url.Values{"state": {"x"}, "code": {"y"}})
		wantStatus(t, res, http.StatusBadRequest)
		wantFlowCleared(t, res, flowCookieName)
		wantNoSession(t, res)
	})
}

func TestGoogleExchangeFails(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		f.member(t, admin)

		b := f.browser()
		state, _ := b.startGoogle(t, "/auth/google")
		res := b.callback(t, url.Values{"state": {state}, "code": {"bogus"}})
		wantStatus(t, res, http.StatusBadGateway)
		wantBody(t, res, "Couldn’t sign in with Google")
		wantFlowCleared(t, res, flowCookieName)
		wantNoSession(t, res)

		// The code exchange gets this flow's PKCE verifier: a code issued for
		// another flow (bound to its verifier) is refused by Google.
		a, other := f.browser(), f.browser()
		stateA, _ := a.startGoogle(t, "/auth/google")
		stateB, _ := other.startGoogle(t, "/auth/google")
		res = a.callback(t, url.Values{"state": {stateA}, "code": {f.google.code(t, stateB, memberProfile())}})
		wantStatus(t, res, http.StatusBadGateway)
		wantNoSession(t, res)
	})
}

func TestGoogleSignInNextRoundTrip(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		f.member(t, admin)

		b := f.browser()
		res := b.google(t, "/auth/google?next=%2Fsettings%2Fconnections", memberProfile())
		wantRedirect(t, res, "/settings/connections")
		sessionCookie(t, res)
		wantFlowCleared(t, res, flowCookieName)

		for _, bad := range []string{
			"//evil.example", "https://evil.example/", `/\evil.example`, "evil", "/" + strings.Repeat("a", 2600),
		} {
			c := f.browser()
			res := c.google(t, "/auth/google?next="+url.QueryEscape(bad), memberProfile())
			wantRedirect(t, res, "/")
			sessionCookie(t, res)
		}
	})
}
