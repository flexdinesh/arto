package account_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/account"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/google"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
)

const (
	adminEmail = "admin@example.com"
	adminPass  = "correct horse battery"
	userEmail  = "member@example.com"
	userName   = "Mo Member"
)

type options struct {
	cookieNamespace string
	// noPassword turns password signup off (identity's Settings, applied
	// once the admin exists: see setupAs).
	noPassword bool
	// secure serves the site from an https BaseURL, so cookies are Secure
	// with __Host- names.
	secure bool
	// noGoogle leaves Google sign-in unconfigured.
	noGoogle bool
	// teams turns shared teams on ([teams] enabled).
	teams bool
	// rateLimit turns [rate_limit] enabled on.
	rateLimit bool
}

type fixture struct {
	env      *testkit.Env
	settings identity.Settings
	db       *store.DB
	id       *identity.Service
	posts    *posts.Service
	media    *media.Service
	clock    *testkit.Clock
	google   *fakeGoogle
	handler  http.Handler
	base     string
}

// fixtureOptions start every fixture's clock at the same time.
var fixtureOptions = testkit.Options{Start: time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)}

// eachFixture runs fn with a fixture on a fresh deployed database, as
// parallel subtests on Postgres and SQLite (testkit.EachDeployedWith).
func eachFixture(t *testing.T, o options, fn func(t *testing.T, f *fixture)) {
	t.Helper()
	kit := fixtureOptions
	kit.Teams = o.teams
	testkit.EachDeployedWith(t, kit, func(t *testing.T, env *testkit.Env) {
		fn(t, newFixture(t, env, o))
	})
}

func newFixture(t *testing.T, env *testkit.Env, o options) *fixture {
	t.Helper()
	site := ui.Site{Name: "testsite", BaseURL: "http://example.com"}
	if o.secure {
		site.BaseURL = "https://example.com"
	}
	if o.rateLimit {
		env.Identity = identity.NewService(env.DB, identity.Options{Now: env.Clock.Now, HashParams: testkit.CheapHash, Teams: o.teams, RateLimit: true})
	}
	g := newFakeGoogle()
	var googleAuth account.GoogleAuth = g
	if o.noGoogle {
		googleAuth = nil
	}
	auth := authn.New(env.Identity, authn.Options{Secure: site.Secure(), CookieNamespace: o.cookieNamespace})
	mux := http.NewServeMux()
	account.New(account.Options{
		Identity: env.Identity, Auth: auth, Posts: env.Posts, Now: env.Clock.Now,
		Notify: env.Notify, PushPublicKey: "test-vapid-public-key",
		Onboarding: onboarding.New(env.Identity, env.Posts),
		Google:     googleAuth,
		Site:       site,
	}).Register(mux)
	// Home stands in for the reading site, where sign-ins land.
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := authn.User(r.Context())
		if !ok {
			http.Error(w, "anonymous", http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, "home page for %s", u.Email)
	})
	return &fixture{
		env: env, settings: identity.Settings{PasswordSignup: !o.noPassword}, db: env.DB, id: env.Identity, posts: env.Posts, media: env.Media, clock: env.Clock,
		google: g, handler: auth.Middleware(mux), base: site.BaseURL,
	}
}

// setupAdmin creates the first (admin) account through the service and
// applies the fixture's settings.
func (f *fixture) setupAdmin(t *testing.T) identity.User {
	t.Helper()
	return f.setupAs(t, adminEmail, "Ada Admin")
}

