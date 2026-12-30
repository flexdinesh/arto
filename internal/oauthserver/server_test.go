package oauthserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
	"github.com/modelcontextprotocol/go-sdk/auth"
)

const issuer = "https://arto.example"
const (
	callback    = "http://127.0.0.1:48321/callback"
	webCallback = "https://client.example/callback"
)

type fixture struct {
	e        *testkit.Env
	h        *Handler
	serve    http.Handler
	user     identity.User
	login    *http.Cookie
	browser  *http.Cookie
	client   string
	verifier string
	state    string
	// callback is the redirect the client asks for.
	callback string
}

// newFixture builds the OAuth server on e, a deployed env from
// testkit.EachDeployedWith with Start at the wall clock.
func newFixture(t *testing.T, e *testkit.Env) *fixture {
	t.Helper()
	f := &fixture{e: e, user: e.Admin(t, "owner@example.com", "Owner"), verifier: strings.Repeat("v", 43), state: randomValue(), callback: callback}
	f.login = &http.Cookie{Name: "__Host-arto_session", Value: e.Session(t, f.user.ID)}
	f.restart(t)
	r := httptest.NewRequest(http.MethodPost, issuer+"/oauth/register", strings.NewReader(`{"client_name":"Coding agent","redirect_uris":["http://127.0.0.1/callback","`+webCallback+`"],"grant_types":["authorization_code","refresh_token"],"token_endpoint_auth_method":"none"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.serve.ServeHTTP(w, r)
	if w.Code != http.StatusCreated {
		t.Fatalf("registration: %d %s", w.Code, w.Body.String())
	}
	var meta ClientMetadata
	if err := json.Unmarshal(w.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	f.client = meta.ClientID
	return f
}

// deployed is the fixture's env options: Fosite compares token lifetimes
// with the wall clock, so the fake clock starts there.
func deployed() testkit.Options { return testkit.Options{Start: time.Now().UTC()} }

func (f *fixture) restart(t *testing.T) {
	t.Helper()
	var err error
	a := authn.New(f.e.Identity, authn.Options{Secure: true})
	f.h, err = New(context.Background(), Options{Identity: f.e.Identity, Auth: a, Site: ui.Site{BaseURL: issuer}, Now: f.e.Clock.Now, Logger: slog.New(slog.NewTextHandler(os.Stderr, nil)), Teams: f.e.Identity.TeamsEnabled()})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	f.h.Register(mux)
	f.serve = a.Middleware(mux)
}

func (f *fixture) request(method, path string, form url.Values, signed bool) *httptest.ResponseRecorder {
	var body strings.Reader
	if form != nil {
		body = *strings.NewReader(form.Encode())
	}
	r := httptest.NewRequest(method, issuer+path, &body)
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if signed {
		r.AddCookie(f.login)
	}
	if f.browser != nil {
		r.AddCookie(f.browser)
	}
	if method == http.MethodPost && path == "/oauth/authorize" {
		r.Header.Set("Origin", issuer)
	}
	w := httptest.NewRecorder()
	f.serve.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == "__Host-arto_oauth" {
			f.browser = c
		}
	}
	return w
}

func (f *fixture) authorizeForm() url.Values {
	hash := sha256.Sum256([]byte(f.verifier))
	return url.Values{"client_id": {f.client}, "redirect_uri": {f.callback}, "response_type": {"code"}, "scope": {"mcp offline_access"}, "state": {f.state},
		"resource": {issuer + "/mcp"}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])}}
}

func hidden(t *testing.T, body, name string) string {
	t.Helper()
	m := regexp.MustCompile(`name="` + regexp.QuoteMeta(name) + `" value="([^"]*)"`).FindStringSubmatch(body)
	if len(m) != 2 {
		t.Fatalf("missing %s in %s", name, body)
	}
	return html.UnescapeString(m[1])
}

// consentForm allows the consent page body, in its only team when the page
// sends one as a hidden field.
func consentForm(t *testing.T, body string) url.Values {
	t.Helper()
	form := url.Values{"request": {hidden(t, body, "request")}, "nonce": {hidden(t, body, "nonce")}, "decision": {"allow"}}
	if m := regexp.MustCompile(`type="hidden" name="team" value="([^"]*)"`).FindStringSubmatch(body); m != nil {
		form.Set("team", html.UnescapeString(m[1]))
	}
	return form
}

func (f *fixture) approve(t *testing.T) string {
	t.Helper()
	return f.approveTeam(t, "")
}

