package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
)

func nativeChecks(p *mygo.Page, f *fixture, ping *nativeProbe, deniedNavigation, deniedPopup *atomic.Int32, rawRedirect bool) error {
	var failures []error
	check := func(name string, test func() error) {
		if err := test(); err != nil {
			log.Printf("FAIL %s: %v", name, err)
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		} else {
			log.Printf("PASS %s", name)
		}
	}
	js := func(script string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err := p.EvalContext(ctx, script)
		return err
	}
	check("initial server-rendered page", func() error {
		if err := waitJS(p, `location.pathname === "/" && !!document.querySelector("#open")`); err != nil {
			return err
		}
		if err := js(`document.querySelector("#open").click(); true`); err != nil {
			return err
		}
		if err := waitJS(p, `location.pathname === "/p/fixture" && !!document.querySelector("#publish")`); err != nil {
			return err
		}
		return nil
	})
	if p.URL() != appOrigin+postPath {
		return errors.Join(failures...)
	}
	if ua, err := mygo.EvalAs[string](p, "navigator.userAgent"); err == nil {
		log.Printf("webview UA=%s", ua)
	}
	if origin, err := mygo.EvalAs[string](p, `location.origin + " / " + new URL(location.href).origin`); err == nil {
		log.Printf("page location.origin / URL.origin = %s", origin)
	}
	check("stylesheet and relative ES module imports", func() error {
		return waitJS(p, `document.documentElement.dataset.fixtureModule === "loaded" &&
			getComputedStyle(document.documentElement).getPropertyValue("--color-surface").trim() !== ""`)
	})
	check("relative image", func() error {
		return waitJS(p, `document.querySelector("#media").naturalWidth === 4 && document.querySelector("#media").naturalHeight === 3`)
	})
	probeIPC := func() error {
		if err := js(`mygo.call("Fixture.Ping").then(
			() => document.documentElement.dataset.ping = "unexpected success",
			error => document.documentElement.dataset.ping = String(error)); true`); err != nil {
			return err
		}
		if err := waitJS(p, `document.documentElement.dataset.ping?.includes("untrusted")`); err != nil {
			return err
		}
		return equalCount(ping.calls.Load(), 0)
	}
	check("top-level page cannot call native binding", probeIPC)
	for _, frame := range []struct{ name, selector string }{
		{"HTML artifact", "#artifact"}, {"interactive Markdown", ".post-component__frame"},
	} {
		check(frame.name, func() error {
			probe := fmt.Sprintf(`(() => {
				const frame = document.querySelector(%q);
				if (!frame || frame.sandbox.value !== "allow-scripts" || frame.referrerPolicy !== "no-referrer") return false;
				const result = JSON.parse(frame.dataset.boundary || "{}");
				return ["interactive", "parentDOM", "cookies", "storage", "nativeAPI", "agentFetch", "cspConnect", "environment"]
					.every(key => result[key] === true);
			})()`, frame.selector)
			if err := waitJS(p, probe); err != nil {
				detail, _ := mygo.EvalAs[string](p, fmt.Sprintf(`JSON.stringify({
					boundary: document.querySelector(%q)?.dataset.boundary,
					policy: document.documentElement.dataset.policyViolation,
					fallback: document.querySelector(".post-component__error")?.textContent,
				})`, frame.selector))
				return fmt.Errorf("%w: %s", err, detail)
			}
			return nil
		})
	}
	check("agent route excluded", func() error {
		if err := js(`fetch("/mcp", {method: "POST"}).then(r => document.documentElement.dataset.agent = String(r.status)); true`); err != nil {
			return err
		}
		if err := waitJS(p, `document.documentElement.dataset.agent === "404"`); err != nil {
			return err
		}
		return equalCount(f.agent.Load(), 0)
	})
	check("off-app navigation and popup denied", func() error {
		if err := js(`window.open("https://example.invalid/"); location.assign("https://example.invalid/"); true`); err != nil {
			return err
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && (deniedNavigation.Load() == 0 || deniedPopup.Load() == 0) {
			time.Sleep(25 * time.Millisecond)
		}
		if deniedNavigation.Load() == 0 || deniedPopup.Load() == 0 || p.URL() != appOrigin+postPath {
			return fmt.Errorf("blocked navigation=%d popup=%d page=%q", deniedNavigation.Load(), deniedPopup.Load(), p.URL())
		}
		return nil
	})
	check("copy local artifact link", func() error {
		if err := copyLink(p); err != nil {
			return err
		}
		copied, err := mygo.Clipboard.ReadFormat(transfer.Text)
		if err != nil {
			return err
		}
		if string(copied) != "arto://artifact/"+postID {
			return fmt.Errorf("read back %q", copied)
		}
		return nil
	})
	check("plain form POST, 303 and one-shot notice", func() error {
		if err := js(`document.querySelector("#publish").requestSubmit(); true`); err != nil {
			return err
		}
		if err := waitJS(p, `location.pathname === "/p/fixture" &&
			document.querySelector("#status")?.textContent === "Published" &&
			document.querySelector('[role="status"]')?.textContent.includes("Artifact published.")`); err != nil {
			result := fmt.Errorf("%w (page=%q writes=%d notice reads=%d)", err, p.URL(), f.changes.Load(), f.notices.Load())
			if rawRedirect && p.URL() == appOrigin+statusPath && f.changes.Load() == 1 {
				// Diagnose Set-Cookie independently of automatic navigation.
				if err := p.LoadURL(appOrigin + postPath); err == nil {
					if err := waitJS(p, `location.pathname === "/p/fixture" &&
						document.querySelector("#status")?.textContent === "Published"`); err == nil {
						log.Printf("raw 303 diagnostic: after explicit GET, notice reads=%d", f.notices.Load())
					}
				}
			}
			return result
		}
		if err := js(`location.reload(); true`); err != nil {
			return err
		}
		if err := waitJS(p, `document.querySelector("#status")?.textContent === "Published" &&
			!document.querySelector('[role="status"]')`); err != nil {
			return err
		}
		return errors.Join(equalCount(f.changes.Load(), 1), equalCount(f.notices.Load(), 1))
	})
	check("native isolation counters", func() error {
		return errors.Join(equalCount(f.agent.Load(), 0), equalCount(ping.calls.Load(), 0))
	})
	check("direct artifact document cannot call native binding", func() error {
		if err := p.LoadURL(appOrigin + framePath); err != nil {
			return err
		}
		if err := waitJS(p, `location.pathname === "/_/artifacts/fixture" &&
			!!document.querySelector("#count")`); err != nil {
			return err
		}
		return probeIPC()
	})
	return errors.Join(failures...)
}

func equalCount(got, want int32) error {
	if got != want {
		return fmt.Errorf("observed %d calls, want %d", got, want)
	}
	return nil
}

func waitJS(p *mygo.Page, expression string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var last error
	for ctx.Err() == nil {
		value, err := p.EvalContext(ctx, expression)
		if err == nil && value == true {
			return nil
		}
		last = err
		time.Sleep(45 * time.Millisecond)
	}
	if last != nil {
		return fmt.Errorf("timed out on %s: %w", p.URL(), last)
	}
	return fmt.Errorf("condition unmet on %s", p.URL())
}