// setupAs is setupAdmin with the admin's email and name.
func (f *fixture) setupAs(t *testing.T, email, name string) identity.User {
	t.Helper()
	u, err := f.id.Setup(context.Background(), identity.SetupInput{
		Email: email, DisplayName: name, Password: adminPass, SetupToken: f.env.SetupToken(t),
		TeamName: testkit.InstallationTeamName,
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	f.env.Settings(t, u, f.settings)
	return u
}

// member creates userEmail's member account (invite + Google, see
// testkit.Env.Member); it signs in with memberProfile().
func (f *fixture) member(t *testing.T, admin identity.User) identity.User {
	t.Helper()
	return f.env.Member(t, admin, userEmail, userName)
}

// invite issues a member invitation into the installation team for email
// and returns its token.
func (f *fixture) invite(t *testing.T, admin identity.User, email string) string {
	t.Helper()
	_, token, err := f.id.InviteToTeam(context.Background(), admin.ID, f.env.InstallationTeam(t).ID, email, identity.TeamMember)
	if err != nil {
		t.Fatalf("InviteToTeam: %v", err)
	}
	return token
}

// profile is the verified Google account testkit gives email (the one
// testkit.Env.Member signs up with).
func profile(email, name string) google.Profile { return google.Profile(testkit.Google(email, name)) }

func memberProfile() google.Profile { return profile(userEmail, userName) }

// fakeGoogle stands in for Google's consent page and token endpoint. A code
// is bound to the PKCE verifier of the flow it was issued for, as Google
// binds it to the challenge, so Exchange fails unless the handler passes the
// verifier it started that flow with.
type fakeGoogle struct {
	mu        sync.Mutex
	verifiers map[string]string // state → verifier, from AuthCodeURL
	codes     map[string]grant
	n         int
}

type grant struct {
	verifier string
	profile  google.Profile
}

func newFakeGoogle() *fakeGoogle {
	return &fakeGoogle{verifiers: map[string]string{}, codes: map[string]grant{}}
}

const googleAuthURL = "https://accounts.example/auth"

func (g *fakeGoogle) AuthCodeURL(state, verifier string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.verifiers[state] = verifier
	return googleAuthURL + "?" + url.Values{"state": {state}, "challenge": {verifier}}.Encode()
}

func (g *fakeGoogle) Exchange(_ context.Context, code, verifier string) (google.Profile, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	gr, ok := g.codes[code]
	if !ok {
		return google.Profile{}, errors.New("fake google: invalid_grant: unknown code")
	}
	delete(g.codes, code)
	if verifier == "" || verifier != gr.verifier {
		return google.Profile{}, errors.New("fake google: invalid_grant: PKCE verifier mismatch")
	}
	return gr.profile, nil
}

// code is what Google sends back after the user picks account p on the
// consent page of the flow started with state.
func (g *fakeGoogle) code(t *testing.T, state string, p google.Profile) string {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	v, ok := g.verifiers[state]
	if !ok {
		t.Fatalf("fake google: no flow started with state %q", state)
	}
	g.n++
	c := fmt.Sprintf("code-%d", g.n)
	g.codes[c] = grant{verifier: v, profile: p}
	return c
}

// browser carries cookies between requests like a real one.
type browser struct {
	f       *fixture
	cookies map[string]*http.Cookie
}

func (f *fixture) browser() *browser { return &browser{f: f, cookies: map[string]*http.Cookie{}} }

type response struct {
	*http.Response
	body string
}

func (b *browser) do(t *testing.T, method, target string, form url.Values, headers map[string]string) response {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, b.f.base+target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if method == http.MethodPost {
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Origin", b.f.base)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	b.f.handler.ServeHTTP(rec, req)
	res := rec.Result()
	res.Request = req // for failure messages
	for _, c := range res.Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
			continue
		}
		b.cookies[c.Name] = &http.Cookie{Name: c.Name, Value: c.Value}
	}
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return response{Response: res, body: string(data)}
}

func (b *browser) get(t *testing.T, target string) response {
	t.Helper()
	return b.do(t, http.MethodGet, target, nil, nil)
}

func (b *browser) post(t *testing.T, target string, form url.Values) response {
	t.Helper()
	return b.do(t, http.MethodPost, target, form, nil)
}

// login signs in with an email and password at /login.
func (b *browser) login(t *testing.T, email, password string) {
	t.Helper()
	res := b.post(t, "/login", url.Values{"email": {email}, "password": {password}})
	wantRedirect(t, res, "/")
}

// session gives the browser a session for userID made through the service,
// for users who could not sign in through a page.
func (b *browser) session(t *testing.T, userID string) {
	t.Helper()
	b.cookies["arto_session"] = &http.Cookie{Name: "arto_session", Value: b.f.env.Session(t, userID)}
}

// startGoogle GETs start (an /auth/google URL), checks it leads to Google
// and returns the flow's state and PKCE verifier from Google's URL.
func (b *browser) startGoogle(t *testing.T, start string) (state, verifier string) {
	t.Helper()
	res := b.get(t, start)
	wantStatus(t, res, http.StatusSeeOther)
	loc, err := url.Parse(res.Header.Get("Location"))
	if err != nil || loc.Scheme+"://"+loc.Host+loc.Path != googleAuthURL {
		t.Fatalf("GET %s: Location = %q, want Google", start, res.Header.Get("Location"))
	}
	state, verifier = loc.Query().Get("state"), loc.Query().Get("challenge")
	if state == "" || verifier == "" {
		t.Fatalf("GET %s: Google URL lacks state or PKCE: %s", start, loc)
	}
	return state, verifier
}

// callback is Google redirecting back with params.
func (b *browser) callback(t *testing.T, params url.Values) response {
	t.Helper()
	return b.get(t, "/auth/google/callback?"+params.Encode())
}

// google runs the whole Google flow from start with the user choosing
// account p, and returns the callback's response.
func (b *browser) google(t *testing.T, start string, p google.Profile) response {
	t.Helper()
	state, _ := b.startGoogle(t, start)
	return b.callback(t, url.Values{"state": {state}, "code": {b.f.google.code(t, state, p)}})
}

// loginGoogle signs in with Google account p, which must have an account.
func (b *browser) loginGoogle(t *testing.T, p google.Profile) {
	t.Helper()
	wantRedirect(t, b.google(t, "/auth/google", p), "/")
}

func wantStatus(t *testing.T, res response, want int) {
	t.Helper()
	if res.StatusCode != want {
		t.Fatalf("%s %s: status = %d, want %d\n%s", res.Request.Method, res.Request.URL, res.StatusCode, want, res.body)
	}
}

func wantRedirect(t *testing.T, res response, location string) {
	t.Helper()
	wantStatus(t, res, http.StatusSeeOther)
	if got := res.Header.Get("Location"); got != location {
		t.Fatalf("%s %s: Location = %q, want %q", res.Request.Method, res.Request.URL, got, location)
	}
}

func wantBody(t *testing.T, res response, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(res.body, s) {
			t.Errorf("%s %s: body lacks %q\n%s", res.Request.Method, res.Request.URL, s, res.body)
		}
	}
}

