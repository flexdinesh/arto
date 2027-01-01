// Command arto-desktop hosts the local Arto library in a native webview.
package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/ui"
)

var (
	identity = "arto"
	version  = "dev"
	commit   string
)

//go:embed links.js
var linkPreload string

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(args []string) error {
	app, err := installationFor(identity)
	if err != nil {
		return err
	}
	if len(args) == 1 && args[0] == "--self-check" {
		return selfCheck(os.Stdout, app)
	}
	if len(args) > 0 && args[0] == "--notification-helper" {
		return runNotificationHelper(app, args[1:])
	}
	if os.Getenv("MYGO_GENERATE") != "" {
		return mygo.App.Run()
	}
	guard, err := localservice.LockInstalledDesktop(app.identity)
	if err != nil {
		return err
	}
	if guard != nil {
		defer guard.Close()
	}
	mygo.App.SetName(app.name)
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &host{app: app, ctx: ctx, key: rand.Text(), target: "/"}
	if h.bridge.launch, err = ui.LocalLaunch(ui.Site{Name: app.name, DevIcon: app.identity == "arto-dev"}); err != nil {
		return err
	}
	if err := mygo.Protocol.Handle("mygo", &h.bridge); err != nil {
		return err
	}
	h.openArgs(args)
	mygo.App.OnSecondInstance(func(args []string, _ string) {
		h.openArgs(args)
		h.show()
	})
	if runtime.GOOS == "darwin" {
		// Launch Services hands URLs to the app's open-URL event.
		mygo.App.OnOpenURL(h.openLink)
		mygo.App.OnNotificationClick(func(notificationID string) {
			if id, ok := strings.CutPrefix(notificationID, publishNotificationPrefix); ok && idPattern.MatchString(id) {
				h.openLink(h.app.identity + "://artifact/" + id)
			}
		})
	}
	mygo.App.OnActivate(func(bool) { h.show() })
	mygo.App.WhenReady(h.openWindow)
	defer h.bridge.connect(nil)
	return mygo.App.Run()
}

// Host state is owned by MyGo's main thread. Scheme callbacks share only bridge.
type host struct {
	app        installation
	ctx        context.Context
	key        string
	bridge     bridge
	window     *mygo.Window
	target     string
	lastPage   string
	ready      bool
	starting   bool
	recovery   bool
	badLink    bool
	linkDialog bool
}

func (h *host) openWindow() {
	// WKWebView's default store belongs to the bundle, including on macOS
	// 12 and 13. On Linux give each installation its own persistent store.
	session := mygo.DefaultSession()
	if runtime.GOOS == "linux" {
		session = mygo.NewSession(h.app.appID)
	}
	h.window = mygo.NewWindow(mygo.WindowOptions{
		Title: "Opening " + h.app.name + "…", Width: 1100, Height: 780, MinWidth: 360, MinHeight: 480,
		BackgroundColor: "light-dark(#ffffff, #202226)", // --color-bg, until the launch page paints
		Page: mygo.PageOptions{
			Session: session, Untrusted: true,
			PreloadScript: strings.Replace(linkPreload, "__ARTO_BROWSER_TOKEN__", h.key, 1),
		},
	})
	page := h.window.Page()
	page.OnWillNavigate(h.willNavigate)
	page.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
	page.OnDidFinishLoad(h.finished)
	page.OnDidFailLoad(func(err *mygo.LoadError) { log.Printf("Arto webview: %v", err) })
	h.window.SetMenu(h.menu())
	h.load(appOrigin + launchPath)
	h.connect()
}

func (h *host) menu() *mygo.Menu {
	appMenu := mygo.RoleAppMenu
	if runtime.GOOS == "linux" {
		appMenu = mygo.RoleFileMenu // MyGo's application menu is macOS-only.
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: appMenu},
		{Role: mygo.RoleEditMenu},
		{Label: "View", Submenu: []*mygo.MenuItem{
			{Label: "Library", Accelerator: "CmdOrCtrl+L", Click: func(*mygo.MenuItem, *mygo.Window) { h.navigate("/") }},
			{Label: "Back", Accelerator: "Alt+Left", Click: func(*mygo.MenuItem, *mygo.Window) { h.window.Page().GoBack() }},
			{Label: "Forward", Accelerator: "Alt+Right", Click: func(*mygo.MenuItem, *mygo.Window) { h.window.Page().GoForward() }},
			{Role: mygo.RoleReload},
		}},
		{Label: "Artifact", Submenu: []*mygo.MenuItem{{
			Label: "Copy Artifact Link", Accelerator: "CmdOrCtrl+Shift+C",
			Click: func(*mygo.MenuItem, *mygo.Window) { h.copyArtifactLink() },
		}}},
	})
}

func (h *host) show() {
	if h.window != nil {
		h.window.Show()
		h.window.Restore()
		h.window.Focus()
	}
}

func (h *host) openArgs(args []string) {
	for _, arg := range args {
		if strings.HasPrefix(strings.ToLower(arg), h.app.identity+":") {
			h.openLink(arg)
		}
	}
}

func (h *host) openLink(raw string) {
	h.show()
	if target := artifactLink(h.app.identity, raw); target != "" {
		h.navigate(target)
		return
	}
	h.badLink = true
	h.showLinkProblem()
}

