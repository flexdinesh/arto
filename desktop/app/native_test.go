package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/flexdinesh/arto/internal/localservice"
)

// The native check runs the production entry point on the main thread.
// The driver lives in the test executable and adds no webview bindings.
func TestMain(m *testing.M) {
	mode := os.Getenv("ARTO_DESKTOP_NATIVE")
	if mode == "" {
		os.Exit(m.Run())
	}
	result := make(chan error, 1)
	mygo.App.OnWindowCreated(func(window *mygo.Window) {
		go func() {
			err := nativeScenario(window, mode)
			result <- err
			switch {
			case mode == "cold":
				window.Close()
			case err == nil && mode == "flow" && runtime.GOOS == "linux":
				// Let the native Quit accelerator end the process.
				if err := (nativeDriver{}).key("ctrl+q"); err != nil {
					log.Fatal(err)
				}
			default:
				mygo.App.Quit()
			}
		}()
	})
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			log.Fatal(err)
		}
	default:
		log.Fatal("desktop exited before the native check completed")
	}
}

type nativeDriver struct {
	page   *mygo.Page
	binary string
	cli    string
}

func nativeScenario(window *mygo.Window, mode string) error {
	app, err := installationFor(identity)
	if err != nil {
		return err
	}
	res, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return err
	}
	d := nativeDriver{page: window.Page(), binary: os.Getenv("ARTO_DESKTOP_SHELL"), cli: app.cli(res)}
	switch mode {
	case "flow":
		return d.flow()
	case "readers":
		return d.readers()
	case "settings":
		return d.settings()
	case "cold":
		return d.check("cold artifact link and persisted appearance", `document.querySelector("h1")?.textContent === "Sandbox dashboard" &&
			document.documentElement.dataset.theme === "dark"`)
	case "recover":
		return d.recover()
	default:
		return fmt.Errorf("unknown native check %q", mode)
	}
}

func (d nativeDriver) js(script string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := d.page.EvalContext(ctx, script)
	return err
}

func (d nativeDriver) check(label, expr string) error {
	var err error
	for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		var value any
		value, err = d.page.EvalContext(ctx, expr)
		cancel()
		if value == true && err == nil {
			log.Printf("PASS %s", label)
			return nil
		}
	}
	return fmt.Errorf("%s at %s: condition %s (last error %v)", label, d.page.URL(), expr, err)
}

func (d nativeDriver) cliJSON(input io.Reader, decoded any, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, d.cli, args...)
	cmd.Stdin, cmd.Stderr = input, os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%v: %w", args, err)
	}
	return json.Unmarshal(out, decoded)
}

func (d nativeDriver) second(raw string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, d.binary, raw)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (d nativeDriver) key(key string) error {
	tool := os.Getenv("ARTO_DESKTOP_KEY_TOOL")
	if tool == "" {
		tool = "xdotool"
	}
	return exec.Command(tool, "key", key).Run()
}

// openMenu opens a popover of the artifact page and waits for an item in it.
func (d nativeDriver) openMenu(trigger, item string) error {
	if err := d.check("menu "+trigger, fmt.Sprintf(`!!document.querySelector(%q)`, trigger)); err != nil {
		return err
	}
	if err := d.js(fmt.Sprintf(`document.querySelector(%q).click(); true`, trigger)); err != nil {
		return err
	}
	return d.check("menu item "+item, fmt.Sprintf(`!!document.querySelector(%q)?.getClientRects().length`, item))
}

const actionsMenu = "button[aria-label='More actions']"

func (d nativeDriver) copyArtifact(scheme, id string) error {
	if err := d.openMenu(actionsMenu, ".menu .menu__item[aria-live]"); err != nil {
		return err
	}
	if err := d.js(`[...document.querySelectorAll(".menu .menu__item")].find(item => item.textContent.trim() === "Copy link").focus(); true`); err != nil {
		return err
	}
	if err := d.key("Return"); err != nil {
		return err
	}
	expected := scheme + "://artifact/" + id
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if value, err := mygo.Clipboard.ReadFormat(transfer.Text); err == nil && string(value) == expected {
			return nil
		}
	}
	return fmt.Errorf("the shared Copy link control did not copy %s", expected)
}

