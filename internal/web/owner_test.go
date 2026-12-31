package web_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
	"github.com/flexdinesh/arto/internal/web"
)

const sessionCookie = "arto_session"

type ownerFixture struct {
	env      *testkit.Env
	posts    *posts.Service
	media    *media.Service
	identity *identity.Service
	handler  http.Handler
	// admin is the signed-in user every request carries by default. Their
	// default persona is "alice" (Alice).
	admin identity.User
	// cookies carries Set-Cookie values to the next request, like a browser.
	cookies map[string]*http.Cookie
}

func newOwnerFixture(t *testing.T) *ownerFixture {
	t.Helper()
	env := testkit.NewDeployedSQLite(t, testkit.Options{Start: time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)})
	f := &ownerFixture{env: env, posts: env.Posts, media: env.Media, identity: env.Identity, cookies: map[string]*http.Cookie{}}
	mux := http.NewServeMux()
	web.New(web.Options{
		Posts: f.posts, Media: f.media, Identity: f.identity,
		Site:   ui.Site{Name: "testsite", BaseURL: "http://example.com"},
		Logger: slog.New(slog.DiscardHandler),
	}).Register(mux)
	f.handler = authn.New(f.identity, authn.Options{}).Middleware(mux)

	f.admin = env.Admin(t, "root@example.com", "Root Admin")
	f.persona(t, f.admin.ID, "alice", "Alice")
	f.signIn(t, f.admin.ID)
	return f
}

// tick moves the clock one minute so every write has a distinct time.
func (f *ownerFixture) tick() { f.env.Clock.Advance(time.Minute) }

// persona creates a persona for ownerID.
func (f *ownerFixture) persona(t *testing.T, ownerID, handle, name string) posts.Persona {
	t.Helper()
	f.tick()
	return f.env.Persona(t, ownerID, handle, name)
}

// signIn starts a session for userID and makes it the ownerFixture's session
// cookie. It returns the session token.
func (f *ownerFixture) signIn(t *testing.T, userID string) string {
	t.Helper()
	token := f.env.Session(t, userID)
	f.cookies[sessionCookie] = &http.Cookie{Name: sessionCookie, Value: token}
	return token
}

// member creates a member account through an admin invite.
func (f *ownerFixture) member(t *testing.T, email, name string) identity.User {
	t.Helper()
	f.tick()
	return f.env.Member(t, f.admin, email, name)
}

// create creates a post; Actor defaults to the admin and Persona to
// "alice".
func (f *ownerFixture) create(t *testing.T, in posts.CreateInput) posts.Post {
	t.Helper()
	f.tick()
	if in.Actor.UserID == "" {
		in.Actor = f.env.Actor(f.admin.ID)
	}
	if in.Persona == "" {
		in.Persona = "alice"
	}
	return f.env.Post(t, in)
}

// upload stores a w×3 PNG for the admin.
func (f *ownerFixture) upload(t *testing.T, w int, alt string) media.Image {
	t.Helper()
	return f.uploadAs(t, f.admin.ID, w, alt)
}

// uploadAs stores a w×3 PNG for ownerID.
func (f *ownerFixture) uploadAs(t *testing.T, ownerID string, w int, alt string) media.Image {
	t.Helper()
	f.tick()
	return f.env.Image(t, f.env.MediaOwner(ownerID), w, 3, alt)
}

type ownerResponse struct {
	*httptest.ResponseRecorder
	body string
}

func (f *ownerFixture) do(t *testing.T, method, target string, form url.Values, header map[string]string) ownerResponse {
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
	return ownerResponse{rec, rec.Body.String()}
}

func (f *ownerFixture) get(t *testing.T, target string) ownerResponse {
	t.Helper()
	return f.do(t, http.MethodGet, target, nil, nil)
}

