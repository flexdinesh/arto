package authn_test

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

type fixture struct {
	svc   *identity.Service
	db    *store.DB
	clock *testkit.Clock
	user  identity.User
}

// eachFixture runs fn on a deployed env with a signed-up admin, once per
// engine.
func eachFixture(t *testing.T, fn func(t *testing.T, f fixture)) {
	t.Helper()
	testkit.EachDeployedWith(t, testkit.Options{Start: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}, func(t *testing.T, env *testkit.Env) {
		u := env.Admin(t, "admin@example.com", "Admin")
		fn(t, fixture{svc: env.Identity, db: env.DB, clock: env.Clock, user: u})
	})
}

func (f fixture) session(t *testing.T) identity.Session {
	t.Helper()
	s, err := f.svc.StartSession(context.Background(), f.user.ID, "test")
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	return s
}

func (f fixture) lastSeen(t *testing.T, token string) time.Time {
	t.Helper()
	h := sha256.Sum256([]byte(token))
	var seen time.Time
	if err := f.db.Read.QueryRowContext(context.Background(),
		`SELECT last_seen_at FROM sessions WHERE token_hash = $1`, h[:]).Scan(store.ScanTime(&seen)); err != nil {
		t.Fatalf("read last_seen_at: %v", err)
	}
	return seen
}

type result struct {
	user   identity.User
	ok     bool
	token  string
	stable bool
}

