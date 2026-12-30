package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/admin"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
)

const (
	sessionCookie = "arto_session"
	// baseURL is the site's base URL: invite and set-password links.
	baseURL    = "http://example.com"
	adminEmail = "root@example.com"
	adminName  = "Root Admin"
	// adminCSP is the admin area's own policy, stricter than the reading
	// pages'.
	adminCSP = "default-src 'none'; script-src 'self'; style-src 'self'; " +
		"img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; form-action 'self'; " +
		"base-uri 'none'; frame-ancestors 'none'"
)

type options struct {
	noAdmin bool // start before setup, signed out
	teams   bool // [teams] enabled
}

type fixture struct {
	env      *testkit.Env
	identity *identity.Service
	handler  http.Handler
	// admin is the first account, signed in by default.
	admin identity.User
	// cookies carries Set-Cookie values to the next request, like a browser.
	cookies map[string]*http.Cookie
}

// eachFixture runs fn with a fixture on a fresh deployed database, as
// parallel subtests on Postgres and SQLite (testkit.EachDeployedWith).
func eachFixture(t *testing.T, o options, fn func(t *testing.T, f *fixture)) {
	t.Helper()
	kit := testkit.Options{Start: time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC), Teams: o.teams}
	testkit.EachDeployedWith(t, kit, func(t *testing.T, env *testkit.Env) {
		fn(t, newFixture(t, env, o))
	})
}

func newFixture(t *testing.T, env *testkit.Env, o options) *fixture {
	t.Helper()
	f := &fixture{env: env, identity: env.Identity, cookies: map[string]*http.Cookie{}}
	auth := authn.New(env.Identity, authn.Options{})
	mux := http.NewServeMux()
	admin.New(admin.Options{
		Identity: env.Identity, Posts: env.Posts, Media: env.Media,
		Onboarding: onboarding.New(env.Identity, env.Posts),
		Auth:       auth, Now: env.Clock.Now,
		Site: ui.Site{Name: "testsite", BaseURL: baseURL},
	}).Register(mux)
	// Elsewhere stands in for the rest of the web app: it answers for any
	// signed-in user.
	mux.HandleFunc("GET /elsewhere", func(w http.ResponseWriter, r *http.Request) {
		u, ok := authn.User(r.Context())
		if !ok {
			http.Error(w, "anonymous", http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, "signed in as %s", u.Email)
	})
	f.handler = auth.Middleware(mux)
	if !o.noAdmin {
		f.admin = env.Admin(t, adminEmail, adminName)
		f.signIn(t, f.admin.ID)
	}
	return f
}

// signIn starts a session for userID and makes it the fixture's session
// cookie.
func (f *fixture) signIn(t *testing.T, userID string) {
	t.Helper()
	f.cookies[sessionCookie] = &http.Cookie{Name: sessionCookie, Value: f.env.Session(t, userID)}
}

func (f *fixture) signOut() { delete(f.cookies, sessionCookie) }

// member creates a member account through an admin invite.
func (f *fixture) member(t *testing.T, email, name string) identity.User {
	t.Helper()
	f.env.Clock.Advance(time.Minute)
	return f.env.Member(t, f.admin, email, name)
}

// googleAdmin creates an admin with no password: a member who signs up
// through an invite with testkit.Google(email, name), then is promoted.
func (f *fixture) googleAdmin(t *testing.T, email, name string) identity.User {
	t.Helper()
	ctx := context.Background()
	u := f.member(t, email, name)
	if err := f.identity.SetRole(ctx, f.admin.ID, u.ID, identity.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	u, err := f.identity.User(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

type response struct {
	*httptest.ResponseRecorder
	body string
}

func (f *fixture) do(t *testing.T, method, target string, form url.Values, header map[string]string) response {
	t.Helper()
	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	for _, c := range f.cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(f.cookies, c.Name)
		} else {
			f.cookies[c.Name] = c
		}
	}
	return response{rec, rec.Body.String()}
}

func (f *fixture) get(t *testing.T, target string) response {
	t.Helper()
	return f.do(t, http.MethodGet, target, nil, nil)
}

var sameOrigin = map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": baseURL}

func (f *fixture) post(t *testing.T, target string, form url.Values) response {
	t.Helper()
	if form == nil {
		form = url.Values{}
	}
	return f.do(t, http.MethodPost, target, form, sameOrigin)
}

func wantStatus(t *testing.T, r response, code int) {
	t.Helper()
	if r.Code != code {
		t.Fatalf("status = %d, want %d\n%s", r.Code, code, r.body)
	}
}

func wantRedirect(t *testing.T, r response, loc string) {
	t.Helper()
	wantStatus(t, r, http.StatusSeeOther)
	if got := r.Header().Get("Location"); got != loc {
		t.Fatalf("Location = %q, want %q", got, loc)
	}
}

func wantContains(t *testing.T, body string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(body, s) {
			t.Errorf("body missing %q", s)
		}
	}
}

func wantNotContains(t *testing.T, body string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(body, s) {
			t.Errorf("body unexpectedly contains %q", s)
		}
	}
}