// Exercise the real module worker, protected byte reads, source dialog,
// browser clipboard and trusted Save handoff in the React UI.
func (d nativeDriver) readers() error {
	if err := d.check("React library", `!!document.querySelector("#root a[href^='/p/']")`); err != nil {
		return err
	}
	const data = "Name,Value\nDesktop sample,42\n"
	dir, err := os.MkdirTemp("", "arto-reader-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "sample.csv")
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		return err
	}
	var sheet nativeArtifact
	if err := d.cliJSON(nil, &sheet, "artifact", "create", "--persona", "personal", "--format", "csv", "--file", file, "--status", "draft", "--json"); err != nil {
		return err
	}
	if err := d.page.LoadURL(appOrigin + "/p/" + sheet.ID); err != nil {
		return err
	}
	if err := d.check("React CSV sheet", `document.querySelector("#root [role=grid]")?.textContent.includes("Desktop sample")`); err != nil {
		return err
	}
	if err := d.key("u"); err != nil {
		return err
	}
	if err := d.check("React source", `document.querySelector("dialog[open]")?.textContent.includes("Desktop sample")`); err != nil {
		return err
	}
	if err := d.js(`document.querySelector('dialog[open] button[title="Copy the whole file"]').focus(); true`); err != nil {
		return err
	}
	if err := d.key("Return"); err != nil {
		return err
	}
	if err := d.check("copy original", `document.querySelector("dialog[open]")?.textContent.includes("Copied")`); err != nil {
		return err
	}
	if got, err := mygo.Clipboard.ReadFormat(transfer.Text); err != nil || strings.ReplaceAll(string(got), "\r\n", "\n") != data {
		return fmt.Errorf("unexpected clipboard contents %q: %v", got, err)
	}
	// WebKit can normalize clipboard line endings. The download must be
	// byte-for-byte identical even after the input file has gone away.
	if err := os.Remove(file); err != nil {
		return err
	}
	mygo.App.SetPath(mygo.PathDownloads, dir)
	if err := d.js(`document.querySelector('dialog[open] a[download]').focus(); true`); err != nil {
		return err
	}
	if err := d.key("Return"); err != nil {
		return err
	}
	if err := d.checkDialog("Save original", "Return"); err != nil {
		return err
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if saved, err := os.ReadFile(file); err == nil && string(saved) == data {
			return d.check("exact download keeps source open", `!!document.querySelector("dialog[open]")`)
		}
	}
	return errors.New("original file was not saved intact")
}

func (d nativeDriver) settings() error {
	if err := d.check("React settings link", `!!document.querySelector("#root a[href='/settings']")`); err != nil {
		return err
	}
	if err := d.js(`document.querySelector("#root a[href='/settings']").click(); true`); err != nil {
		return err
	}
	if err := d.check("local appearance", `!!document.querySelector("body[data-section] #root main [data-theme-set=dark]") &&
		!document.querySelector("a[href='/settings/connections'], form[action='/settings/profile']")`); err != nil {
		return err
	}
	if err := d.page.LoadURL(appOrigin + "/settings/agents"); err != nil {
		return err
	}
	if err := d.check("local agent instructions", `document.querySelector("#root main pre")?.textContent.includes("arto-dev")`); err != nil {
		return err
	}
	if err := d.js(`document.querySelector("a[href='/settings/notifications']").click(); true`); err != nil {
		return err
	}
	// The unpacked test installation may have no desktop notification backend.
	if err := d.check("local notifications without Web Push", `!!document.querySelector("#root #device-heading") &&
		!document.querySelector("#devices-heading")`); err != nil {
		return err
	}
	if err := d.js(`document.querySelector("a[href='/settings/personas']").click(); true`); err != nil {
		return err
	}
	if err := d.check("React persona form", `!!document.querySelector("#root form[action='/settings/personas']")`); err != nil {
		return err
	}
	if err := d.js(`(() => {
		const form = document.querySelector("form[action='/settings/personas']");
		form.elements.namedItem("handle").value = "desktop-test";
		form.elements.namedItem("name").value = "Desktop test";
		form.requestSubmit();
		return true;
	})()`); err != nil {
		return err
	}
	if err := d.check("native persona POST and redirect", `!!document.querySelector("#root a[href='/settings/personas/desktop-test']") &&
		new URLSearchParams(location.search).get("notice") === "persona-created" && !location.search.includes("_arto_navigation")`); err != nil {
		return err
	}
	if err := d.js(`document.querySelector("a[href='/settings/personas/desktop-test']").click(); true`); err != nil {
		return err
	}
	return d.check("React persona edit", `document.querySelector("#root form[action='/settings/personas/desktop-test'] [name=name]")?.value === "Desktop test"`)
}