// serve runs one request through the middleware. When callUser is set the
// handler asks for the user before writing the response.
func serve(a *authn.Authn, cookie *http.Cookie, callUser bool) (result, *http.Response) {
	var res result
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res.token = authn.SessionToken(r.Context())
		if callUser {
			res.user, res.ok = authn.User(r.Context())
			// A second call returns the memoized result.
			u, ok := authn.User(r.Context())
			res.stable = u.ID == res.user.ID && ok == res.ok
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return res, rec.Result()
}

func findCookie(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestSessionCookieAttributes(t *testing.T) {
	t.Parallel()
	eachFixture(t, func(t *testing.T, f fixture) {
		expires := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
		cases := []struct {
			secure    bool
			name      string
			namespace string
		}{
			{true, "__Host-arto_session", ""},
			{false, "arto_session", ""},
			{true, "__Host-arto_session_tree-a", "tree-a"},
			{false, "arto_session_tree-a", "tree-a"},
		}
		for _, tc := range cases {
			a := authn.New(f.svc, authn.Options{Secure: tc.secure, CookieNamespace: tc.namespace})

			rec := httptest.NewRecorder()
			a.SetSession(rec, identity.Session{Token: "tok123", ExpiresAt: expires})
			cs := rec.Result().Cookies()
			if len(cs) != 1 {
				t.Fatalf("secure=%v: cookies = %v", tc.secure, cs)
			}
			c := cs[0]
			if c.Name != tc.name || c.Value != "tok123" || c.Path != "/" || c.Domain != "" ||
				!c.HttpOnly || c.Secure != tc.secure || c.SameSite != http.SameSiteLaxMode ||
				!c.Expires.Equal(expires) {
				t.Errorf("secure=%v: SetSession cookie = %+v", tc.secure, c)
			}

			rec = httptest.NewRecorder()
			a.ClearSession(rec)
			cs = rec.Result().Cookies()
			if len(cs) != 1 {
				t.Fatalf("secure=%v: clear cookies = %v", tc.secure, cs)
			}
			c = cs[0]
			if c.Name != tc.name || c.Value != "" || c.MaxAge >= 0 || c.Path != "/" ||
				!c.HttpOnly || c.Secure != tc.secure || c.SameSite != http.SameSiteLaxMode {
				t.Errorf("secure=%v: ClearSession cookie = %+v", tc.secure, c)
			}
		}
	})
}

func TestMiddlewareResolvesUser(t *testing.T) {
	t.Parallel()
	eachFixture(t, func(t *testing.T, f fixture) {
		s := f.session(t)
		for _, secure := range []bool{true, false} {
			a := authn.New(f.svc, authn.Options{Secure: secure})
			name := "arto_session"
			wrong := "__Host-arto_session"
			if secure {
				name, wrong = wrong, name
			}

			res, resp := serve(a, &http.Cookie{Name: name, Value: s.Token}, true)
			if !res.ok || res.user.ID != f.user.ID {
				t.Fatalf("secure=%v: User = %+v, %v; want %s", secure, res.user, res.ok, f.user.ID)
			}
			if res.token != s.Token || !res.stable {
				t.Errorf("secure=%v: SessionToken = %q, stable = %v", secure, res.token, res.stable)
			}
			if len(resp.Cookies()) != 0 {
				t.Errorf("secure=%v: valid session set cookies %v", secure, resp.Cookies())
			}

			// The other mode's cookie name is ignored.
			res, resp = serve(a, &http.Cookie{Name: wrong, Value: s.Token}, true)
			if res.ok || res.token != "" || len(resp.Cookies()) != 0 {
				t.Errorf("secure=%v: wrong cookie name: %+v, cookies %v", secure, res, resp.Cookies())
			}
		}
	})
}

func TestMiddlewareClearsBadCookie(t *testing.T) {
	t.Parallel()
	eachFixture(t, func(t *testing.T, f fixture) {
		a := authn.New(f.svc, authn.Options{Secure: true})
		const name = "__Host-arto_session"
		expired := f.session(t)
		f.clock.Advance(identity.SessionIdle)

		for _, token := range []string{"not-a-real-token", expired.Token} {
			res, resp := serve(a, &http.Cookie{Name: name, Value: token}, true)
			if res.ok || res.user.ID != "" {
				t.Errorf("token %q: user = %+v, want anonymous", token, res.user)
			}
			c := findCookie(resp, name)
			if c == nil || c.MaxAge >= 0 || c.Value != "" {
				t.Errorf("token %q: clearing cookie = %+v, want MaxAge<0", token, c)
			}
		}
	})
}

func TestMiddlewareIsLazy(t *testing.T) {
	t.Parallel()
	eachFixture(t, func(t *testing.T, f fixture) {
		a := authn.New(f.svc, authn.Options{})
		s := f.session(t)
		started := f.clock.Now()
		f.clock.Advance(2 * time.Hour)
		cookie := &http.Cookie{Name: "arto_session", Value: s.Token}

		res, resp := serve(a, cookie, false)
		if res.token != s.Token {
			t.Errorf("SessionToken = %q, want the cookie value", res.token)
		}
		if len(resp.Cookies()) != 0 {
			t.Errorf("lazy request set cookies %v", resp.Cookies())
		}
		if got := f.lastSeen(t, s.Token); !got.Equal(started) {
			t.Fatalf("last_seen_at = %v after request without User, want unchanged %v", got, started)
		}

		// A bad cookie is not cleared unless the handler asks for the user.
		_, resp = serve(a, &http.Cookie{Name: "arto_session", Value: "bogus"}, false)
		if len(resp.Cookies()) != 0 {
			t.Errorf("lazy request with bad cookie set cookies %v", resp.Cookies())
		}

		res, _ = serve(a, cookie, true)
		if !res.ok {
			t.Fatal("User = anonymous, want signed in")
		}
		if got := f.lastSeen(t, s.Token); !got.Equal(f.clock.Now()) {
			t.Fatalf("last_seen_at = %v after User, want %v", got, f.clock.Now())
		}
	})
}

// TestTeam: the request's team is the local owner's binding, or a session
// user's membership of the installation team; a user outside it has none.
func TestTeam(t *testing.T) {
	t.Parallel()
	t.Run("local", func(t *testing.T) {
		t.Parallel()
		m := identity.Membership{Team: identity.Team{ID: store.DefaultTeamID}, Role: identity.TeamAdmin}
		ctx := authn.WithLocalOwner(context.Background(), identity.User{ID: "owner"}, m)
		if got, ok := authn.Team(ctx); !ok || got.Team.ID != store.DefaultTeamID || got.Role != identity.TeamAdmin {
			t.Fatalf("Team = %+v, %v", got, ok)
		}
		if _, ok := authn.Team(context.Background()); ok {
			t.Fatal("Team without a binding or session = true")
		}
	})
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, env *testkit.Env) {
		ctx := context.Background()
		admin := env.Admin(t, "admin@example.com", "Admin")
		member := env.Member(t, admin, "member@example.com", "Member")
		// outsider is in Ops only, not the installation team.
		res, err := env.Identity.CreateTeam(ctx, admin.ID, identity.CreateTeamInput{Name: "Ops", AdminEmail: "outsider@example.com"})
		if err != nil {
			t.Fatal(err)
		}
		outsider, err := env.Identity.Signup(ctx, identity.SignupInput{TeamInvite: res.Token, Google: testkit.Google("outsider@example.com", "Outsider")})
		if err != nil {
			t.Fatal(err)
		}
		a := authn.New(env.Identity, authn.Options{})
		// team resolves the request's team for userID, on a /t/{slug}/
		// request when slug is set, with the last-team cookie when cookie is.
		team := func(userID, slug, cookie string) (identity.Membership, bool) {
			t.Helper()
			var m identity.Membership
			var ok bool
			h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, signedIn := authn.User(r.Context()); signedIn != (userID != "") {
					t.Errorf("user %q: signed in = %v", userID, signedIn)
				}
				ctx := r.Context()
				if slug != "" {
					ctx = authn.WithTeamSlug(ctx, slug)
				}
				m, ok = authn.Team(ctx)
			}))
			req := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
			if userID != "" {
				req.AddCookie(&http.Cookie{Name: "arto_session", Value: env.Session(t, userID)})
			}
			if cookie != "" {
				req.AddCookie(&http.Cookie{Name: "arto_team", Value: cookie})
			}
			h.ServeHTTP(httptest.NewRecorder(), req)
			return m, ok
		}
		if m, ok := team(member.ID, "", ""); !ok || m.Team.ID != store.DefaultTeamID || m.Role != identity.TeamMember {
			t.Errorf("member: Team = %+v, %v", m, ok)
		}
		// Teams on: the first team by name, whichever it is.
		if m, ok := team(outsider.ID, "", ""); !ok || m.Team.ID != res.Team.ID {
			t.Errorf("outsider: Team = %+v, %v, want Ops", m, ok)
		}
		// A slug answers only that team's membership; the cookie only hints.
		if m, ok := team(outsider.ID, "ops", ""); !ok || m.Team.ID != res.Team.ID {
			t.Errorf("outsider on /t/ops/: Team = %+v, %v", m, ok)
		}
		for _, slug := range []string{"ops", "nope", "Bad Slug"} {
			if m, ok := team(member.ID, slug, res.Team.ID); ok {
				t.Errorf("member on /t/%s/: Team = %+v, want none", slug, m)
			}
		}
		if m, ok := team(member.ID, "", res.Team.ID); !ok || m.Team.ID != store.DefaultTeamID {
			t.Errorf("member with a foreign team cookie: Team = %+v, %v", m, ok)
		}
		if m, ok := team("", "", ""); ok {
			t.Errorf("anonymous: Team = %+v, want none", m)
		}
	})
}