// setCookie returns the Set-Cookie named name in r, or nil.
func setCookie(r response, name string) *http.Cookie {
	for _, c := range r.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestHeaders(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		check := func(path string, r response) {
			t.Helper()
			h := r.Header()
			for k, want := range map[string]string{
				"Cache-Control":           "no-store",
				"X-Robots-Tag":            "noindex",
				"X-Content-Type-Options":  "nosniff",
				"Referrer-Policy":         "same-origin",
				"X-Frame-Options":         "DENY",
				"Content-Security-Policy": adminCSP,
			} {
				if got := h.Get(k); got != want {
					t.Errorf("%s: %s = %q, want %q", path, k, got, want)
				}
			}
		}
		for _, path := range []string{"/admin", "/admin/users", "/admin/invites", "/admin/settings", "/admin/nope"} {
			r := f.get(t, path)
			if ct := r.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
				t.Errorf("%s: Content-Type = %q", path, ct)
			}
			check(path, r)
		}
		// Members and anonymous visitors get the same headers on their 404 and
		// redirect.
		f.signIn(t, f.member(t, "mia@example.com", "Mia Member").ID)
		check("member /admin", f.get(t, "/admin"))
		f.signOut()
		check("anonymous /admin/users", f.get(t, "/admin/users"))
		check("anonymous /setup", f.get(t, "/setup"))
	})
}

// TestAnonymousRedirects: signed out, every admin path, existing or not,
// redirects to /login and changes nothing.
func TestAnonymousRedirects(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		m := f.member(t, "mia@example.com", "Mia Member")
		f.signOut()
		for path, want := range map[string]string{
			"/admin":                            "/login?next=%2Fadmin",
			"/admin/users":                      "/login?next=%2Fadmin%2Fusers",
			"/admin/invites":                    "/login?next=%2Fadmin%2Finvites",
			"/admin/settings":                   "/login?next=%2Fadmin%2Fsettings",
			"/admin/no-such-page":               "/login?next=%2Fadmin%2Fno-such-page",
			"/admin/users/" + m.ID + "/disable": "/login?next=%2Fadmin%2Fusers%2F" + m.ID + "%2Fdisable",
		} {
			r := f.get(t, path)
			if r.Code != http.StatusSeeOther || r.Header().Get("Location") != want {
				t.Errorf("GET %s: %d %q, want 303 %q", path, r.Code, r.Header().Get("Location"), want)
			}
		}
		for _, path := range []string{
			"/admin/users/" + m.ID + "/disable", "/admin/users/" + m.ID + "/make-admin",
			"/admin/users/" + m.ID + "/password-link", "/admin/invites", "/admin/settings",
		} {
			r := f.post(t, path, url.Values{"email": {"x@example.com"}})
			wantRedirect(t, r, "/login")
		}
		if u, _ := f.identity.User(context.Background(), m.ID); u.Disabled || u.IsAdmin() {
			t.Errorf("anonymous request changed the member: %+v", u)
		}
		if invs := countInvites(t, f); invs != 1 {
			t.Errorf("anonymous request created an invite: %d invites", invs)
		}
		// Setup answers for itself (404 here), not with the login redirect.
		wantStatus(t, f.get(t, "/setup"), http.StatusNotFound)
	})
}