func wantNoBody(t *testing.T, res response, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(res.body, s) {
			t.Errorf("%s %s: body contains %q", res.Request.Method, res.Request.URL, s)
		}
	}
}

func sessionCookie(t *testing.T, res response) *http.Cookie {
	t.Helper()
	for _, c := range res.Cookies() {
		if strings.HasSuffix(c.Name, "arto_session") && c.MaxAge >= 0 {
			return c
		}
	}
	t.Fatalf("%s %s: no session cookie set", res.Request.Method, res.Request.URL)
	return nil
}

func wantNoSession(t *testing.T, res response) {
	t.Helper()
	for _, c := range res.Cookies() {
		if strings.HasSuffix(c.Name, "arto_session") && c.MaxAge >= 0 {
			t.Errorf("%s %s: session cookie set: %+v", res.Request.Method, res.Request.URL, c)
		}
	}
}

// Any account with a password signs in at /login, returning to next.
func TestPasswordLogin(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		f.setupAdmin(t)

		b := f.browser()
		res := b.get(t, "/login")
		wantStatus(t, res, http.StatusOK)
		wantBody(t, res, `action="/login"`, `autocomplete="current-password"`, `name="email"`)
		wantNoBody(t, res, `name="next"`)

		res = b.get(t, "/login?next=%2Fsettings%3Fq%3D1")
		wantBody(t, res, `name="next" value="/settings?q=1"`, `href="/auth/google?next=%2Fsettings%3Fq%3D1"`)
		res = b.post(t, "/login", url.Values{"email": {adminEmail}, "password": {adminPass}, "next": {"/settings?q=1"}})
		wantRedirect(t, res, "/settings?q=1")
		sessionCookie(t, res)
		wantBody(t, b.get(t, "/"), "home page for "+adminEmail)

		for _, bad := range []string{"//evil.example", "https://evil.example/", `/\evil.example`} {
			c := f.browser()
			res := c.post(t, "/login", url.Values{"email": {adminEmail}, "password": {adminPass}, "next": {bad}})
			wantRedirect(t, res, "/")
		}
		// Email is matched case-insensitively.
		f.browser().login(t, strings.ToUpper(adminEmail), adminPass)
	})
}