func (d nativeDriver) flow() error {
	if err := d.check("initial library, CSS and JS modules", `location.pathname === "/" &&
		document.querySelector("#root a[href^='/p/welcome-to-arto--']") &&
		document.body.innerText.includes("Welcome to Arto") &&
		getComputedStyle(document.documentElement).getPropertyValue("--color-bg").trim() !== ""`); err != nil {
		return err
	}
	if err := d.js(`document.querySelector("#root main a[href^='/p/welcome-to-arto--']").click(); true`); err != nil {
		return err
	}
	if err := d.check("welcome reader", `document.querySelector("h1")?.textContent === "Welcome to Arto"`); err != nil {
		return err
	}
	if err := d.openMenu(actionsMenu, ".menu .menu__item--danger"); err != nil {
		return err
	}
	if err := d.js(`document.querySelector(".menu .menu__item--danger").click(); true`); err != nil {
		return err
	}
	if err := d.check("delete confirmation", `!!document.querySelector("dialog[open] form[action*='/delete']")`); err != nil {
		return err
	}
	if err := d.js(`document.querySelector("dialog[open] form[action*='/delete']").requestSubmit(); true`); err != nil {
		return err
	}
	if err := d.check("empty library and deletion notice", `location.pathname === "/" &&
		document.body.innerText.includes("Create your first artifact") &&
		document.querySelector(".app-flash")?.textContent.includes("Deleted")`); err != nil {
		return err
	}
	richPage, dashboard, err := d.seed()
	if err != nil {
		return err
	}
	if err := d.second(richPage.Link); err != nil {
		return err
	}
	if err := d.check("second instance, draft preview and relative media", `document.querySelector("h1")?.textContent === "Desktop page" &&
		document.querySelector("img[alt='Desktop figure']")?.naturalWidth === 4`); err != nil {
		return err
	}
	if err := d.copyArtifact(identity, richPage.ID); err != nil {
		return err
	}
	log.Print("PASS copied draft link")
	if err := d.key("Escape"); err != nil {
		return err
	}
	if err := d.openMenu(actionsMenu, ".menu a[aria-keyshortcuts=u]"); err != nil {
		return err
	}
	if err := d.js(`document.querySelector(".menu a[aria-keyshortcuts=u]").click(); true`); err != nil {
		return err
	}
	if err := d.check("source view", `document.querySelector("dialog[open]")?.textContent.includes("Desktop figure")`); err != nil {
		return err
	}
	if err := d.js(`document.querySelector("dialog[open] button[aria-label='Close source']").click(); true`); err != nil {
		return err
	}
	if err := d.check("source closed over its artifact", `!document.querySelector("dialog[open]") && !location.search.includes("view=source")`); err != nil {
		return err
	}
	if err := d.openMenu("button[aria-label='Status: Draft']", "form[action*='/status']"); err != nil {
		return err
	}
	if err := d.js(`document.querySelector("form[action*='/status']:has([value=published])").requestSubmit(); true`); err != nil {
		return err
	}
	if err := d.check("host-managed 303 and status notice", `document.querySelector(".app-flash")?.textContent.includes("Published.") &&
		!location.search.includes("_arto_navigation")`); err != nil {
		return err
	}
	d.page.Reload()
	if err := d.check("status notice consumed once", `!!document.querySelector(".art-page") && !document.querySelector(".app-flash")`); err != nil {
		return err
	}
	if err := d.copyArtifact(identity, richPage.ID); err != nil {
		return err
	}
	log.Print("PASS copied published link")
	if err := d.page.LoadURL(appOrigin + "/p/" + richPage.ID + "?panel=revisions"); err != nil {
		return err
	}
	if err := d.check("revision history", `!!document.querySelector("a[href*='/revisions/1']")`); err != nil {
		return err
	}
	if err := d.js(`document.querySelector("a[href*='/revisions/1']").click(); true`); err != nil {
		return err
	}
	if err := d.check("revision source", `document.body.innerText.includes("First version") && document.querySelector(".revision-page")?.textContent.includes("Desktop figure")`); err != nil {
		return err
	}
	if err := d.external(richPage); err != nil {
		return err
	}
	if err := d.second(dashboard.Link); err != nil {
		return err
	}
	if err := d.check("HTML artifact sandbox", `document.querySelector("[data-artifact-frame]")?.sandbox.value === "allow-scripts"`); err != nil {
		return err
	}
	if err := d.js(`addEventListener("message", event => {
		if (event.source === document.querySelector("[data-artifact-frame]").contentWindow && event.data.type === "native-proof") {
			document.documentElement.dataset.nativeProof = JSON.stringify(event.data);
		}
	});
	let timer = setInterval(() => document.querySelector("[data-artifact-frame]").contentWindow.postMessage("native-proof", "*"), 100);
	true`); err != nil {
		return err
	}
	if err := d.check("interactive HTML without parent access, storage, IPC or agent routes", `(() => {
		const data = JSON.parse(document.documentElement.dataset.nativeProof || "{}");
		return data.interactive && data.parent && data.storage && data.native && data.agent && data.environment;
	})()`); err != nil {
		return err
	}
	if err := d.second(identity + "://artifact/" + dashboard.ID + "?view=source"); err != nil {
		return err
	}
	if err := d.checkDialog("Invalid artifact link", "Return"); err != nil {
		return err
	}
	if err := d.check("malformed link keeps the current artifact", `document.querySelector("h1")?.textContent === "Sandbox dashboard"`); err != nil {
		return err
	}
	if err := d.second(identity + "://artifact/missing"); err != nil {
		return err
	}
	if err := d.check("well-formed missing artifact gets a local 404", `location.pathname === "/p/missing" &&
		document.querySelector("h1")?.textContent === "Page not found"`); err != nil {
		return err
	}
	if err := d.page.LoadURL(appOrigin + "/settings"); err != nil {
		return err
	}
	if err := d.check("shared local appearance settings", `!!document.querySelector("[data-theme-set=dark]")`); err != nil {
		return err
	}
	if err := d.js(`document.querySelector("[data-theme-set=dark]").click(); true`); err != nil {
		return err
	}
	if err := d.check("appearance switch", `document.documentElement.dataset.theme === "dark"`); err != nil {
		return err
	}
	if file := os.Getenv("ARTO_DESKTOP_COLD_LINK_FILE"); file != "" {
		return os.WriteFile(file, []byte(dashboard.Link), 0o600)
	}
	return nil
}

