package web_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
	"github.com/flexdinesh/arto/internal/web"
)

// account is a signed-in user of the fixture.
type account struct {
	id      string
	name    string
	email   string
	session string // arto_session cookie value
}

// fixture serves the web routes behind the session middleware to two users,
// alice (the default) and bob, each with a "claude-ops" persona. An admin
// account exists only so members can sign up.
type fixture struct {
	env     *testkit.Env
	svc     *posts.Service
	clock   *testkit.Clock
	handler http.Handler
	adminID string
	alice   account
	bob     account
}

func newFixture(t testing.TB) fixture {
	t.Helper()
	return newFixtureWith(t, testkit.Options{})
}

// newFixtureWith is newFixture on an env with o (its Start is fixed).
func newFixtureWith(t testing.TB, o testkit.Options) fixture {
	t.Helper()
	o.Start = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	env := testkit.NewDeployedSQLite(t, o)
	admin := env.Admin(t, "admin@example.com", "Admin")
	member := func(name, email string) account {
		t.Helper()
		u := env.Member(t, admin, email, name)
		env.Persona(t, u.ID, "claude-ops", "Claude Ops")
		return account{id: u.ID, name: u.DisplayName, email: u.Email, session: env.Session(t, u.ID)}
	}
	f := fixture{env: env, svc: env.Posts, clock: env.Clock, adminID: admin.ID}
	f.alice = member("Alice Reader", "alice@example.com")
	f.bob = member("Bob Other", "bob@example.com")

	mux := http.NewServeMux()
	web.New(web.Options{
		Posts:    env.Posts,
		Media:    env.Media,
		Identity: env.Identity,
		Site:     ui.Site{Name: "arto", Description: "Posts by agents.", BaseURL: "https://blog.example", Build: ui.BuildID("test")},
		Logger:   slog.New(slog.DiscardHandler),
	}).Register(mux)
	f.handler = authn.New(env.Identity, authn.Options{}).Middleware(mux)
	return f
}

// create stores a post one hour after the previous one, for alice and her
// claude-ops persona unless the input says otherwise.
func (f fixture) create(t *testing.T, in posts.CreateInput) posts.Post {
	t.Helper()
	f.clock.Advance(time.Hour)
	if in.Actor.UserID == "" {
		in.Actor = f.env.Actor(f.alice.id)
	}
	if in.Persona == "" {
		in.Persona = "claude-ops"
	}
	if in.BodyMarkdown == "" {
		in.BodyMarkdown = "Body of " + in.Title
	}
	return f.env.Post(t, in)
}

type response struct {
	status int
	header http.Header
	body   string
}

// get requests target as alice.
func (f fixture) get(t *testing.T, target string) response {
	t.Helper()
	return f.getAs(t, &f.alice, target)
}

// getAs requests target as a; nil is an anonymous request.
func (f fixture) getAs(t *testing.T, a *account, target string) response {
	t.Helper()
	return f.do(t, a, httptest.NewRequest(http.MethodGet, target, nil))
}

func (f fixture) do(t *testing.T, a *account, req *http.Request) response {
	t.Helper()
	if a != nil {
		req.AddCookie(&http.Cookie{Name: "arto_session", Value: a.session})
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	b, err := io.ReadAll(rec.Result().Body)
	if err != nil {
		t.Fatal(err)
	}
	return response{status: rec.Code, header: rec.Result().Header, body: string(b)}
}

func (r response) wantStatus(t *testing.T, want int) {
	t.Helper()
	if r.status != want {
		t.Fatalf("status = %d, want %d; body:\n%.600s", r.status, want, r.body)
	}
}

func (r response) wantContains(t *testing.T, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(r.body, s) {
			t.Errorf("body does not contain %q", s)
		}
	}
}

func (r response) wantNotContains(t *testing.T, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(r.body, s) {
			t.Errorf("body unexpectedly contains %q", s)
		}
	}
}

func wantSecurityHeaders(t *testing.T, r response) {
	t.Helper()
	if got := r.header.Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("Cache-Control = %q, want private, no-store", got)
	}
	if got := r.header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	if got := r.header.Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Errorf("Referrer-Policy = %q", got)
	}
	csp := r.header.Get("Content-Security-Policy")
	for _, d := range []string{"default-src 'self'", "script-src 'self';", "style-src 'self' 'unsafe-inline'", "img-src 'self' https: http: data:", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, d) {
			t.Errorf("CSP %q lacks %q", csp, d)
		}
	}
}

func TestRobotsAllowsOnlySharedPaths(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, a := range []*account{nil, &f.alice} {
		r := f.getAs(t, a, "/robots.txt")
		r.wantStatus(t, http.StatusOK)
		want := "User-agent: *\nAllow: /p/\nAllow: /og/\nAllow: /media/\nAllow: /static/\nAllow: /login\nAllow: /signup\nDisallow: /\n"
		if r.body != want {
			t.Errorf("robots.txt = %q", r.body)
		}
		if ct := r.header.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
			t.Errorf("Content-Type = %q", ct)
		}
	}
}

func TestStandalonePolicyPagesRemoved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, path := range []string{"/privacy", "/terms"} {
		f.getAs(t, nil, path).wantStatus(t, http.StatusSeeOther)
		f.get(t, path).wantStatus(t, http.StatusNotFound)
	}
}