// Wrong passwords, unknown emails and Google members (who have no password)
// all get the same answer.
func TestPasswordLoginGenericErrors(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		f.member(t, admin)
		b := f.browser()
		for _, form := range []url.Values{
			{"email": {adminEmail}, "password": {"wrong password!"}},
			{"email": {"nobody@example.com"}, "password": {adminPass}},
			{"email": {userEmail}, "password": {adminPass}},
			{"email": {userEmail}, "password": {""}},
		} {
			res := b.post(t, "/login", form)
			wantStatus(t, res, http.StatusUnauthorized)
			wantBody(t, res, "Email or password is incorrect.", `role="alert"`, `value="`+form.Get("email")+`"`)
			if pw := form.Get("password"); pw != "" {
				wantNoBody(t, res, pw)
			}
			if len(res.Cookies()) != 0 {
				t.Errorf("cookies set on failed sign-in: %v", res.Cookies())
			}
		}
	})
}

func TestPasswordLoginThrottled(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{rateLimit: true}, func(t *testing.T, f *fixture) {
		f.setupAdmin(t)
		b := f.browser()
		bad := url.Values{"email": {adminEmail}, "password": {"wrong password!"}}
		for i := range 10 {
			if res := b.post(t, "/login", bad); res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("attempt %d: status = %d, want 401", i+1, res.StatusCode)
			}
		}
		f.clock.Advance(30 * time.Second)
		// Even the right password is refused while throttled.
		res := b.post(t, "/login", url.Values{"email": {adminEmail}, "password": {adminPass}})
		wantStatus(t, res, http.StatusTooManyRequests)
		wantBody(t, res, "Try again in 15 minutes.")
		wantNoSession(t, res)
		if got := res.Header.Get("Retry-After"); got != "870" {
			t.Errorf("Retry-After = %q, want 870", got)
		}

		f.clock.Advance(14*time.Minute + 30*time.Second)
		b.login(t, adminEmail, adminPass)
	})
}

func TestPasswordLoginDisabled(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		// No service op disables the only admin; an operator can in the database.
		if _, err := f.db.Write.ExecContext(context.Background(), `UPDATE users SET disabled_at = $1 WHERE id = $2`, f.db.TimeArg(f.clock.Now()), admin.ID); err != nil {
			t.Fatal(err)
		}
		b := f.browser()
		res := b.post(t, "/login", url.Values{"email": {adminEmail}, "password": {adminPass}})
		wantStatus(t, res, http.StatusForbidden)
		wantBody(t, res, "This account is disabled.")
		wantNoSession(t, res)
		// Without the right password it does not say the account is disabled.
		res = b.post(t, "/login", url.Values{"email": {adminEmail}, "password": {"wrong password!"}})
		wantStatus(t, res, http.StatusUnauthorized)
		wantNoBody(t, res, "This account is disabled.")
	})
}

func TestLogoutEndsSession(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		b := f.browser()
		b.login(t, adminEmail, adminPass)
		// This device's notifications stop with the session.
		wantStatus(t, b.postJSON(t, "/settings/notifications/subscription", pushSubscription(t, fcm+"phone"), nil), http.StatusNoContent)
		stolen := map[string]*http.Cookie{}
		for k, v := range b.cookies {
			stolen[k] = v
		}

		wantStatus(t, b.get(t, "/logout"), http.StatusMethodNotAllowed)

		res := b.post(t, "/logout", url.Values{})
		wantRedirect(t, res, "/login")
		cleared := false
		for _, c := range res.Cookies() {
			if c.Name == "arto_session" && c.MaxAge < 0 && c.Value == "" {
				cleared = true
			}
		}
		if !cleared {
			t.Errorf("logout did not clear the cookie: %v", res.Cookies())
		}
		wantRedirect(t, b.get(t, "/settings"), "/login?next=%2Fsettings")

		// The old token no longer works even if the browser kept it.
		replay := f.browser()
		replay.cookies = stolen
		wantRedirect(t, replay.get(t, "/settings"), "/login?next=%2Fsettings")
		if got, err := f.env.Notify.Devices(context.Background(), admin.ID, nil); err != nil || len(got) != 0 {
			t.Errorf("devices after sign-out = %+v, %v", got, err)
		}
	})
}

