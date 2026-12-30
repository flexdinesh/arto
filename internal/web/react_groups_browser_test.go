package web_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

func TestReactGroupsBrowser(t *testing.T) {
	t.Parallel()
	js, err := os.ReadFile("testdata/react-groups.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{1280, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			f := newFixture(t)
			img := f.env.Image(t, f.env.MediaOwner(f.alice.id), 80, 40, "Trail map")
			first := f.create(t, posts.CreateInput{
				Title: "Departure", BodyMarkdown: "Route marker\n\n![Map](" + img.Path() + ")",
			})
			second := f.create(t, posts.CreateInput{Title: "Arrival"})
			series, err := f.svc.ChangeGroup(t.Context(), posts.GroupChange{
				Actor: f.env.Actor(f.alice.id), Action: "create", Kind: posts.Series, Title: "Journey", PostID: first.ID,
			})
			if err != nil {
				t.Fatal(err)
			}

			mux := http.NewServeMux()
			ui.Register(mux)
			ui.RegisterPWA(mux, ui.Site{Name: "arto", Build: ui.BuildID("test")}, false)
			media.NewHTTP(f.env.Media, nil).Register(mux)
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
			config, err := json.Marshal(map[string]string{
				"series": series.Path(), "first": postPath(first), "second": postPath(second),
				"image": img.Path(), "viewer": "/media/" + img.ID + "/view",
			})
			if err != nil {
				t.Fatal(err)
			}
			b.call("Runtime.addBinding", map[string]any{"name": "pilotShown"}, nil)
			b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{
				"source": fmt.Sprintf("if (window === top) window.groups = (%s)(%s)", js, config),
			}, nil)
			b.call("Page.navigate", map[string]any{"url": server.URL + "/?show=series&sort=title"}, nil)
			b.read("pageshow", nil)
			b.eval("groups.openSeries()")
			b.eval("groups.chooseAdd()")
			b.eval("groups.addPart()")
			b.eval("groups.readFirst()")
			b.eval("groups.reader()")
			b.eval("groups.openMedia()")
			b.eval("groups.viewer()")
			b.eval("history.back()")
			b.eval("groups.grid()")
			b.eval("history.forward()")
			b.eval("groups.viewer()")
			b.key("Escape", 27)
			b.eval("groups.grid()")
		})
	}
}
