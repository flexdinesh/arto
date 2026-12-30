package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	accountui "github.com/flexdinesh/arto/internal/account"
	"github.com/flexdinesh/arto/internal/admin"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
	"github.com/flexdinesh/arto/internal/web"
)

// Share one origin so the browser enforces the document policy across adapters.
func sectionServer(t *testing.T, f fixture) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	auth := authn.New(f.env.Identity, authn.Options{Secure: true})
	onboard := onboarding.New(f.env.Identity, f.env.Posts)
	site := ui.Site{Name: "arto", BaseURL: "https://blog.example", Build: ui.BuildID("test")}
	ui.Register(mux)
	ui.RegisterPWA(mux, site, true)
	web.New(web.Options{
		Site: site, Identity: f.env.Identity, Posts: f.env.Posts, Media: f.env.Media,
	}).Register(mux)
	admin.New(admin.Options{
		Site: site, Identity: f.env.Identity, Posts: f.env.Posts, Media: f.env.Media,
		Auth: auth, Onboarding: onboard, Now: f.clock.Now,
	}).Register(mux)
	accountui.New(accountui.Options{
		Site: site, Identity: f.env.Identity, Posts: f.env.Posts, Notify: f.env.Notify,
		Auth: auth, Onboarding: onboard, Now: f.clock.Now,
	}).Register(mux)
	server := httptest.NewTLSServer(auth.Middleware(mux))
	t.Cleanup(server.Close)
	return server
}

func TestReactSectionsBrowser(t *testing.T) {
	t.Parallel()
	js, err := os.ReadFile("testdata/react-sections.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{1280, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			f := newFixtureWith(t, testkit.Options{Teams: true})
			p := f.create(t, posts.CreateInput{Title: "Field notes", BodyMarkdown: "Private reading marker"})
			team := "/t/" + f.env.InstallationTeam(t).Slug + "/settings"
			server := sectionServer(t, f)
			b := openPilotBrowser(t, server)
			b.call("Emulation.setDeviceMetricsOverride", map[string]any{
				"width": width, "height": 800, "deviceScaleFactor": 1, "mobile": width < 600,
			}, nil)
			b.call("Runtime.addBinding", map[string]any{"name": "pilotShown"}, nil)
			b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{
				"source": fmt.Sprintf("if (window === top) window.sections = (%s)(%q, %q, %q)", js, team, postPath(p), f.bob.id),
			}, nil)
			open := func(path string) {
				t.Helper()
				b.call("Page.navigate", map[string]any{"url": server.URL + path}, nil)
				b.read("pageshow", nil)
			}
			enterDocument := func() {
				t.Helper()
				b.key("Enter", 13)
				b.read("pageshow", nil)
			}

			// Alice can edit her profile and read the roster, but cannot manage the team.
			b.call("Network.setCookie", map[string]any{
				"url": server.URL, "name": authn.CookieName("session", "", true),
				"value": f.alice.session, "path": "/", "httpOnly": true, "secure": true,
			}, nil)
			open("/settings")
			b.eval("sections.editProfile()")
			b.call("Input.insertText", map[string]any{"text": "Alice Updated"}, nil)
			enterDocument()
			b.eval("sections.member()")
			b.eval("sections.recent()")
			enterDocument()
			if width < 600 {
				b.eval("sections.searchRecent()")
				b.key("Enter", 13)
			}
			b.eval("sections.reader()")
			enterDocument()
			b.eval("sections.logout()")
			enterDocument()
			b.eval("sections.signedOut()")

			// Chromium checks the login cookie's absolute expiry against its own clock.
			f.clock.Advance(time.Since(f.clock.Now()))
			open("/admin/users")
			b.eval("sections.login()")
			b.call("Input.insertText", map[string]any{"text": testkit.Password}, nil)
			enterDocument()
			b.eval("sections.promote()")
			enterDocument()
			b.eval("sections.admin()")
			b.eval("history.back()")
			b.eval("sections.backToTeam()")

			// Bob is a member: the form comes back refused, with the address to fix.
			b.eval("sections.inviteMember()")
			enterDocument()
			b.eval("sections.refusedInvite()")
			b.call("Input.insertText", map[string]any{"text": "new@example.com"}, nil)
			enterDocument()
			b.eval("sections.newLink()")
			// The address is the page's own: reloading neither posts again nor
			// shows the link again.
			b.call("Page.reload", nil, nil)
			b.read("pageshow", nil)
			b.eval("sections.linkGone()")
		})
	}
}