func TestCrossSitePostRefused(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		ctx := context.Background()
		f.env.Persona(t, admin.ID, "ada", "Ada")
		conn := f.connection(t, admin.ID, "client", "Agent")
		b := f.browser()
		b.login(t, adminEmail, adminPass)

		form := url.Values{"display_name": {"Evil"}, "handle": {"evil"}, "name": {"Evil"}, "confirm": {"yes"}, "default_visibility": {"link"}}
		for _, target := range []string{
			"/logout", "/login", "/settings/profile", "/settings/password", "/settings/posts",
			"/settings/personas", "/settings/personas/ada", "/settings/personas/ada/archive", "/settings/personas/ada/delete",
			"/settings/connections/" + conn.ID + "/revoke",
		} {
			for _, hdr := range []map[string]string{
				{"Sec-Fetch-Site": "cross-site"},
				{"Sec-Fetch-Site": "", "Origin": "https://evil.example"},
			} {
				wantStatus(t, b.do(t, http.MethodPost, target, form, hdr), http.StatusForbidden)
			}
		}
		cross := map[string]string{"Origin": "https://attacker.example", "Sec-Fetch-Site": "cross-site"}
		wantStatus(t, b.postJSON(t, "/settings/notifications/subscription", pushSubscription(t, fcm+"x"), cross), http.StatusForbidden)

		// Nothing changed, and the session survived.
		if u := f.user(t, admin.ID); u.DisplayName != "Ada Admin" {
			t.Errorf("admin = %+v", u)
		}
		if got := personaHandles(t, f, admin.ID); len(got) != 1 || got[0] != "ada" {
			t.Errorf("personas = %v", got)
		}
		if p, err := f.posts.Persona(ctx, admin.ID, "ada"); err != nil || p.Archived {
			t.Errorf("persona = %+v, %v", p, err)
		}
		if _, err := f.id.CheckOAuthConnection(ctx, conn.ID); err != nil {
			t.Errorf("connection revoked: %v", err)
		}
		if v, err := f.posts.DefaultVisibility(ctx, f.env.Actor(admin.ID)); err != nil || v != posts.VisibilityPrivate {
			t.Errorf("DefaultVisibility = %q, %v", v, err)
		}
		if got, err := f.env.Notify.Devices(ctx, admin.ID, nil); err != nil || len(got) != 0 {
			t.Errorf("devices = %+v, %v", got, err)
		}
		wantStatus(t, b.get(t, "/settings"), http.StatusOK)
	})
}

// Anonymous visitors are sent to log in and change nothing; script requests
// get a JSON 401.
func TestAnonymousSettingsRefused(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		f.env.Persona(t, admin.ID, "ada", "Ada")
		b := f.browser()
		for _, target := range []string{
			"/settings", "/settings/personas", "/settings/personas/ada",
			"/settings/connections", "/settings/notifications",
		} {
			wantRedirect(t, b.get(t, target), "/login?next="+url.QueryEscape(target))
		}
		for _, target := range []string{
			"/settings/profile", "/settings/password", "/settings/posts", "/settings/personas",
			"/settings/personas/ada/archive", "/settings/personas/ada/delete",
			"/settings/connections/x/revoke", "/settings/notifications/devices/x/remove",
		} {
			wantRedirect(t, b.post(t, target, url.Values{"confirm": {"yes"}, "name": {"x"}, "handle": {"x"}, "display_name": {"X"}}), "/login")
		}
		res := b.postJSON(t, "/settings/notifications/subscription", pushSubscription(t, fcm+"x"), nil)
		wantStatus(t, res, http.StatusUnauthorized)
		jsonError(t, res)
		if got := personaHandles(t, f, admin.ID); len(got) != 1 {
			t.Errorf("anonymous POSTs changed personas: %v", got)
		}
		if p, err := f.posts.Persona(context.Background(), admin.ID, "ada"); err != nil || p.Archived {
			t.Errorf("persona = %+v, %v", p, err)
		}
	})
}

func TestSignInPagesUnfurlAsTheSite(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		token := f.invite(t, admin, "ivy@example.com")
		for _, path := range []string{"/login?next=%2Fp%2Fsecret", "/join/" + token} {
			res := f.browser().get(t, path)
			wantStatus(t, res, http.StatusOK)
			// Nothing about the private link or the invite leaks into it.
			wantBody(t, res, `<meta property="og:title" content="testsite">`)
			wantNoBody(t, res, `og:url" content="http://example.com/p/`, `og:url" content="http://example.com/join/`, token+`" property`)
		}
	})
}