func TestSafeNext(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"":                    "/",
		"/":                   "/",
		"/ok?q=1":             "/ok?q=1",
		"/admin/users#top":    "/admin/users#top",
		"//evil.com":          "/",
		"//evil.com/path":     "/",
		`/\evil`:              "/",
		`/\/evil.com`:         "/",
		"https://x":           "/",
		"http://example.com/": "/",
		"javascript:alert(1)": "/",
		"evil.com":            "/",
		"/a\r\nb":             "/",
		"/a\tb":               "/",
		"/%zz":                "/",
	}
	for in, want := range cases {
		if got := authn.SafeNext(in); got != want {
			t.Errorf("SafeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSameOrigin(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{"no headers", nil, true},
		{"fetch same-origin", map[string]string{"Sec-Fetch-Site": "same-origin"}, true},
		{"fetch none", map[string]string{"Sec-Fetch-Site": "none"}, true},
		{"fetch cross-site", map[string]string{"Sec-Fetch-Site": "cross-site"}, false},
		{"fetch same-site", map[string]string{"Sec-Fetch-Site": "same-site"}, false},
		{"origin match", map[string]string{"Origin": "http://example.com"}, true},
		{"origin match other case", map[string]string{"Origin": "https://EXAMPLE.com"}, true},
		{"origin mismatch", map[string]string{"Origin": "http://evil.com"}, false},
		{"origin port mismatch", map[string]string{"Origin": "http://example.com:8080"}, false},
		{"origin null", map[string]string{"Origin": "null"}, false},
		{"origin malformed", map[string]string{"Origin": "http://[::1"}, false},
		{"origin no scheme", map[string]string{"Origin": "::"}, false},
		{"both ok", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://example.com"}, true},
		{"fetch ok origin bad", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://evil.com"}, false},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(http.MethodPost, "http://example.com/admin/x", nil)
		for k, v := range tc.headers {
			r.Header.Set(k, v)
		}
		if got := authn.SameOrigin(r); got != tc.want {
			t.Errorf("%s: SameOrigin = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLoginRedirect(t *testing.T) {
	t.Parallel()
	cases := []struct {
		method, target, want string
	}{
		{http.MethodGet, "/admin/users?page=2", "/login?next=%2Fadmin%2Fusers%3Fpage%3D2"},
		{http.MethodGet, "/settings", "/login?next=%2Fsettings"},
		{http.MethodGet, "/", "/login"},
		{http.MethodPost, "/admin/users", "/login"},
		{http.MethodPost, "/", "/login"},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(tc.method, "http://example.com"+tc.target, nil)
		rec := httptest.NewRecorder()
		authn.LoginRedirect(rec, r)
		if rec.Code != http.StatusSeeOther {
			t.Errorf("%s %s: status = %d, want 303", tc.method, tc.target, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != tc.want {
			t.Errorf("%s %s: Location = %q, want %q", tc.method, tc.target, got, tc.want)
		}
	}
}

// Only trusted proxies' X-Forwarded-For counts, read from the right: what a
// client puts there itself never names its address.
func TestClientAddr(t *testing.T) {
	t.Parallel()
	proxied := authn.New(nil, authn.Options{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}})
	direct := authn.New(nil, authn.Options{})
	for _, tc := range []struct {
		name      string
		auth      *authn.Authn
		peer      string
		forwarded []string
		want      string
	}{
		{"direct", direct, "192.0.2.1:4000", nil, "192.0.2.1"},
		{"untrusted header", direct, "192.0.2.1:4000", []string{"198.51.100.7"}, "192.0.2.1"},
		{"untrusted peer", proxied, "192.0.2.1:4000", []string{"198.51.100.7"}, "192.0.2.1"},
		{"one proxy", proxied, "10.0.0.1:4000", []string{"198.51.100.7"}, "198.51.100.7"},
		{"spoofed entry", proxied, "10.0.0.1:4000", []string{"203.0.113.9, 198.51.100.7"}, "198.51.100.7"},
		{"two proxies, two headers", proxied, "10.0.0.1:4000", []string{"203.0.113.9, 198.51.100.7", "10.0.0.2"}, "198.51.100.7"},
		{"no header", proxied, "10.0.0.1:4000", nil, "10.0.0.1"},
		{"mapped", direct, "[::ffff:192.0.2.1]:4000", nil, "192.0.2.1"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tc.peer
		r.Header["X-Forwarded-For"] = tc.forwarded
		if got := tc.auth.ClientAddr(r).String(); got != tc.want {
			t.Errorf("%s: ClientAddr = %s, want %s", tc.name, got, tc.want)
		}
	}
}