// approveTeam approves in team, or with an empty team in the page's only
// team (or without consent when it is remembered).
func (f *fixture) approveTeam(t *testing.T, team string) string {
	t.Helper()
	w := f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, true)
	if w.Code == http.StatusOK {
		form := consentForm(t, w.Body.String())
		if team != "" {
			form.Set("team", team)
		}
		w = f.request(http.MethodPost, "/oauth/authorize", form, true)
	}
	if w.Code != http.StatusSeeOther && w.Code != http.StatusFound {
		t.Fatalf("approve: %d %s", w.Code, w.Body.String())
	}
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme+"://"+u.Host+u.Path != f.callback {
		t.Fatalf("callback: %s", u)
	}
	if u.Query().Get("state") != f.state {
		t.Fatalf("state lost: %s", u)
	}
	code := u.Query().Get("code")
	if code == "" {
		t.Fatalf("missing code: %s", u)
	}
	return code
}

type tokens struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
	Error   string `json:"error"`
}

func tokenJSON(t *testing.T, w *httptest.ResponseRecorder) tokens {
	t.Helper()
	var out tokens
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func (f *fixture) codeForm(code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "client_id": {f.client}, "code": {code}, "code_verifier": {f.verifier}, "redirect_uri": {f.callback}, "resource": {issuer + "/mcp"}}
}
func (f *fixture) refreshForm(refresh string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "client_id": {f.client}, "refresh_token": {refresh}, "resource": {issuer + "/mcp"}}
}
func (f *fixture) exchange(t *testing.T, code string) tokens {
	t.Helper()
	w := f.request(http.MethodPost, "/oauth/token", f.codeForm(code), false)
	if w.Code != http.StatusOK {
		t.Fatalf("exchange: %d %s", w.Code, w.Body.String())
	}
	out := tokenJSON(t, w)
	if out.Access == "" || out.Refresh == "" || out.Expires <= 0 || out.Expires > 600 {
		t.Fatalf("bad tokens: %#v", out)
	}
	return out
}

func TestProtocolIssueRestartRefreshReplay(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		code := f.approve(t)
		issued := f.exchange(t, code)
		info, err := f.h.TokenVerifier()(context.Background(), issued.Access, nil)
		if err != nil || info.UserID != f.user.ID || !strings.HasPrefix(info.Extra["via"].(string), "oauth:") {
			t.Fatalf("verify: %#v %v", info, err)
		}
		// Read-only domain state confirms raw credentials are absent from snapshots.
		record, err := f.e.Identity.OAuthSession(context.Background(), identity.OAuthRefresh, f.h.strategy.RefreshTokenSignature(context.Background(), issued.Refresh))
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{code, f.verifier, issued.Refresh, issued.Access} {
			if strings.Contains(string(record.Data), secret) {
				t.Fatal("secret in serialized request")
			}
		}
		f.e.Identity = identity.NewService(f.e.DB, identity.Options{Now: f.e.Clock.Now, HashParams: testkit.CheapHash})
		f.restart(t)
		if _, err := f.h.TokenVerifier()(context.Background(), issued.Access, nil); err != nil {
			t.Fatalf("restart lost token: %v", err)
		}
		w := f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false)
		if w.Code != http.StatusOK {
			t.Fatalf("refresh: %d %s", w.Code, w.Body.String())
		}
		renewed := tokenJSON(t, w)
		if renewed.Refresh == issued.Refresh || renewed.Access == issued.Access {
			t.Fatal("credentials did not rotate")
		}
		w = f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false)
		if w.Code != http.StatusBadRequest || tokenJSON(t, w).Error != "invalid_grant" {
			t.Fatalf("replay: %d %s", w.Code, w.Body.String())
		}
		if _, err := f.h.TokenVerifier()(context.Background(), renewed.Access, nil); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("replay access remains valid: %v", err)
		}
		consent, err := f.e.Identity.HasOAuthConsent(context.Background(), f.user.ID, f.e.Team(), f.client, []string{"mcp"})
		if err != nil || consent {
			t.Fatalf("replay retained consent: %v %v", consent, err)
		}
	})
}