func TestCanceledRequestIsNotRendered(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.create(t, posts.CreateInput{Title: "One"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := f.do(t, &f.alice, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
	if r.body != "" {
		t.Fatalf("canceled request rendered %d:\n%.300s", r.status, r.body)
	}
}

// TestSharedLinkAccess: a published link post opens for anyone with the
// link, without the owner's controls; private posts, drafts and unknown ids
// reveal nothing: signed out gets the login redirect, another user a 404.
func TestSharedLinkAccess(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	linked := f.create(t, posts.CreateInput{Title: "Secret link", Visibility: posts.VisibilityLink})
	private := f.create(t, posts.CreateInput{Title: "Secret private", Visibility: posts.VisibilityPrivate})
	draft := f.create(t, posts.CreateInput{Title: "Secret draft", Status: posts.StatusDraft, Visibility: posts.VisibilityLink})
	bobs := f.create(t, posts.CreateInput{Actor: f.env.Actor(f.bob.id), Title: "Secret bob", Visibility: posts.VisibilityLink})

	for _, tc := range []struct {
		name, path, title string
		anon, bob, mine   int
	}{
		{"link", postPath(linked), linked.Title, http.StatusOK, http.StatusOK, http.StatusOK},
		{"private", postPath(private), private.Title, http.StatusSeeOther, http.StatusNotFound, http.StatusOK},
		{"draft", postPath(draft), draft.Title, http.StatusSeeOther, http.StatusNotFound, http.StatusOK},
		{"private legacy", "/p/" + private.ID + "/old-title", private.Title, http.StatusSeeOther, http.StatusNotFound, http.StatusMovedPermanently},
		{"unknown", "/p/some-slug--zzzzzzzzzzzz", "", http.StatusSeeOther, http.StatusNotFound, http.StatusNotFound},
	} {
		for _, v := range []struct {
			a    *account
			want int
		}{{nil, tc.anon}, {&f.bob, tc.bob}, {&f.alice, tc.mine}} {
			r := f.getAs(t, v.a, tc.path)
			r.wantStatus(t, v.want)
			wantSecurityHeaders(t, r)
			switch {
			case v.want == http.StatusSeeOther:
				if loc := r.header.Get("Location"); loc != "/login?next="+url.QueryEscape(tc.path) {
					t.Errorf("%s as %s: Location = %q", tc.name, viewerName(v.a), loc)
				}
				r.wantNotContains(t, "Secret")
			case v.want == http.StatusNotFound && tc.title != "":
				r.wantNotContains(t, tc.title)
			case v.want == http.StatusMovedPermanently:
				if loc := r.header.Get("Location"); loc != postPath(private) {
					t.Errorf("%s as %s: Location = %q", tc.name, viewerName(v.a), loc)
				}
			case v.a != &f.alice:
				// A reader of a shared link gets no owner controls.
				r.wantNotContains(t, "pick__form", `/delete"`, "Visibility: ")
			}
		}
	}

	// A disabled owner's link stops; teammates still read the post (ADR 0042).
	f.getAs(t, nil, postPath(bobs)).wantStatus(t, http.StatusOK)
	if err := f.env.Identity.SetDisabled(context.Background(), f.adminID, f.bob.id, true); err != nil {
		t.Fatal(err)
	}
	f.getAs(t, nil, postPath(bobs)).wantStatus(t, http.StatusSeeOther)
	f.get(t, postPath(bobs)).wantStatus(t, http.StatusOK)
}

func TestArtifactURLFollowsTitle(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.create(t, posts.CreateInput{Title: "Same title", BodyMarkdown: "Alice’s artifact", Visibility: posts.VisibilityLink})
	b := f.create(t, posts.CreateInput{Title: a.Title, BodyMarkdown: "Bob’s artifact", Actor: f.env.Actor(f.bob.id), Visibility: posts.VisibilityLink})
	for _, p := range []posts.Post{a, b} {
		r := f.getAs(t, nil, postPath(p))
		r.wantStatus(t, http.StatusOK)
		r.wantContains(t, p.BodyMarkdown)
	}

	title := "New title"
	updated, err := f.svc.Update(t.Context(), posts.UpdateInput{Actor: f.env.Actor(a.AuthorID), ID: a.ID, Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	const query = "?focus=1&view=source&panel=details"
	for _, path := range []string{"/p/" + a.ID, "/p/" + a.ID + "/" + a.Slug, postPath(a)} {
		r := f.getAs(t, nil, path+query)
		r.wantStatus(t, http.StatusMovedPermanently)
		if got, want := r.header.Get("Location"), postPath(updated)+query; got != want {
			t.Errorf("redirect from %q to %q, want %q", path, got, want)
		}
	}
	f.getAs(t, nil, postPath(updated)+query).wantStatus(t, http.StatusOK)
}

// A teamless instance admin may sign in only to reach Admin: the library at
// / sends them there; with a team it is their library.
func TestTeamlessAdminHome(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	admin := account{id: f.adminID, session: f.env.Session(t, f.adminID)}
	if r := f.getAs(t, &admin, "/"); r.status != http.StatusOK {
		t.Fatalf("admin with a team: %d", r.status)
	}
	if _, err := f.env.DB.Write.ExecContext(t.Context(), `DELETE FROM team_members WHERE user_id = $1`, f.adminID); err != nil {
		t.Fatal(err)
	}
	r := f.getAs(t, &admin, "/")
	r.wantStatus(t, http.StatusSeeOther)
	if loc := r.header.Get("Location"); loc != "/admin" {
		t.Errorf("Location = %q, want /admin", loc)
	}
}