type nativeArtifact struct {
	ID   string `json:"id"`
	Link string `json:"admin_url"`
}

func (d nativeDriver) seed() (richPage, dashboard nativeArtifact, err error) {
	var pngData strings.Builder
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	if err = png.Encode(&pngData, img); err != nil {
		return
	}
	var uploaded struct{ Markdown string }
	err = d.cliJSON(strings.NewReader(pngData.String()), &uploaded, "image", "upload", "--file", "-", "--alt", "Desktop figure")
	if err != nil {
		return
	}
	err = d.cliJSON(strings.NewReader("Desktop preview.\n\n"+uploaded.Markdown+"\n\n[External link](https://example.invalid/a%20b?q=one%26two#part)"),
		&richPage, "artifact", "create", "--persona", "personal", "--title", "Desktop page", "--status", "draft", "--body-file", "-")
	if err != nil {
		return
	}
	explanation, err := os.CreateTemp("", "arto-desktop-explanation-*.md")
	if err != nil {
		return
	}
	defer os.Remove(explanation.Name())
	_, writeErr := explanation.WriteString("Interactive desktop verification artifact.")
	if err = errors.Join(writeErr, explanation.Close()); err != nil {
		return
	}
	err = d.cliJSON(strings.NewReader(htmlProbe), &dashboard, "artifact", "create", "--format", "html",
		"--persona", "personal", "--title", "Sandbox dashboard", "--status", "draft",
		"--body-file", explanation.Name(), "--html-file", "-")
	return
}