func TestAuthorizationSurvivesLoginAndRequiresBrowserNonce(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		w := f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, false)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("login redirect: %d %s", w.Code, w.Body.String())
		}
		u, _ := url.Parse(w.Header().Get("Location"))
		next := u.Query().Get("next")
		if !strings.HasPrefix(next, "/oauth/authorize?") || f.browser != nil {
			t.Fatalf("next = %s, browser cookie = %v", next, f.browser)
		}
		// Nothing is stored before sign-in, so visitors cannot fill the table.
		var stored int
		if err := e.DB.Read.QueryRowContext(context.Background(), `SELECT count(*) FROM oauth_pending`).Scan(&stored); err != nil || stored != 0 {
			t.Fatalf("pending requests before sign-in = %d, %v", stored, err)
		}
		w = f.request(http.MethodGet, next, nil, true)
		if w.Code != http.StatusOK {
			t.Fatalf("resume: %d %s", w.Code, w.Body.String())
		}
		next = "/oauth/authorize?request=" + url.QueryEscape(hidden(t, w.Body.String(), "request"))
		bound := f.browser
		f.browser = nil
		w = f.request(http.MethodGet, next, nil, true)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("unbound browser: %d", w.Code)
		}
		f.browser = bound
		w = f.request(http.MethodGet, next, nil, true)
		if w.Code != http.StatusOK {
			t.Fatalf("resume: %d %s", w.Code, w.Body.String())
		}
		form := url.Values{"request": {hidden(t, w.Body.String(), "request")}, "nonce": {"tampered"}, "decision": {"allow"}}
		w = f.request(http.MethodPost, "/oauth/authorize", form, true)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("bad nonce: %d", w.Code)
		}
		w = f.request(http.MethodGet, next, nil, true)
		form.Set("nonce", hidden(t, w.Body.String(), "nonce"))
		form.Set("decision", "deny")
		w = f.request(http.MethodPost, "/oauth/authorize", form, true)
		u, _ = url.Parse(w.Header().Get("Location"))
		if u.Query().Get("error") != "access_denied" {
			t.Fatalf("deny: %d %s", w.Code, w.Body.String())
		}
		if u.Query().Get("state") != f.state {
			t.Fatalf("denial state lost after login: %s", u)
		}
		connections, err := f.e.Identity.OAuthConnections(context.Background(), f.user.ID)
		if err != nil || len(connections) != 0 {
			t.Fatalf("denial created connection: %v %v", connections, err)
		}
	})
}

func TestTokenFailuresDoNotConsumeCode(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		code := f.approve(t)
		for _, tc := range []struct{ name, key, value string }{
			{"wrong verifier", "code_verifier", strings.Repeat("x", 43)},
			{"wrong redirect", "redirect_uri", "http://127.0.0.1:48321/other"},
			{"wrong client", "client_id", "unknown"},
			{"wrong resource", "resource", "https://evil.example/mcp"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				form := f.codeForm(code)
				form.Set(tc.key, tc.value)
				w := f.request(http.MethodPost, "/oauth/token", form, false)
				if w.Code < 400 || w.Code >= 500 {
					t.Fatalf("rejected: %d %s", w.Code, w.Body.String())
				}
			})
		}
		issued := f.exchange(t, code)
		if _, err := f.h.TokenVerifier()(context.Background(), issued.Access, nil); err != nil {
			t.Fatal(err)
		}
		// Altering entropy while retaining a known signature must not revoke.
		parts := strings.Split(code, ".")
		parts[0] = strings.Repeat("x", len(parts[0]))
		bad := strings.Join(parts, ".")
		w := f.request(http.MethodPost, "/oauth/token", f.codeForm(bad), false)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("forged credential: %d", w.Code)
		}
		if _, err := f.h.TokenVerifier()(context.Background(), issued.Access, nil); err != nil {
			t.Fatalf("forgery revoked connection: %v", err)
		}
	})
}

func TestConcurrentCodeRedemptionRevokesFamily(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		code := f.approve(t)
		var wg sync.WaitGroup
		results := make(chan *httptest.ResponseRecorder, 2)
		for range 2 {
			wg.Go(func() { results <- f.request(http.MethodPost, "/oauth/token", f.codeForm(code), false) })
		}
		wg.Wait()
		close(results)
		success := 0
		for w := range results {
			if w.Code == http.StatusOK {
				success++
			} else if w.Code != http.StatusBadRequest {
				t.Fatalf("redemption: %d %s", w.Code, w.Body.String())
			}
		}
		if success != 1 {
			t.Fatalf("successful redemptions: %d", success)
		}
		connections, err := f.e.Identity.OAuthConnections(context.Background(), f.user.ID)
		if err != nil || len(connections) != 1 || connections[0].RevokedAt.IsZero() {
			t.Fatalf("family not revoked: %#v %v", connections, err)
		}
	})
}

func TestInvalidAuthorizationStaysLocal(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		for _, tc := range []struct{ name, key, value string }{
			{"redirect", "redirect_uri", "https://evil.example/callback"}, {"plain PKCE", "code_challenge_method", "plain"},
			{"challenge", "code_challenge", "short"}, {"scope", "scope", "admin"}, {"resource", "resource", issuer + "/other"},
			{"implicit", "response_type", "token"}, {"form post", "response_mode", "form_post"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				form := f.authorizeForm()
				form.Set(tc.key, tc.value)
				w := f.request(http.MethodGet, "/oauth/authorize?"+form.Encode(), nil, true)
				if w.Code < 400 || w.Code >= 500 || w.Header().Get("Location") != "" {
					t.Fatalf("unsafe rejection: %d %s %s", w.Code, w.Header().Get("Location"), w.Body.String())
				}
				if strings.Contains(w.Header().Get("Content-Security-Policy"), "evil.example") {
					t.Fatalf("unvalidated callback entered CSP: %s", w.Header().Get("Content-Security-Policy"))
				}
			})
		}
	})
}

