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

// Report from authored code, through the real artifact runtime. A WindowProxy
// can survive a reload, so identify the live document separately.
const presentationHTML = `<!doctype html>
<html data-arto-kit="v1"><head><title>Sandbox probe</title></head>
<body><p id="frame-only">Sandbox contents</p><script>
const instance = crypto.randomUUID()
function denied(read) {
  try { read(); return false } catch (error) { return error.name === "SecurityError" }
}
function report() {
  const root = document.documentElement
  if (!root.dataset.scheme) return
  parent.postMessage({
    type: "test:environment", instance,
    isolated: denied(() => parent.document) && denied(() => document.cookie) &&
      denied(() => localStorage) && document.referrer === "",
    scheme: root.dataset.scheme, motion: root.dataset.reducedMotion,
    accent: root.style.getPropertyValue("--color-accent").trim(),
  }, new URL(document.URL).origin)
}
addEventListener("arto:environment", report)
report()
</script></body></html>`

func TestReactPresentationBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	html := f.create(t, posts.CreateInput{Title: "Sandbox", Format: posts.FormatHTML, ArtifactHTML: presentationHTML})
	slides := f.create(t, posts.CreateInput{Title: "Briefing", Format: posts.FormatSlides, BodyMarkdown: deckBody})
	diagram := f.create(t, posts.CreateInput{
		Title: "Routing", Format: posts.FormatMermaid, BodyMarkdown: "flowchart LR\n  A[Order] --> B[Dispatch]",
	})
	mux := http.NewServeMux()
	ui.Register(mux)
	ui.RegisterPWA(mux, ui.Site{Name: "arto", Build: ui.BuildID("test")}, false)
	mux.Handle("/", f.handler)
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)

	js, err := os.ReadFile("testdata/react-presentation.js")
	if err != nil {
		t.Fatal(err)
	}
	b := openPilotBrowser(t, server)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{
		"width": 1280, "height": 800, "deviceScaleFactor": 1, "mobile": false,
	}, nil)
	b.call("Network.setCookie", map[string]any{
		"url": server.URL, "name": sessionCookie, "value": f.alice.session, "httpOnly": true, "secure": true,
	}, nil)
	b.call("Runtime.addBinding", map[string]any{"name": "pilotShown"}, nil)
	// Only the top document signals navigation. Never inject the probe into the sandbox.
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{
		"source": fmt.Sprintf("if (window === top) window.presentation = (%s)()", js),
	}, nil)
	open := func(path string) {
		t.Helper()
		b.call("Page.navigate", map[string]any{"url": server.URL + path}, nil)
		b.read("pageshow", nil)
		b.eval("presentation.reader()")
	}
	preferences := func(scheme, motion string) {
		t.Helper()
		b.call("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
			{"name": "prefers-color-scheme", "value": scheme},
			{"name": "prefers-reduced-motion", "value": motion},
		}}, nil)
	}

	preferences("light", "no-preference")
	open(postPath(html))
	b.eval(fmt.Sprintf("presentation.sandbox(%q)", html.ID))
	b.key("f", 70)
	b.eval("presentation.focus(true)")
	b.key("u", 85)
	b.eval("presentation.source()")
	b.key("Escape", 27)
	b.eval("presentation.closed()")
	b.eval("presentation.focus(true)")
	b.key("Escape", 27)
	b.eval("presentation.focus(false)")
	preferences("dark", "reduce")
	b.eval("presentation.updated()")

	open(postPath(slides) + "#slide-2")
	b.eval("presentation.deck()")
	b.key("Enter", 13)
	b.eval("presentation.slide(2)")
	b.key("ArrowRight", 39)
	b.eval("presentation.slide(3)")
	b.eval("presentation.exit()")

	open(postPath(diagram))
	b.eval("presentation.diagram()")
}