func (f *ownerFixture) post(t *testing.T, target string, form url.Values) ownerResponse {
	t.Helper()
	if form == nil {
		form = url.Values{}
	}
	return f.do(t, http.MethodPost, target, form, map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://example.com"})
}

func wantStatus(t *testing.T, r ownerResponse, code int) {
	t.Helper()
	if r.Code != code {
		t.Fatalf("status = %d, want %d\n%s", r.Code, code, r.body)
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

func TestHeaders(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	p := f.create(t, posts.CreateInput{Title: "x"})
	for _, path := range []string{"/", "/?q=x", postPath(p), "/p/" + p.ID + "/revisions/1", "/media", "/nope"} {
		r := f.get(t, path)
		h := r.Header()
		for k, want := range map[string]string{
			"Cache-Control":          "private, no-store",
			"X-Content-Type-Options": "nosniff",
			"Content-Type":           "text/html; charset=utf-8",
		} {
			if got := h.Get(k); got != want {
				t.Errorf("%s: %s = %q, want %q", path, k, got, want)
			}
		}
		csp := h.Get("Content-Security-Policy")
		for _, d := range []string{"script-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(csp, d) {
				t.Errorf("%s: CSP %q missing %q", path, csp, d)
			}
		}
	}
}

func TestLibraryReturnAfterArtifactChange(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	p := f.create(t, posts.CreateInput{Title: "Library navigation", Visibility: posts.VisibilityLink})
	from := "from=" + url.QueryEscape("q=navigation&sort=title&status=published&type=page&type=slides&view=grid&visibility=link")
	changed := f.post(t, "/p/"+p.ID+"/status?"+from, url.Values{"status": {"draft"}, "panel": {"details"}})
	wantStatus(t, changed, http.StatusSeeOther)
	if target := changed.Header().Get("Location"); target != postPath(p)+"?panel=details&"+from {
		t.Errorf("status change returned to %q", target)
	}
	deleted := f.post(t, "/p/"+p.ID+"/delete?from="+url.QueryEscape("https://example.org/"), nil)
	if target := deleted.Header().Get("Location"); target != "/" {
		t.Errorf("invalid library context redirected to %q", target)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	p := f.create(t, posts.CreateInput{Title: "x"})
	for _, path := range []string{"/p/" + p.ID + "/status", "/p/" + p.ID + "/visibility", "/p/" + p.ID + "/delete", "/p/" + p.ID + "/archive", "/media/abc/delete"} {
		r := f.get(t, path)
		if r.Code != http.StatusMethodNotAllowed || r.Header().Get("Allow") != "POST" {
			t.Errorf("GET %s: status = %d allow = %q, want 405 POST", path, r.Code, r.Header().Get("Allow"))
		}
	}
	if _, err := f.posts.Get(context.Background(), f.env.Actor(f.admin.ID), p.ID); err != nil {
		t.Errorf("GET changed state: %v", err)
	}
}

func TestCrossSiteGuard(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	p := f.create(t, posts.CreateInput{Title: "Guarded"})
	target := "/p/" + p.ID + "/status"
	form := url.Values{"status": {"draft"}}

	denied := []map[string]string{
		{"Sec-Fetch-Site": "cross-site"},
		{"Sec-Fetch-Site": "same-site"},
		{"Origin": "https://evil.example"},
		{"Origin": "null"},
		{"Sec-Fetch-Site": "same-origin", "Origin": "http://evil.example"},
	}
	for _, h := range denied {
		r := f.do(t, http.MethodPost, target, form, h)
		if r.Code != http.StatusForbidden {
			t.Errorf("%v: status = %d, want 403", h, r.Code)
		}
	}
	if got, _ := f.posts.Get(context.Background(), f.env.Actor(f.admin.ID), p.ID); got.Status != posts.StatusPublished {
		t.Fatal("cross-site request changed state")
	}
	if r := f.do(t, http.MethodPost, "/p/"+p.ID+"/delete", nil, map[string]string{"Sec-Fetch-Site": "cross-site"}); r.Code != http.StatusForbidden {
		t.Errorf("cross-site delete: %d", r.Code)
	}
	if r := f.do(t, http.MethodPost, "/media/abc/delete", nil, map[string]string{"Sec-Fetch-Site": "cross-site"}); r.Code != http.StatusForbidden {
		t.Errorf("cross-site media delete: %d", r.Code)
	}
	if r := f.do(t, http.MethodPost, "/p/"+p.ID+"/visibility", url.Values{"visibility": {"private"}}, map[string]string{"Sec-Fetch-Site": "cross-site"}); r.Code != http.StatusForbidden {
		t.Errorf("cross-site visibility change: %d", r.Code)
	}
	if got, _ := f.posts.Get(context.Background(), f.env.Actor(f.admin.ID), p.ID); got.Visibility != p.Visibility || got.Version != p.Version {
		t.Fatalf("cross-site request changed state: %+v", got)
	}

	allowed := []map[string]string{
		nil,
		{"Sec-Fetch-Site": "same-origin"},
		{"Sec-Fetch-Site": "none"},
		{"Origin": "http://example.com"},
	}
	for _, h := range allowed {
		r := f.do(t, http.MethodPost, target, form, h)
		if r.Code != http.StatusSeeOther {
			t.Errorf("%v: status = %d, want 303", h, r.Code)
		}
	}
}

func TestEscaping(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	f.persona(t, f.admin.ID, "mallory", `<i>Mal</i>`)
	hostile := `<script>alert("t")</script>`
	md := "Hello <img src=x onerror=alert(1)>\n\n</code></pre><script>alert(2)</script>\n\n" + "`<b>`"
	p := f.create(t, posts.CreateInput{
		Title:        hostile,
		Summary:      `"><svg onload=alert(3)>`,
		BodyMarkdown: md,
		Persona:      "mallory",
		Visibility:   posts.VisibilityLink,
	})
	path := postPath(p)
	f.upload(t, 4, `<script>alert("t")</script>`)

	pages := map[string]string{
		"library":  "/",
		"page":     path + "?panel=details",
		"source":   path + "?view=source&panel=revisions",
		"focus":    path + "?focus=1",
		"revision": "/p/" + p.ID + "/revisions/1",
		"search":   "/?q=" + url.QueryEscape(`"><script>alert(4)</script>`),
		"media":    "/media",
	}
	for name, target := range pages {
		r := f.get(t, target)
		wantStatus(t, r, http.StatusOK)
		for _, bad := range []string{"<script>alert", "<img src=x", "<svg onload", "<i>Mal</i>", `"><script`} {
			if strings.Contains(r.body, bad) {
				t.Errorf("%s: unescaped %q in output", name, bad)
			}
		}
	}
	public := &ownerFixture{handler: f.handler, cookies: map[string]*http.Cookie{}}
	page := public.get(t, path+"?panel=details")
	source := public.get(t, path+"?view=source")
	for _, r := range []ownerResponse{page, source} {
		wantStatus(t, r, http.StatusOK)
		wantNotContains(t, r.body, "<script>alert", "<img src=x", "<svg onload", "<i>Mal</i>", `"><script`)
	}
	wantContains(t, page.body, "&lt;i&gt;Mal&lt;/i&gt;")
	wantContains(t, plain(source.body),
		"&lt;script&gt;alert(&#34;t&#34;)&lt;/script&gt;",
		"Hello &lt;img src=x onerror=alert(1)&gt;\n",
		"&lt;/code&gt;&lt;/pre&gt;&lt;script&gt;alert(2)&lt;/script&gt;\n")

	// Hostile title in the post-delete notice is escaped too.
	f.post(t, "/p/"+p.ID+"/delete", nil)
	r := f.get(t, "/")
	wantContains(t, r.body, "Deleted “&lt;script&gt;alert(&#34;t&#34;)&lt;/script&gt;”")
	wantNotContains(t, r.body, "<script>alert")
}

func TestForgedFlashCookie(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	f.cookies["arto_flash"] = &http.Cookie{Name: "arto_flash", Value: "not base64 !!"}
	wantStatus(t, f.get(t, "/"), http.StatusOK)

	f.cookies["arto_flash"] = &http.Cookie{Name: "arto_flash", Value: "eyJjIjoiZXZpbCJ9"} // {"c":"evil"}
	r := f.get(t, "/")
	wantNotContains(t, r.body, `class="flash`)
}

func TestAnonymousRedirectsToLogin(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	p := f.create(t, posts.CreateInput{Title: "x", Visibility: posts.VisibilityLink})
	d := f.create(t, posts.CreateInput{Title: "draft", Status: posts.StatusDraft})
	delete(f.cookies, sessionCookie)
	for path, want := range map[string]string{
		"/":                                "/login",
		"/media":                           "/login?next=%2Fmedia",
		"/p/" + p.ID + "/revisions/1":      "/login?next=%2Fp%2F" + p.ID + "%2Frevisions%2F1",
		postPath(d):                        "/login?next=%2Fp%2F" + d.Slug + "--" + d.ID,
		"/p/" + p.ID + "/revisions/1/diff": "/login?next=%2Fp%2F" + p.ID + "%2Frevisions%2F1%2Fdiff",
		"/no-such-page":                    "/login?next=%2Fno-such-page",
	} {
		r := f.get(t, path)
		wantStatus(t, r, http.StatusSeeOther)
		if loc := r.Header().Get("Location"); loc != want {
			t.Errorf("%s: Location = %q, want %q", path, loc, want)
		}
	}
	// A cookie for no live session counts as anonymous.
	f.cookies[sessionCookie] = &http.Cookie{Name: sessionCookie, Value: "not-a-session"}
	wantStatus(t, f.get(t, "/media"), http.StatusSeeOther)
	delete(f.cookies, sessionCookie)
	// Mutations are refused too, without touching state.
	wantStatus(t, f.post(t, "/p/"+p.ID+"/delete", nil), http.StatusSeeOther)
	if _, err := f.posts.Get(context.Background(), f.env.Actor(f.admin.ID), p.ID); err != nil {
		t.Errorf("anonymous POST deleted a post: %v", err)
	}
	// A signed-out reader of a public post gets the page without controls.
	r := f.get(t, postPath(p))
	wantStatus(t, r, http.StatusOK)
	wantContains(t, r.body, `<header class="site-header"`, `href="/login`)
	wantNotContains(t, r.body, `class="art-bar"`, `class="rail"`, "pick__form", `/delete"`)
}

func TestMemberContentPages(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	m := f.member(t, "mia@example.com", "Mia Member")
	f.persona(t, m.ID, "mia-voice", "Mia Voice")
	p := f.create(t, posts.CreateInput{Actor: f.env.Actor(m.ID), Persona: "mia-voice", Title: "Mia writes"})
	img := f.uploadAs(t, m.ID, 6, "mia pic")
	f.signIn(t, m.ID)

	for _, path := range []string{"/", postPath(p), "/p/" + p.ID + "/revisions/1", "/media"} {
		wantStatus(t, f.get(t, path), http.StatusOK)
	}
	wantContains(t, f.get(t, "/_/api/v1/library").body, "Mia writes")
	wantContains(t, f.get(t, "/_/api/v1/media").body, img.Path())

	// Mutations on the member's own content work.
	wantStatus(t, f.post(t, "/p/"+p.ID+"/status", url.Values{"status": {"draft"}}), http.StatusSeeOther)
	got, err := f.posts.Get(context.Background(), f.env.Actor(m.ID), p.ID)
	if err != nil || got.Status != posts.StatusDraft {
		t.Fatalf("member unpublish: %+v, %v", got.Status, err)
	}
	wantStatus(t, f.post(t, "/media/"+img.ID+"/delete", nil), http.StatusSeeOther)
	if _, err := f.media.Get(context.Background(), f.env.MediaOwner(m.ID), img.ID); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("member image after delete: %v", err)
	}
	wantStatus(t, f.post(t, "/p/"+p.ID+"/delete", nil), http.StatusSeeOther)
	if _, err := f.posts.Get(context.Background(), f.env.Actor(m.ID), p.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("member post after delete: %v", err)
	}
}

// TestOwnerScoping checks that the admin sees and changes only their own
// content, never a member's, and vice versa.
func TestOwnerScoping(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	ctx := context.Background()
	m := f.member(t, "bea@example.com", "Bea Member")
	f.persona(t, m.ID, "bea-voice", "Bea Voice")
	f.persona(t, m.ID, "bea-alt", "Bea Alt")

	mine := f.create(t, posts.CreateInput{Title: "Admin post"})
	theirs := f.create(t, posts.CreateInput{Actor: f.env.Actor(m.ID), Persona: "bea-voice", Title: "Bea secret", BodyMarkdown: "bea body", Visibility: posts.VisibilityPrivate})
	theirDraft := f.create(t, posts.CreateInput{Actor: f.env.Actor(m.ID), Persona: "bea-voice", Title: "Bea draft", Status: posts.StatusDraft, Visibility: posts.VisibilityLink})
	theirLink := f.create(t, posts.CreateInput{Actor: f.env.Actor(m.ID), Persona: "bea-voice", Title: "Bea public", Visibility: posts.VisibilityLink})
	myImg := f.upload(t, 4, "admin pic")
	theirImg := f.uploadAs(t, m.ID, 7, "bea pic")

	// Admin (signed in by default) sees only their own content and counts.
	r := f.get(t, "/_/api/v1/library")
	wantStatus(t, r, http.StatusOK)
	wantContains(t, r.body, `"total":1`, "Admin post")
	wantNotContains(t, r.body, "Bea secret", "Bea draft", "Bea public", "Bea Voice", "bea-voice")
	for _, q := range []string{"q=bea", "status=draft", "visibility=link&q=public"} {
		wantContains(t, f.get(t, "/_/api/v1/library?"+q).body, `"items":[],"total":0`)
	}
	r = f.get(t, "/_/api/v1/media")
	wantContains(t, r.body, myImg.Path(), `"total":1`)
	wantNotContains(t, r.body, theirImg.Path())

	// Another user's private post, draft and revisions are not found.
	for _, path := range []string{
		postPath(theirs), postPath(theirDraft),
		"/p/" + theirs.ID + "/revisions/1", "/p/" + theirs.ID + "/revisions/1/diff", "/p/" + theirLink.ID + "/revisions/1",
	} {
		r := f.get(t, path)
		wantStatus(t, r, http.StatusNotFound)
		wantNotContains(t, r.body, "Bea secret", "bea body", "Bea draft")
	}
	// Their public post reads without the owner's controls.
	r = f.get(t, "/_/api/v1/artifacts/"+theirLink.ID)
	wantStatus(t, r, http.StatusOK)
	wantContains(t, r.body, "Bea public", `"canEdit":false`, `"canDelete":false`)

	// Mutations on another user's content they cannot read behave as if it
	// were gone; on a link post they can read, they are not found.
	for _, target := range []string{"/p/" + theirs.ID + "/status", "/p/" + theirs.ID + "/visibility"} {
		r = f.post(t, target, url.Values{"status": {"draft"}, "visibility": {"private"}})
		wantStatus(t, r, http.StatusSeeOther)
		wantContains(t, f.get(t, "/").body, "That artifact was already deleted.")
	}
	for _, target := range []string{"/p/" + theirLink.ID + "/status", "/p/" + theirLink.ID + "/visibility", "/p/" + theirLink.ID + "/delete"} {
		wantStatus(t, f.post(t, target, url.Values{"status": {"draft"}, "visibility": {"private"}}), http.StatusNotFound)
	}
	r = f.post(t, "/p/"+theirs.ID+"/delete", nil)
	wantStatus(t, r, http.StatusSeeOther)
	wantContains(t, f.get(t, "/").body, "That artifact was already deleted.")
	for _, p := range []posts.Post{theirs, theirLink} {
		got, err := f.posts.Get(ctx, f.env.Actor(m.ID), p.ID)
		if err != nil || got.Status != p.Status || got.Visibility != p.Visibility || got.Version != p.Version {
			t.Fatalf("other user's post changed: %+v, %v", got, err)
		}
	}
	r = f.get(t, "/media/"+theirImg.ID+"/view")
	wantStatus(t, r, http.StatusNotFound)
	wantNotContains(t, r.body, "bea pic")
	wantStatus(t, f.get(t, "/media/"+myImg.ID+"/view"), http.StatusOK)
	r = f.post(t, "/media/"+theirImg.ID+"/delete", nil)
	wantStatus(t, r, http.StatusSeeOther)
	wantContains(t, f.get(t, "/media").body, theirImg.ID)
	if _, err := f.media.Get(ctx, f.env.MediaOwner(m.ID), theirImg.ID); err != nil {
		t.Fatalf("other user's image deleted: %v", err)
	}

	// The member sees only their own content, not the admin's.
	f.signIn(t, m.ID)
	r = f.get(t, "/_/api/v1/library")
	wantContains(t, r.body, `"total":3`, "Bea secret")
	wantNotContains(t, r.body, "Admin post")
	wantStatus(t, f.get(t, "/p/"+mine.ID+"/revisions/1"), http.StatusNotFound)
	wantStatus(t, f.get(t, "/p/"+mine.ID+"/revisions/1/diff"), http.StatusNotFound)
	wantStatus(t, f.post(t, "/p/"+mine.ID+"/delete", nil), http.StatusSeeOther)
	if _, err := f.posts.Get(ctx, f.env.Actor(f.admin.ID), mine.ID); err != nil {
		t.Fatalf("member deleted the admin's post: %v", err)
	}
	wantNotContains(t, f.get(t, "/_/api/v1/media").body, myImg.Path())
}