// TestMembersGetNotFound: a signed-in member finds nothing under /admin:
// every path is the plain 404 auth card, with no admin shell, and no POST
// changes anything.
func TestMembersGetNotFound(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		m := f.member(t, "mia@example.com", "Mia Member")
		other := f.member(t, "bo@example.com", "Bo Member")
		f.signIn(t, m.ID)
		for _, path := range []string{"/admin", "/admin/users", "/admin/invites", "/admin/settings", "/admin/nope"} {
			r := f.get(t, path)
			wantStatus(t, r, http.StatusNotFound)
			wantContains(t, r.body, "Not found", "auth__card", `href="/"`)
			wantNotContains(t, r.body, "section-nav", "site-header", "Overview", "Users", adminEmail)
		}
		for _, path := range []string{
			"/admin/users/" + other.ID + "/disable", "/admin/users/" + other.ID + "/make-admin",
			"/admin/users/" + m.ID + "/make-admin", "/admin/users/" + other.ID + "/password-link",
			"/admin/invites", "/admin/settings",
		} {
			r := f.post(t, path, url.Values{"email": {"x@example.com"}})
			wantStatus(t, r, http.StatusNotFound)
			wantNotContains(t, r.body, "Set-password link", "/set-password?token=")
		}
		for _, id := range []string{m.ID, other.ID} {
			if u, _ := f.identity.User(context.Background(), id); u.Disabled || u.IsAdmin() {
				t.Errorf("member request changed %s: %+v", id, u)
			}
		}
		if invs := countInvites(t, f); invs != 2 {
			t.Errorf("member request created an invite: %d invites", invs)
		}
		if s, _ := f.identity.Settings(context.Background()); s != identity.DefaultSettings {
			t.Errorf("member request changed settings: %+v", s)
		}
		if n := countLinks(t, f); n != 0 {
			t.Errorf("member request made %d set-password links", n)
		}
		// The member's session is untouched.
		wantContains(t, f.get(t, "/elsewhere").body, "signed in as mia@example.com")
	})
}

// TestDemotedAdminLosesAccess: demotion takes Admin away on the next
// request, and the session keeps working everywhere else.
func TestDemotedAdminLosesAccess(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		b := f.googleAdmin(t, "bea@example.com", "Bea Admin")
		beaCookie := &http.Cookie{Name: sessionCookie, Value: f.env.Session(t, b.ID)}
		rootCookie := f.cookies[sessionCookie]

		f.cookies[sessionCookie] = beaCookie
		wantStatus(t, f.get(t, "/admin/users"), http.StatusOK)

		f.cookies[sessionCookie] = rootCookie
		wantRedirect(t, f.post(t, "/admin/users/"+b.ID+"/remove-admin", nil), "/admin/users")

		f.cookies[sessionCookie] = beaCookie
		r := f.get(t, "/admin/users")
		wantStatus(t, r, http.StatusNotFound)
		wantNotContains(t, r.body, "section-nav")
		wantContains(t, f.get(t, "/elsewhere").body, "signed in as bea@example.com")
	})
}

func TestCrossSiteRefused(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		m := f.member(t, "mia@example.com", "Mia Member")
		cross := map[string]string{"Sec-Fetch-Site": "cross-site"}
		for _, path := range []string{
			"/admin/users/" + m.ID + "/disable", "/admin/users/" + m.ID + "/make-admin",
			"/admin/users/" + m.ID + "/password-link", "/admin/invites", "/admin/settings",
		} {
			r := f.do(t, http.MethodPost, path, url.Values{"email": {"x@example.com"}}, cross)
			wantStatus(t, r, http.StatusForbidden)
			wantContains(t, r.body, "Request refused")
		}
		r := f.do(t, http.MethodPost, "/admin/users/"+m.ID+"/disable", url.Values{}, map[string]string{"Origin": "https://evil.example"})
		wantStatus(t, r, http.StatusForbidden)
		if u, _ := f.identity.User(context.Background(), m.ID); u.Disabled || u.IsAdmin() {
			t.Error("cross-site request changed a user")
		}
		if invs := countInvites(t, f); invs != 1 {
			t.Errorf("cross-site request created an invite: %d invites", invs)
		}
		if n := countLinks(t, f); n != 0 {
			t.Errorf("cross-site request made %d set-password links", n)
		}
		// Still signed in.
		wantStatus(t, f.get(t, "/admin/users"), http.StatusOK)

		// Setup refuses cross-site posts too.
		f.signOut()
		r = f.do(t, http.MethodPost, "/setup", url.Values{"token": {"x"}}, cross)
		wantStatus(t, r, http.StatusForbidden)
		wantContains(t, r.body, "Request refused", "auth__card")
	})
}

func TestFormTooLarge(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		r := f.post(t, "/admin/invites", url.Values{"email": {strings.Repeat("a", 10<<10)}})
		wantStatus(t, r, http.StatusRequestEntityTooLarge)
	})
}

// countLinks counts the set-password links ever made.
func countLinks(t *testing.T, f *fixture) int {
	t.Helper()
	var n int
	if err := f.env.DB.Read.QueryRowContext(context.Background(),
		`SELECT count(*) FROM invites WHERE kind = 'set_password'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// countInvites counts the team invitations ever made (members join through
// them, so each fixture member adds one).
func countInvites(t *testing.T, f *fixture) int {
	t.Helper()
	var n int
	if err := f.env.DB.Read.QueryRowContext(context.Background(),
		`SELECT count(*) FROM team_invites`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
