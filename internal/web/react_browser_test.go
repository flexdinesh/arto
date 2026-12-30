package web_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

func TestReactBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	shared := f.create(t, posts.CreateInput{Title: "Shared page", Visibility: posts.VisibilityLink, BodyMarkdown: "Public marker"})
	f.create(t, posts.CreateInput{Title: "Omitted draft", Status: posts.StatusDraft})
	f.create(t, posts.CreateInput{Title: "Omitted slides", Format: posts.FormatSlides})
	md := f.create(t, posts.CreateInput{Title: "Markdown notes", Format: posts.FormatMarkdown})
	target := f.create(t, posts.CreateInput{Title: "Zebra journal", BodyMarkdown: "## Private marker"})
	author := f.env.Actor(f.alice.id)
	series, err := f.svc.ChangeGroup(t.Context(), posts.GroupChange{
		Actor: author, Action: "create", Kind: posts.Series, Title: "Field notes", PostID: target.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ChangeGroup(t.Context(), posts.GroupChange{
		Actor: author, Action: "add", ID: series.ID, Version: series.Version, PostID: md.ID,
	}); err != nil {
		t.Fatal(err)
	}
	for i := range 18 {
		f.create(t, posts.CreateInput{Title: fmt.Sprintf("Notebook %02d", i)})
	}
	mux := http.NewServeMux()
	site := ui.Site{Name: "arto", Build: ui.BuildID("test")}
	ui.Register(mux)
	ui.RegisterPWA(mux, site, false)
	mux.Handle("/", f.handler)
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	js, err := os.ReadFile("testdata/react-browser.js")
	if err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(map[string]string{
		"page": postPath(target), "markdown": postPath(md), "shared": postPath(shared), "readerChunk": readerChunk(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{1280, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			b := openPilotBrowser(t, server)
			b.call("Emulation.setDeviceMetricsOverride", map[string]any{
				"width": width, "height": 800, "deviceScaleFactor": 1, "mobile": width < 600,
			}, nil)
			b.call("Runtime.addBinding", map[string]any{"name": "pilotShown"}, nil)
			b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": fmt.Sprintf("window.pilot = (%s)(%s)", js, config)}, nil)
			b.call("Network.setCookie", map[string]any{
				"url": server.URL, "name": sessionCookie, "value": f.alice.session, "httpOnly": true, "secure": true,
			}, nil)
			navigate := func(path string) {
				t.Helper()
				b.call("Page.navigate", map[string]any{"url": server.URL + path}, nil)
				b.read("pageshow", nil)
			}
			navigate("/?sort=title&status=published&type=page&type=markdown")
			b.eval("pilot.library()")
			b.eval("pilot.filters()")
			b.key("Escape", 27)
			// One document stays through the reader and history traversal.
			b.eval("pilot.prepare()")
			b.key("Enter", 13)
			b.eval("pilot.reader()")
			b.eval("history.back()")
			b.eval("pilot.back()")
			b.key("/", 191)
			b.eval("pilot.search()")
			b.call("Input.insertText", map[string]any{"text": "Zebra"}, nil)
			b.eval("pilot.results()")
			b.key("ArrowDown", 40)
			b.eval("pilot.selected()")
			b.key("Enter", 13)
			b.eval("pilot.reader()")
			b.key("f", 70)
			b.eval("pilot.focus(true)")
			b.key("Escape", 27)
			b.eval("pilot.focus(false)")
			b.call("Network.clearBrowserCookies", nil, nil)
			navigate(postPath(shared))
			b.eval("pilot.anonymous()")
		})
	}
}

// Read the actual lazy route from the embedded manifest so a chunk rename
// or a changed content hash cannot silently turn the network check into a no-op.
func readerChunk(t *testing.T) string {
	t.Helper()
	w := httptest.NewRecorder()
	ui.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/static/spa/manifest.json", nil))
	if w.Code != http.StatusOK {
		t.Fatal("missing embedded Vite manifest: run mise run frontend")
	}
	var chunks map[string]struct {
		File           string
		IsDynamicEntry bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &chunks); err != nil {
		t.Fatal(err)
	}
	for name, chunk := range chunks {
		if strings.HasPrefix(name, "src/routes/_app/p.$id.tsx?") && chunk.IsDynamicEntry {
			return "/static/spa/" + chunk.File
		}
	}
	t.Fatal("no lazy Page route in the embedded manifest")
	return ""
}