func TestConsentRememberedPerOwnerAndRevocation(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		// Any local program can listen on a loopback callback, so the same
		// owner is asked again.
		f.exchange(t, f.approve(t))
		w := f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, true)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "An app on this computer") {
			t.Fatalf("loopback callback skipped consent: %d", w.Code)
		}
		f.callback = webCallback
		issued := f.exchange(t, f.approve(t))
		// The same owner's second authorization skips the consent form.
		w = f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, true)
		if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
			t.Fatalf("remembered consent: %d", w.Code)
		}
		other := f.e.Member(t, f.user, "other@example.com", "Other")
		f.login.Value = f.e.Session(t, other.ID)
		w = f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, true)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Allow access") {
			t.Fatalf("cross-user consent leaked: %d", w.Code)
		}
		w = f.request(http.MethodPost, "/oauth/revoke", url.Values{"client_id": {f.client}, "token": {issued.Refresh}}, false)
		if w.Code != http.StatusOK {
			t.Fatalf("revoke: %d %s", w.Code, w.Body.String())
		}
		if _, err := f.h.TokenVerifier()(context.Background(), issued.Access, nil); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatal("revoked access accepted")
		}
	})
}

// TestConsentTeamChoice: a grant acts in the team picked on the consent
// page; the token names it and stops working when membership ends.
func TestConsentTeamChoice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	opts := deployed()
	opts.Teams = true
	testkit.EachDeployedWith(t, opts, func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		member := f.e.Member(t, f.user, "member@example.com", "Member")
		b := f.e.SharedTeam(t, f.user, "Team B", f.user, member)
		outsider := f.e.Member(t, f.user, "outsider@example.com", "Outsider")
		c := f.e.SharedTeam(t, f.user, "Team C", outsider)
		f.login.Value = f.e.Session(t, member.ID)

		// Two teams: remembered consent never skips the picker.
		f.exchange(t, f.approveTeam(t, f.e.Team()))
		w := f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, true)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `id="oauth-team"`) {
			t.Fatalf("two-team consent: %d", w.Code)
		}
		form := consentForm(t, w.Body.String())
		for _, team := range []string{"", c.ID} {
			form.Set("team", team)
			if w := f.request(http.MethodPost, "/oauth/authorize", form, true); w.Code != http.StatusBadRequest {
				t.Fatalf("team %q: %d %s", team, w.Code, w.Body.String())
			}
		}
		if list, err := f.e.Identity.OAuthConnections(ctx, member.ID); err != nil || len(list) != 1 {
			t.Fatalf("connections after refused teams = %d, %v", len(list), err)
		}

		w = f.request(http.MethodPost, "/oauth/token", f.codeForm(f.approveTeam(t, b.ID)), false)
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK {
			t.Fatalf("exchange: %d %s", w.Code, w.Body.String())
		}
		if body["arto_team_slug"] != b.Slug || body["arto_team_name"] != "Team B" {
			t.Fatalf("token team = %v %v", body["arto_team_slug"], body["arto_team_name"])
		}
		access, _ := body["access_token"].(string)
		refresh, _ := body["refresh_token"].(string)
		info, err := f.h.TokenVerifier()(ctx, access, nil)
		if err != nil || info.Extra["team"] != b.ID {
			t.Fatalf("verify: %#v %v", info, err)
		}

		// Ending the membership stops the grant.
		if _, err := f.e.Identity.RemoveTeamMember(ctx, f.user.ID, b.ID, member.ID, false); err != nil {
			t.Fatal(err)
		}
		if _, err := f.h.TokenVerifier()(ctx, access, nil); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("removed member's access: %v", err)
		}
		if w := f.request(http.MethodPost, "/oauth/token", f.refreshForm(refresh), false); w.Code != http.StatusBadRequest {
			t.Fatalf("removed member's refresh: %d %s", w.Code, w.Body.String())
		}

		// One team again: remembered consent skips the page.
		f.callback = webCallback
		w = f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, true)
		if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
			t.Fatalf("single-team remembered consent: %d", w.Code)
		}
	})
	t.Run("teams off", func(t *testing.T) {
		t.Parallel()
		testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
			f := newFixture(t, e)
			w := f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, true)
			if got := consentForm(t, w.Body.String()).Get("team"); got != e.Team() {
				t.Fatalf("hidden team = %q, want the installation team", got)
			}
			w = f.request(http.MethodPost, "/oauth/token", f.codeForm(f.approve(t)), false)
			if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "arto_team") {
				t.Fatalf("teams-off token: %d %s", w.Code, w.Body.String())
			}
		})
	})
}