func (h *host) showLinkProblem() {
	if !h.ready || !h.badLink || h.linkDialog {
		return
	}
	h.badLink, h.linkDialog = false, true
	window := h.window
	go func() {
		_, _ = mygo.Dialog.Message(mygo.MessageOptions{
			Parent: window, Type: mygo.MessageWarning, Title: "Invalid artifact link", Message: "This artifact link is invalid",
			Detail: "Copy the artifact link again from " + h.app.name + ".",
		})
		mygo.RunOnMain(func() { h.linkDialog, h.badLink = false, false })
	}()
}

func (h *host) navigate(target string) {
	h.target = target
	if h.ready {
		h.bridge.clearNavigation()
		h.load(appOrigin + target)
	}
}

func (h *host) load(target string) {
	if err := h.window.Page().LoadURL(target); err != nil {
		log.Printf("Arto navigation: %v", err)
	}
}

func (h *host) connect() {
	if h.starting {
		return
	}
	h.starting = true
	h.window.SetTitle("Opening " + h.app.name + "…")
	go func() {
		paths, cli, err := h.ensure()
		if h.ctx.Err() != nil {
			return
		}
		mygo.RunOnMain(func() {
			h.starting = false
			if err != nil {
				h.recoverService(paths, cli, err)
				return
			}
			h.bridge.connect(localservice.HTTPClient(paths).Transport)
			h.ready = true
			h.window.SetTitle(h.app.name)
			h.navigate(h.target)
			h.showLinkProblem()
		})
	}()
}

func (h *host) ensure() (localservice.Paths, string, error) {
	paths, err := localservice.Resolve(h.app.identity)
	if err != nil {
		return paths, "", err
	}
	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return paths, "", err
	}
	cli := h.app.cli(resources)
	_, err = localservice.NewController(paths, h.app.build(), cli).Ensure(h.ctx)
	return paths, cli, err
}

func (h *host) recoverService(paths localservice.Paths, cli string, problem error) {
	if h.recovery {
		return
	}
	h.ready, h.recovery = false, true
	h.bridge.connect(nil)
	h.window.SetTitle(h.app.name)
	window := h.window
	command := h.app.identity
	if cli != "" {
		command = "'" + strings.ReplaceAll(cli, "'", "'\\''") + "'"
	}
	detail := "Run " + command + " service run in Terminal, then choose Retry."
	if errors.Is(problem, localservice.ErrIncompatible) {
		detail = "Run " + command + " service restart, or restart the foreground service in its terminal. Then choose Retry."
	} else if errors.Is(problem, os.ErrNotExist) && cli != "" {
		if _, err := os.Stat(cli); errors.Is(err, os.ErrNotExist) {
			detail = "Reinstall " + h.app.name + " to restore its bundled CLI, then choose Retry."
		}
	}
	if paths.DataDir != "" {
		detail += "\n\nService log\n" + filepath.Join(paths.DataDir, "service.log")
	}
	detail += "\n\n" + problem.Error()
	go func() {
		result, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent: window, Type: mygo.MessageError, Title: "Local library unavailable", Message: "Couldn't open the local library",
			Detail: detail, Buttons: []string{"Retry", "Quit"}, CancelButton: 1,
		})
		mygo.RunOnMain(func() {
			h.recovery = false
			if err == nil && result.Button == 0 {
				h.connect()
			} else {
				mygo.App.Quit()
			}
		})
	}()
}

func (h *host) finished() {
	u, err := url.Parse(h.window.Page().URL())
	if err != nil || !appURL(u) {
		return
	}
	if next, ok := h.bridge.handoff(u.RequestURI()); ok {
		if next.failed {
			// A failed form may already have reached the service. Recover
			// with a GET of the previous page and never replay the mutation.
			if next.method == http.MethodPost {
				h.target = h.lastPage
				if h.target == "" {
					h.target = "/"
				}
			} else {
				h.target = u.RequestURI()
			}
			paths, _ := localservice.Resolve(h.app.identity)
			resources, _ := mygo.App.Path(mygo.PathResources)
			h.recoverService(paths, h.app.cli(resources), errors.New("The local service stopped responding."))
		} else {
			h.load(next.target)
		}
		return
	}
	// Back can reach the launch page once the library is open.
	if u.Path == launchPath && h.ready {
		h.load(appOrigin + h.target)
		return
	}
	if uiPage(u.Path) {
		query := u.Query()
		if query.Has(ticketKey) {
			query.Del(ticketKey)
			u.RawQuery = query.Encode()
		}
		h.lastPage = u.RequestURI()
	}
}

func (h *host) willNavigate(event *mygo.NavigateEvent) {
	u, err := url.Parse(event.URL)
	if err == nil && navigationAllowed(u) {
		return
	}
	event.PreventDefault()
	if err != nil {
		return
	}
	action, target := nativeIntent(u, h.key, event.UserInitiated)
	switch action {
	case downloadPath:
		go h.download(target)
	case openPath:
		if err := mygo.Shell.OpenExternal(target); err != nil {
			log.Printf("open link in browser: %v", err)
		}
	}
}

func (h *host) copyArtifactLink() {
	u, err := url.Parse(h.window.Page().URL())
	if err != nil || !appURL(u) {
		return
	}
	id := postPageID(u.Path)
	if id == "" || u.Path == "/p/"+id {
		return
	}
	if err := mygo.Clipboard.Write(transfer.TextData(h.app.identity + "://artifact/" + id)); err != nil {
		log.Printf("copy artifact link: %v", err)
	}
}
