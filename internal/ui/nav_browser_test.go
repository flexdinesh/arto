package ui

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// From 64rem the navigation is a sidebar whose edge drags, steps and resets
// its width, which the next page has from its first layout; dragged past the
// minimum it hides and keeps the width it had. In the installed app a tap
// that moves a little stays a tap where a pull would reload.
func TestNavBrowser(t *testing.T) {
	t.Parallel()
	set := template.Must(template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html"))
	bindRender(set)
	// The edge is React's (frontend/src/components/shell.tsx).
	template.Must(set.Parse(`{{define "fixture"}}<!doctype html>
<html lang="en"><head>{{template "ui-head-core"}}<title>Library</title></head>
<body><div class="app-shell">{{template "ui-rail" (props "site" "arto")}}
<div class="rail-resize" role="separator" aria-orientation="vertical" aria-controls="nav" aria-label="Resize navigation" tabindex="0" data-rail-resize></div>
<div class="app-shell__main"><main id="main"><p>Rows</p></main></div></div>
<script>window.firstWidth = document.getElementById("nav").getBoundingClientRect().width;</script>
<script type="module" src="{{asset "js/rail.js"}}"></script>
<script type="module" src="{{asset "js/pull-reload.js"}}"></script>
<script type="module" src="/ready.js"></script></body></html>{{end}}`))
	results := make(chan browserResult, 1)
	mux := http.NewServeMux()
	mux.Handle("GET /static/", Handler())
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		if err := set.ExecuteTemplate(w, "fixture", nil); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("GET /ready.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`await fetch("/result", {method: "POST"});`))
	})
	mux.HandleFunc("POST /result", func(w http.ResponseWriter, _ *http.Request) {
		select {
		case results <- browserResult{Passed: true}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	drive := func(devtools *artifactDevTools, session string) {
		call := func(method string, params map[string]any, out any) {
			t.Helper()
			if err := devtools.call(method, session, params, out); err != nil {
				t.Fatal(err)
			}
		}
		waitForLoad := func() {
			t.Helper()
			if _, err := devtools.waitEvent("Page.loadEventFired", func(json.RawMessage) bool { return true }); err != nil {
				t.Fatal(err)
			}
		}
		open := func(width int) {
			t.Helper()
			call("Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": 800, "deviceScaleFactor": 1, "mobile": false}, nil)
			devtools.events = nil
			call("Page.navigate", map[string]any{"url": server.URL + "/"}, nil)
			waitForLoad()
		}
		holds := func(expression string) bool {
			t.Helper()
			var out struct {
				Result struct {
					Value bool `json:"value"`
				} `json:"result"`
			}
			call("Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true}, &out)
			return out.Result.Value
		}
		want := func(what, expression string) {
			t.Helper()
			for range 100 {
				if holds(expression) {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatalf("%s: %s is false", what, expression)
		}
		press := func(key string, code int) {
			t.Helper()
			down := map[string]any{"type": "keyDown", "key": key, "code": key, "windowsVirtualKeyCode": code}
			if key == "Enter" {
				down["text"] = "\r"
			}
			call("Input.dispatchKeyEvent", down, nil)
			call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key, "code": key, "windowsVirtualKeyCode": code}, nil)
		}
		const (
			nav    = `document.getElementById("nav")`
			shown  = nav + `.checkVisibility()`
			hidden = `document.documentElement.hasAttribute("data-rail-collapsed")`
		)
		call("Page.enable", map[string]any{}, nil)

		call("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true}, nil)
		call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `Object.defineProperty(navigator, "standalone", { value: true });`}, nil)
		open(390)
		// Each step of a finger from (150, 300), as a page in Safari sees it:
		// Chromium keeps the first few to itself. Reports whether one was kept
		// from the browser, which would lose a tap.
		move := func(dx, dy int, then string) string {
			return fmt.Sprintf(`(() => {
				const target = document.querySelector("main");
				const fire = (type, x, y) => {
					const touch = new Touch({ identifier: 1, target, clientX: x, clientY: y });
					const event = new TouchEvent(type, { bubbles: true, cancelable: true, touches: type === "touchend" ? [] : [touch], changedTouches: [touch] });
					target.dispatchEvent(event);
					return event.defaultPrevented;
				};
				fire("touchstart", 150, 300);
				let kept = false;
				for (let i = 1; i <= 10; i++) kept = fire("touchmove", 150 + %d * i / 10, 300 + %d * i / 10) || kept;
				const left = document.querySelector(".app-shell__main").getBoundingClientRect().left;
				fire("touchend", 150 + %[1]d, 300 + %[2]d);
				const reloads = document.querySelector(".pull-reload")?.dataset.state === "reloading";
				return %s;
			})()`, dx, dy, then)
		}
		want("pull to reload is on", `document.querySelector(".pull-reload") !== null`)
		for _, drift := range [][2]int{{8, 2}, {-8, 2}, {2, 8}} {
			if !holds(move(drift[0], drift[1], "!kept && !reloads")) {
				t.Fatalf("a tap that moves by %v is taken from the browser", drift)
			}
		}
		if !holds(move(200, 10, "!kept && left === 0")) {
			t.Fatal("a sideways drag moved the page")
		}
		devtools.events = nil
		if !holds(move(4, 200, "kept && reloads")) {
			t.Fatal("a pull from the top does not reload")
		}

		// Wait for the pull's own reload: a second navigation can race it.
		waitForLoad()
		call("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": false}, nil)

		// The edge, dragged with a mouse at the sidebar's right edge.
		const (
			width  = `Math.round(` + nav + `.getBoundingClientRect().width)`
			stored = `localStorage.getItem("arto-rail-width")`
			handle = `document.querySelector("[data-rail-resize]")`
		)
		mouse := func(kind string, x, buttons int) {
			t.Helper()
			event := map[string]any{"type": kind, "x": x, "y": 400, "buttons": buttons}
			if kind != "mouseMoved" {
				event["button"] = "left"
				event["clickCount"] = 1
			}
			call("Input.dispatchMouseEvent", event, nil)
		}
		drag := func(from, to int) {
			t.Helper()
			mouse("mousePressed", from, 1)
			mouse("mouseMoved", (from+to)/2, 1)
			mouse("mouseMoved", to, 1)
			mouse("mouseReleased", to, 0)
		}
		open(1280)
		want("the sidebar has its default width from the first layout", `window.firstWidth === 240 && `+width+` === 240 && `+handle+`.checkVisibility()`)
		drag(240, 320)
		want("dragging the edge sets the width", width+` === 320 && `+stored+` === "320"`)
		open(1280)
		want("the next page has it from the first layout", `window.firstWidth === 320 && `+width+` === 320`)
		drag(320, 700)
		want("the width stops at the maximum", width+` === 400 && `+stored+` === "400"`)
		holds(handle + `.focus()`)
		press("ArrowLeft", 37)
		want("the arrow keys step it", width+` === 384 && `+handle+`.ariaValueNow === "384" && `+stored+` === "384"`)
		press("Home", 36)
		want("Home takes the minimum", width+` === 200 && `+handle+`.ariaValueMin === "200"`)
		press("End", 35)
		want("End takes the maximum", width+` === 400 && `+handle+`.ariaValueMax === "400"`)
		drag(400, 400)
		drag(400, 400)
		want("a double click returns the default", width+` === 240 && `+stored+` === null`)
		drag(240, 300)
		mouse("mousePressed", 300, 1)
		mouse("mouseMoved", 350, 1)
		want("the drag follows the pointer", width+` === 350`)
		press("Escape", 27)
		mouse("mouseReleased", 350, 0)
		want("Escape puts the width back", width+` === 300 && `+stored+` === "300"`)
		drag(300, 100)
		want("dragged past the minimum it hides", "!"+shown+" && "+hidden+` && localStorage.getItem("arto-rail") === "collapsed" && `+stored+` === "300"`)
		open(1280)
		want("the next page keeps it hidden", "!"+shown)
		holds(`document.documentElement.removeAttribute("data-rail-collapsed"); localStorage.removeItem("arto-rail")`)
		want("it opens with the width it had", shown+" && "+width+` === 300`)
		holds(`localStorage.setItem("arto-rail-width", "9999")`)
		open(1280)
		want("a stored width stays inside the range", `window.firstWidth === 400`)
	}
	if got := runArtifactTLSBrowser(t, server, results, artifactBrowserOptions{drive: drive}); !got.Passed {
		t.Fatal(got.Detail)
	}
}