func TestCodeAndAccessExpiry(t *testing.T) {
	t.Parallel()
	t.Run("code", func(t *testing.T) {
		testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
			f := newFixture(t, e)
			code := f.approve(t)
			f.e.Clock.Advance(5*time.Minute + time.Second)
			w := f.request(http.MethodPost, "/oauth/token", f.codeForm(code), false)
			if w.Code != 400 || tokenJSON(t, w).Error != "invalid_grant" {
				t.Fatalf("expired code: %d %s", w.Code, w.Body.String())
			}
		})
	})
	t.Run("access", func(t *testing.T) {
		testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
			f := newFixture(t, e)
			issued := f.exchange(t, f.approve(t))
			f.e.Clock.Advance(10*time.Minute + time.Second)
			if _, err := f.h.TokenVerifier()(context.Background(), issued.Access, nil); !errors.Is(err, auth.ErrInvalidToken) {
				t.Fatalf("expired access: %v", err)
			}
		})
	})
}

func TestDiscoveryAndRegistrationBoundaries(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
			w := f.request(http.MethodGet, path, nil, false)
			if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "*" {
				t.Fatalf("discovery %s: %d", path, w.Code)
			}
			w = f.request(http.MethodOptions, path, nil, false)
			if w.Code != 204 {
				t.Fatalf("options: %d", w.Code)
			}
		}
		for _, body := range []string{
			`{"client_name":"x","redirect_uris":["https://client.example/cb"],"token_endpoint_auth_method":"client_secret_basic"}`,
			`{"client_name":"x","redirect_uris":["http://evil.example/cb"]}`,
			`{"client_name":"x","redirect_uris":["https://client.example/cb"],"grant_types":["client_credentials"]}`,
			`{"client_name":"x","redirect_uris":["https://client.example/cb"]} {}`,
		} {
			r := httptest.NewRequest(http.MethodPost, issuer+"/oauth/register", strings.NewReader(body))
			w := httptest.NewRecorder()
			f.serve.ServeHTTP(w, r)
			if w.Code < 400 || w.Code >= 500 {
				t.Fatalf("invalid registration: %d %s", w.Code, w.Body.String())
			}
		}
		// Domain validation maps to the RFC 7591 client error.
		r := httptest.NewRequest(http.MethodPost, issuer+"/oauth/register", strings.NewReader(
			`{"client_name":"Agent","redirect_uris":["https://client.example/callback"],"grant_types":["refresh_token"]}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.serve.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest || tokenJSON(t, w).Error != "invalid_client_metadata" {
			t.Fatalf("invalid metadata: %d %s", w.Code, w.Body.String())
		}
	})
}

func TestRefreshResourceInferenceAndBinding(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		issued := f.exchange(t, f.approve(t))
		form := f.refreshForm(issued.Refresh)
		form.Set("resource", "https://other.example/mcp")
		w := f.request(http.MethodPost, "/oauth/token", form, false)
		if w.Code != 400 || tokenJSON(t, w).Error != "invalid_target" {
			t.Fatalf("changed resource: %d %s", w.Code, w.Body.String())
		}
		form.Del("resource")
		w = f.request(http.MethodPost, "/oauth/token", form, false)
		if w.Code != 200 {
			t.Fatalf("omitted refresh resource: %d %s", w.Code, w.Body.String())
		}
		if _, err := f.h.TokenVerifier()(context.Background(), tokenJSON(t, w).Access, nil); err != nil {
			t.Fatalf("bound refresh access: %v", err)
		}
	})
}

func TestAuthorizationCodeReplayRevokesAfterCodeExpiry(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		code := f.approve(t)
		issued := f.exchange(t, code)
		f.e.Clock.Advance(6 * time.Minute)
		w := f.request(http.MethodPost, "/oauth/token", f.codeForm(code), false)
		if w.Code != 400 || tokenJSON(t, w).Error != "invalid_grant" {
			t.Fatalf("code replay: %d %s", w.Code, w.Body.String())
		}
		if _, err := f.h.TokenVerifier()(context.Background(), issued.Access, nil); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("replay retained access: %v", err)
		}
	})
}

func TestRevocationRejectsForgedTokenAndIsIdempotent(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		issued := f.exchange(t, f.approve(t))
		w := f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		renewed := tokenJSON(t, w)
		parts := strings.Split(issued.Refresh, ".")
		parts[0] = strings.Repeat("x", len(parts[0]))
		form := url.Values{"client_id": {f.client}, "token": {strings.Join(parts, ".")}}
		w = f.request(http.MethodPost, "/oauth/revoke", form, false)
		if w.Code != 200 {
			t.Fatalf("forged revocation: %d %s", w.Code, w.Body.String())
		}
		if _, err := f.h.TokenVerifier()(context.Background(), renewed.Access, nil); err != nil {
			t.Fatalf("forgery revoked family: %v", err)
		}
		form.Set("token", issued.Refresh)
		for range 2 {
			w = f.request(http.MethodPost, "/oauth/revoke", form, false)
			if w.Code != 200 {
				t.Fatalf("idempotent revoke: %d %s", w.Code, w.Body.String())
			}
		}
		if _, err := f.h.TokenVerifier()(context.Background(), renewed.Access, nil); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("revocation retained family: %v", err)
		}
	})
}

func TestCredentialClientBindingBeforeReplay(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"revoke-refresh", "exchange-code"} {
		for _, consumed := range []bool{false, true} {
			t.Run(operation+"/consumed="+fmt.Sprint(consumed), func(t *testing.T) {
				t.Parallel()
				testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
					f := newFixture(t, e)
					client := identity.OAuthClient{ID: "other-client", Name: "Other", RedirectURIs: []string{callback},
						GrantTypes: []string{"authorization_code", "refresh_token"}, ExpiresAt: f.h.now().Add(identity.OAuthAbsolute)}
					if err := f.e.Identity.SaveOAuthClient(context.Background(), client); err != nil {
						t.Fatal(err)
					}
					code := f.approve(t)
					var issued, current tokens
					if operation != "exchange-code" || consumed {
						issued = f.exchange(t, code)
						current = issued
					}
					if consumed && operation != "exchange-code" {
						w := f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false)
						if w.Code != http.StatusOK {
							t.Fatalf("rotate: %d %s", w.Code, w.Body.String())
						}
						current = tokenJSON(t, w)
					}
					path := "/oauth/token"
					form := f.codeForm(code)
					switch operation {
					case "exchange-refresh":
						form = f.refreshForm(issued.Refresh)
					case "revoke-access", "revoke-refresh":
						path = "/oauth/revoke"
						credential := issued.Access
						if operation == "revoke-refresh" {
							credential = issued.Refresh
						}
						form = url.Values{"token": {credential}}
					}
					form.Set("client_id", client.ID)
					w := f.request(http.MethodPost, path, form, false)
					if path == "/oauth/revoke" {
						if w.Code != http.StatusOK {
							t.Fatalf("revoke: %d %s", w.Code, w.Body.String())
						}
					} else if w.Code != http.StatusBadRequest || tokenJSON(t, w).Error != "invalid_grant" {
						t.Fatalf("wrong client exchange: %d %s", w.Code, w.Body.String())
					}
					if operation == "exchange-code" && !consumed {
						current = f.exchange(t, code)
					}
					if _, err := f.h.TokenVerifier()(context.Background(), current.Access, nil); err != nil {
						t.Fatal("other client revoked connection:", err)
					}
					ok, err := f.e.Identity.HasOAuthConsent(context.Background(), f.user.ID, f.e.Team(), f.client, []string{"mcp"})
					if err != nil || !ok {
						t.Fatalf("other client removed consent: %v", err)
					}
				})
			})
		}
	}
}

func TestConsentRejectsCrossOriginMissingDecisionAndReplay(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		w := f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, true)
		form := consentForm(t, w.Body.String())
		form.Del("decision")
		w = f.request(http.MethodPost, "/oauth/authorize", form, true)
		if w.Code != 400 {
			t.Fatalf("missing decision: %d", w.Code)
		}
		form.Set("decision", "allow")
		r := httptest.NewRequest(http.MethodPost, issuer+"/oauth/authorize", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://evil.example")
		r.AddCookie(f.login)
		r.AddCookie(f.browser)
		w = httptest.NewRecorder()
		f.serve.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("cross-origin consent: %d", w.Code)
		}
		w = f.request(http.MethodPost, "/oauth/authorize", form, true)
		if w.Code != 302 && w.Code != 303 {
			t.Fatalf("valid consent: %d %s", w.Code, w.Body.String())
		}
		w = f.request(http.MethodPost, "/oauth/authorize", form, true)
		if w.Code != 400 {
			t.Fatalf("consent replay: %d", w.Code)
		}
	})
}

func TestRefreshDoesNotRequireOfflineAccessSpelling(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		form := f.authorizeForm()
		form.Set("scope", "mcp")
		w := f.request(http.MethodGet, "/oauth/authorize?"+form.Encode(), nil, true)
		consent := consentForm(t, w.Body.String())
		w = f.request(http.MethodPost, "/oauth/authorize", consent, true)
		u, err := url.Parse(w.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		issued := f.exchange(t, u.Query().Get("code"))
		w = f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false)
		if w.Code != 200 {
			t.Fatalf("refresh mcp scope: %d %s", w.Code, w.Body.String())
		}
	})
}

func TestPasswordChangeImmediatelyInvalidatesAccess(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		issued := f.exchange(t, f.approve(t))
		err := f.e.Identity.ChangePassword(context.Background(), f.user.ID, testkit.Password, "new correct horse battery staple", f.login.Value)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.h.TokenVerifier()(context.Background(), issued.Access, nil); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("password change retained access: %v", err)
		}
		w := f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false)
		if w.Code != 400 || tokenJSON(t, w).Error != "invalid_grant" {
			t.Fatalf("password change retained refresh: %d %s", w.Code, w.Body.String())
		}
	})
}

func TestConsentSecurityHeadersAndDisplayedAccountBinding(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		w := f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, true)
		for _, header := range []string{"X-Frame-Options", "Content-Security-Policy", "Referrer-Policy"} {
			if w.Header().Get(header) == "" {
				t.Fatalf("missing %s", header)
			}
		}
		if w.Header().Get("X-Frame-Options") != "DENY" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") || w.Header().Get("Referrer-Policy") != "same-origin" {
			t.Fatalf("unsafe consent headers: %#v", w.Header())
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "form-action 'self' http://127.0.0.1:48321") || strings.Contains(w.Header().Get("Content-Security-Policy"), "/callback") {
			t.Fatalf("callback CSP must allow only validated origin: %s", w.Header().Get("Content-Security-Policy"))
		}
		form := consentForm(t, w.Body.String())
		other := f.e.Member(t, f.user, "other@example.com", "Other")
		original := f.login.Value
		f.login.Value = f.e.Session(t, other.ID)
		w = f.request(http.MethodPost, "/oauth/authorize", form, true)
		if w.Code != 400 {
			t.Fatalf("account-switch consent: %d %s", w.Code, w.Body.String())
		}
		for _, owner := range []string{f.user.ID, other.ID} {
			connections, err := f.e.Identity.OAuthConnections(context.Background(), owner)
			if err != nil || len(connections) != 0 {
				t.Fatalf("switched-user grant: %#v %v", connections, err)
			}
		}
		f.login.Value = original
		w = f.request(http.MethodPost, "/oauth/authorize", form, true)
		if w.Code != 302 && w.Code != 303 {
			t.Fatalf("original account approval: %d %s", w.Code, w.Body.String())
		}
		if w.Header().Get("X-Frame-Options") != "DENY" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") || w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatalf("unsafe consent redirect headers: %#v", w.Header())
		}
	})
}

func TestConcurrentRefreshRevokesRotatedFamily(t *testing.T) {
	t.Parallel()
	testkit.EachEngineDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		issued := f.exchange(t, f.approve(t))
		results := make(chan *httptest.ResponseRecorder, 2)
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { results <- f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false) })
		}
		wg.Wait()
		close(results)
		var renewed tokens
		success := 0
		for w := range results {
			if w.Code == 200 {
				success++
				renewed = tokenJSON(t, w)
			} else if w.Code != 400 || tokenJSON(t, w).Error != "invalid_grant" {
				t.Fatalf("concurrent refresh: %d %s", w.Code, w.Body.String())
			}
		}
		if success != 1 {
			t.Fatalf("successful concurrent refreshes: %d", success)
		}
		if _, err := f.h.TokenVerifier()(context.Background(), renewed.Access, nil); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("concurrent replay retained access: %v", err)
		}
		w := f.request(http.MethodPost, "/oauth/token", f.refreshForm(renewed.Refresh), false)
		if w.Code != 400 || tokenJSON(t, w).Error != "invalid_grant" {
			t.Fatalf("concurrent replay retained refresh: %d %s", w.Code, w.Body.String())
		}
	})
}

func TestProtocolRefreshIdleAndAbsoluteDeadlines(t *testing.T) {
	t.Parallel()
	t.Run("idle expires at thirty days", func(t *testing.T) {
		testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
			f := newFixture(t, e)
			issued := f.exchange(t, f.approve(t))
			f.e.Clock.Advance(30 * 24 * time.Hour)
			w := f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false)
			if w.Code != 400 || tokenJSON(t, w).Error != "invalid_grant" {
				t.Fatalf("idle-expired refresh: %d %s", w.Code, w.Body.String())
			}
		})
	})
	t.Run("rotation renews idle but never absolute", func(t *testing.T) {
		testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
			f := newFixture(t, e)
			issued := f.exchange(t, f.approve(t))
			start := f.e.Clock.Now().UTC().Truncate(time.Microsecond)
			for range 3 {
				f.e.Clock.Advance(29 * 24 * time.Hour)
				w := f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false)
				if w.Code != 200 {
					t.Fatalf("near-idle refresh: %d %s", w.Code, w.Body.String())
				}
				issued = tokenJSON(t, w)
				if issued.Expires != 600 {
					t.Fatalf("renewed access lifetime: %d", issued.Expires)
				}
			}
			// A new authorization may renew the registration snapshot. It must
			// never move this existing connection's absolute credential deadline.
			client, err := f.e.Identity.OAuthClient(context.Background(), f.client)
			if err != nil {
				t.Fatal(err)
			}
			client.ExpiresAt = f.e.Clock.Now().UTC().Truncate(time.Microsecond).Add(90 * 24 * time.Hour)
			if err := f.e.Identity.SaveOAuthClient(context.Background(), client); err != nil {
				t.Fatal(err)
			}
			f.e.Clock.Advance(3*24*time.Hour - 5*time.Minute)
			w := f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false)
			if w.Code != 200 {
				t.Fatalf("near-absolute refresh: %d %s", w.Code, w.Body.String())
			}
			issued = tokenJSON(t, w)
			if issued.Expires != 300 {
				t.Fatalf("access exceeded absolute deadline: %d", issued.Expires)
			}
			connections, err := f.e.Identity.OAuthConnections(context.Background(), f.user.ID)
			if err != nil || len(connections) != 1 || !connections[0].ExpiresAt.Equal(start.Add(90*24*time.Hour)) || !connections[0].AbsoluteExpiresAt.Equal(start.Add(90*24*time.Hour)) {
				t.Fatalf("absolute deadline moved: %#v %v", connections, err)
			}
			f.e.Clock.Advance(5 * time.Minute)
			w = f.request(http.MethodPost, "/oauth/token", f.refreshForm(issued.Refresh), false)
			if w.Code != 400 || tokenJSON(t, w).Error != "invalid_grant" {
				t.Fatalf("absolute-expired refresh: %d %s", w.Code, w.Body.String())
			}
		})
	})
}

func TestAccessVerificationDoesNotWaitForWriter(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		verify := f.h.TokenVerifier()
		access := f.exchange(t, f.approve(t)).Access
		if _, err := verify(context.Background(), access, nil); err != nil { // records the touch
			t.Fatal(err)
		}
		// Hold every write connection, as slow writes would.
		for range f.e.DB.Write.Stats().MaxOpenConnections {
			writer, err := f.e.DB.Write.Conn(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if _, err := verify(ctx, access, nil); err != nil {
			t.Fatalf("verify behind a held writer: %v", err)
		}
		f.e.Clock.Advance(time.Minute) // touch is due again and needs a write connection
		due, cancelDue := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancelDue()
		if _, err := verify(due, access, nil); err == nil || errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("due touch behind a held writer: %v", err)
		}
	})
}

// The consent page names the host that receives access and warns about an
// app that chose its own name.
func TestConsentNamesCallback(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		f := newFixture(t, e)
		f.callback = webCallback
		w := f.request(http.MethodGet, "/oauth/authorize?"+f.authorizeForm().Encode(), nil, true)
		for _, want := range []string{"Sends access to", "client.example", "Allow this only if you started it."} {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("consent page lacks %q", want)
			}
		}
	})
}

// With rate limits on, one address registers a bounded number of apps.
func TestRegistrationRateLimit(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, deployed(), func(t *testing.T, e *testkit.Env) {
		e.Identity = identity.NewService(e.DB, identity.Options{Now: e.Clock.Now, HashParams: testkit.CheapHash, RateLimit: true})
		f := newFixture(t, e)
		register := func() *httptest.ResponseRecorder {
			r := httptest.NewRequest(http.MethodPost, issuer+"/oauth/register", strings.NewReader(`{"client_name":"App","redirect_uris":["https://client.example/cb"]}`))
			w := httptest.NewRecorder()
			f.serve.ServeHTTP(w, r)
			return w
		}
		for i := range 59 { // the fixture's own registration is the first of 60
			if w := register(); w.Code != http.StatusCreated {
				t.Fatalf("registration %d: %d %s", i+2, w.Code, w.Body.String())
			}
		}
		if w := register(); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
			t.Fatalf("past the limit: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
		}
	})
}