const htmlProbe = `<!doctype html>
<html><head><meta charset="utf-8"><title>Sandbox dashboard</title></head>
<body><button id="counter">0</button><script>
const counter = document.querySelector("#counter");
counter.onclick = () => counter.textContent = "1";
counter.click();
const blocked = fn => { try { fn(); return false; } catch { return true; } };
let agent = false;
fetch("mygo://localhost/_/agent/cli", {method:"POST"}).catch(() => agent = true);
addEventListener("message", e => {
  if (e.source !== parent || e.data !== "native-proof") return;
  parent.postMessage({type: "native-proof", interactive: counter.textContent === "1",
    parent: blocked(() => parent.document.body), storage: blocked(() => localStorage.getItem("probe")),
    native: typeof mygo === "undefined" && blocked(() => parent.mygo),
    agent, environment: !!document.documentElement.dataset.scheme}, "*");
});
</script></body></html>`

func (d nativeDriver) external(richPage nativeArtifact) error {
	record := os.Getenv("ARTO_DESKTOP_OPENED_URL_FILE")
	if record == "" {
		return nil
	}
	if err := d.second(richPage.Link); err != nil {
		return err
	}
	if err := d.check("rendered external link", `!!document.querySelector("a[href^='https://example.invalid/']")`); err != nil {
		return err
	}
	if err := d.js(`(() => {
		const link = document.querySelector("a[href^='https://example.invalid/']");
		link.click();
		window.open(link.href);
		location.assign(link.href);
		return true;
	})()`); err != nil {
		return err
	}
	if err := d.check("synthetic external navigation stays in Arto", `document.querySelector("h1")?.textContent === "Desktop page"`); err != nil {
		return err
	}
	if _, err := os.Stat(record); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("browser launched without a trusted click: %v", err)
	}
	if err := d.js(`document.querySelector("a[href^='https://example.invalid/']").focus(); true`); err != nil {
		return err
	}
	if err := d.key("Return"); err != nil {
		return err
	}
	expected := "https://example.invalid/a%20b?q=one%26two#part"
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if out, err := os.ReadFile(record); err == nil && strings.TrimSpace(string(out)) == expected {
			log.Print("PASS trusted link opens in the OS default browser")
			return nil
		}
	}
	return fmt.Errorf("system browser did not receive %s", expected)
}

func (d nativeDriver) checkDialog(title, key string) error {
	tool := os.Getenv("ARTO_DESKTOP_KEY_TOOL")
	if tool == "" {
		tool = "xdotool"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, tool, "search", "--sync", "--onlyvisible", "--name", "^"+title+"$", "windowfocus", "key", key).Run(); err != nil {
		return fmt.Errorf("interact with %q dialog: %w", title, err)
	}
	return nil
}

func (d nativeDriver) awaitRecovery(ctx context.Context) error {
	tool := os.Getenv("ARTO_DESKTOP_KEY_TOOL")
	if tool == "" {
		tool = "xdotool"
	}
	waitCtx, done := context.WithTimeout(ctx, 25*time.Second)
	defer done()
	if err := exec.CommandContext(waitCtx, tool, "search", "--sync", "--onlyvisible",
		"--name", "^Local library unavailable$").Run(); err != nil {
		return fmt.Errorf("service recovery did not appear: %w", err)
	}
	return nil
}

func (d nativeDriver) startForeground(ctx context.Context) (func(), error) {
	service := exec.CommandContext(ctx, d.cli, "service", "run")
	service.Stderr = os.Stderr
	if err := service.Start(); err != nil {
		return nil, err
	}
	stop := func() {
		_ = service.Process.Signal(os.Interrupt)
		_ = service.Wait()
	}
	paths, err := localservice.Resolve(identity)
	if err != nil {
		stop()
		return nil, err
	}
	socket := localservice.NewController(paths, localservice.Build{Identity: identity, Protocol: localservice.Protocol}, d.cli)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if socket.Status(ctx).State == "ready" {
			return stop, nil
		}
	}
	stop()
	return nil, errors.New("foreground service did not become ready")
}

func (d nativeDriver) recover() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, label := range []string{"startup recovery and retry", "running service interruption and retry"} {
		if err := d.awaitRecovery(ctx); err != nil {
			return err
		}
		stop, err := d.startForeground(ctx)
		if err != nil {
			return err
		}
		err = d.checkDialog("Local library unavailable", "Return")
		if err == nil {
			err = d.check(label, `document.body?.innerText.includes("Welcome to Arto")`)
		}
		stop()
		if err != nil {
			return err
		}
		if label == "startup recovery and retry" {
			d.page.Reload()
		}
	}
	return nil
}
