package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

func TestReactManagementBrowser(t *testing.T) {
	t.Parallel()
	js, err := os.ReadFile("testdata/react-management.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{1280, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			f := newFixture(t)
			p := f.create(t, posts.CreateInput{
				Title: "Route report", BodyMarkdown: "Original route", Status: posts.StatusPublished,
				Visibility: posts.VisibilityPrivate, Format: posts.FormatPage,
			})
			actor := f.env.Actor(f.alice.id)
			group, err := f.svc.ChangeGroup(t.Context(), posts.GroupChange{
				Action: "create", Actor: actor, Title: "Routes", Kind: posts.Collection, PostID: p.ID,
			})
			if err != nil {
				t.Fatal(err)
			}
			body := "Revised route"
			if _, err := f.svc.Update(t.Context(), posts.UpdateInput{
				Actor: actor, ID: p.ID, ExpectedVersion: p.Version, BodyMarkdown: &body,
			}); err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			ui.Register(mux)
			ui.RegisterPWA(mux, ui.Site{Name: "arto", Build: ui.BuildID("test")}, false)
			mux.Handle("/", f.handler)
			server := httptest.NewTLSServer(mux)
			t.Cleanup(server.Close)

			b := openPilotBrowser(t, server)
			b.call("Emulation.setDeviceMetricsOverride", map[string]any{
				"width": width, "height": 800, "deviceScaleFactor": 1, "mobile": width < 600,
			}, nil)
			b.call("Network.setCookie", map[string]any{
				"url": server.URL, "name": sessionCookie, "value": f.alice.session, "httpOnly": true, "secure": true,
			}, nil)
			b.call("Runtime.addBinding", map[string]any{"name": "pilotShown"}, nil)
			b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{
				"source": fmt.Sprintf("if (window === top) window.management = (%s)(%q, %q, %q)", js, postPath(p), p.ID, group.ID),
			}, nil)
			open := func(path string) {
				t.Helper()
				b.call("Page.navigate", map[string]any{"url": server.URL + path + "?from=sort%3Dtitle&group=" + group.ID}, nil)
				b.read("pageshow", nil)
			}

			open(postPath(p))
			b.eval("management.reader()")
			b.key("Enter", 13)
			b.eval("management.details()")
			b.eval("management.revisionsTab()")
			b.key("Enter", 13)
			b.eval("management.revisions(2)")
			b.key("Escape", 27)
			b.eval("management.closed()")
			b.key("i", 73)
			b.eval("management.details()")

			// Edit in place. Saving returns to Details with a flash message.
			b.eval("management.edit()")
			b.key("Enter", 13)
			b.eval("management.title()")
			b.call("Input.insertText", map[string]any{"text": "Final report"}, nil)
			b.eval("management.save()")
			b.key("Enter", 13)
			b.read("pageshow", nil)
			b.eval("management.saved()")
			b.key("Enter", 13)
			b.eval("management.draft()")
			b.key("Enter", 13)
			b.read("pageshow", nil)
			b.eval("management.details()")
			got, err := f.svc.Get(t.Context(), actor, p.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Version != 4 || got.Title != "Final report" || got.Status != posts.StatusDraft || got.BodyMarkdown != body {
				t.Fatalf("after title and status changes: v%d %q %s %q", got.Version, got.Title, got.Status, got.BodyMarkdown)
			}

			// Navigate into history and compare revisions in place.
			b.eval("management.revisionsTab()")
			b.key("Enter", 13)
			b.eval("management.revisions(4)")
			b.eval("management.first()")
			b.key("Enter", 13)
			b.eval("management.snapshot(1)")
			b.eval("management.newer()")
			b.key("Enter", 13)
			b.eval("management.snapshot(2)")
			b.eval("management.compare()")
			b.key("Enter", 13)
			b.eval("management.bodyDiff()")
			b.eval("history.back()")
			b.eval("management.snapshot(2)")

			open("/p/" + p.ID + "/revisions/3/diff")
			b.eval("management.titleDiff()")
			b.key("Enter", 13)
			b.eval("management.bodyDiff()")
			b.eval("management.current()")
			b.key("Enter", 13)
			b.eval("management.revisions(4)")
		})
	}
}