func TestSettingsPasswordKeepsCurrentSessionOnly(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		f.setupAdmin(t)
		a, other := f.browser(), f.browser()
		a.login(t, adminEmail, adminPass)
		other.login(t, adminEmail, adminPass)

		// A wrong current password changes nothing and never echoes secrets.
		res := a.post(t, "/settings/password", url.Values{"current_password": {"not it at all"}, "new_password": {"brand new password"}})
		wantStatus(t, res, http.StatusUnprocessableEntity)
		wantNoBody(t, res, "not it at all", "brand new password")

		res = a.post(t, "/settings/password", url.Values{"current_password": {adminPass}, "new_password": {"brand new password"}})
		wantRedirect(t, res, "/settings?notice=password-changed")
		wantStatus(t, a.get(t, "/settings"), http.StatusOK)
		wantRedirect(t, other.get(t, "/settings"), "/login?next=%2Fsettings")

		fresh := f.browser()
		wantStatus(t, fresh.post(t, "/login", url.Values{"email": {adminEmail}, "password": {adminPass}}), http.StatusUnauthorized)
		fresh.login(t, adminEmail, "brand new password")
	})
}

// Google members have no password: no form, and the endpoint is not there
// for them.
func TestSettingsPasswordNotForMembers(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		f.member(t, admin)
		a, other := f.browser(), f.browser()
		a.loginGoogle(t, memberProfile())
		other.loginGoogle(t, memberProfile())

		res := a.get(t, "/settings")
		wantStatus(t, res, http.StatusOK)
		wantNoBody(t, res, `action="/settings/password"`, "current_password", "new_password", `id="password-heading"`)

		res = a.post(t, "/settings/password", url.Values{"current_password": {""}, "new_password": {"brand new password"}})
		wantStatus(t, res, http.StatusNotFound)
		// Nothing changed: no password to sign in with, other sessions intact.
		if _, err := f.id.Login(context.Background(), userEmail, "brand new password"); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Errorf("Login with the attempted password = %v, want ErrInvalidCredentials", err)
		}
		wantStatus(t, other.get(t, "/settings"), http.StatusOK)
		wantStatus(t, a.get(t, "/settings"), http.StatusOK)
	})
}

func TestCookieAttributes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		secure bool
		name   string
	}{{false, "arto_session"}, {true, "__Host-arto_session"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eachFixture(t, options{secure: tc.secure}, func(t *testing.T, f *fixture) {
				f.setupAdmin(t)
				res := f.browser().post(t, "/login", url.Values{"email": {adminEmail}, "password": {adminPass}})
				c := sessionCookie(t, res)
				if c.Name != tc.name || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure != tc.secure || c.Domain != "" {
					t.Errorf("secure=%v: cookie = %+v", tc.secure, c)
				}
				if !c.Expires.Equal(f.clock.Now().Add(identity.SessionIdle)) {
					t.Errorf("secure=%v: Expires = %v", tc.secure, c.Expires)
				}
			})
		})
	}
}

func TestResponseHeaders(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		b := f.browser()
		for _, target := range []string{
			"/login", "/signup", "/signup?invite=x", "/auth/google", "/auth/google/callback",
		} {
			res := b.get(t, target)
			for k, want := range map[string]string{
				"Cache-Control":          "no-store",
				"X-Robots-Tag":           "noindex",
				"X-Content-Type-Options": "nosniff",
				"Referrer-Policy":        "same-origin",
				"X-Frame-Options":        "DENY",
			} {
				if got := res.Header.Get(k); got != want {
					t.Errorf("GET %s: %s = %q, want %q", target, k, got, want)
				}
			}
			if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "form-action 'self'") {
				t.Errorf("GET %s: CSP = %q", target, csp)
			}
		}
		for _, p := range []string{"/logout", "/settings/profile", "/settings/password"} {
			res := b.get(t, p)
			wantStatus(t, res, http.StatusMethodNotAllowed)
			if got := res.Header.Get("Allow"); got != "POST" {
				t.Errorf("GET %s: Allow = %q", p, got)
			}
		}
	})
}

func TestFormBodyLimit(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		f.setupAdmin(t)
		res := f.browser().post(t, "/login", url.Values{"email": {adminEmail}, "password": {strings.Repeat("x", 9<<10)}})
		wantStatus(t, res, http.StatusRequestEntityTooLarge)
		wantNoSession(t, res)
	})
}
