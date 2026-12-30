// Command fixture checks Arto's page contract in MyGo's native webviews.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"runtime"
	"runtime/debug"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
)

type nativeProbe struct{ calls atomic.Int32 }

func (p *nativeProbe) Ping() string {
	p.calls.Add(1)
	return "fixture-native"
}

func copyLink(page *mygo.Page) error {
	u, err := url.Parse(page.URL())
	if err != nil || !appURL(u) || u.EscapedPath() != postPath {
		return errors.New("open the artifact preview to copy its link")
	}
	return mygo.Clipboard.Write(transfer.TextData("arto://artifact/" + postID))
}

func main() {
	check := flag.Bool("check", false, "run native checks and exit (writes a test link to the clipboard)")
	rawRedirect := flag.Bool("raw-redirect", false, "probe native 303 and Set-Cookie handling without the host adapter")
	flag.Parse()
	if err := run(*check, *rawRedirect); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(check, rawRedirect bool) error {
	log.Printf("OS=%s arch=%s mygo=%s raw-redirect=%t", runtime.GOOS, runtime.GOARCH, mygoVersion(), rawRedirect)
	f, err := newFixture()
	if err != nil {
		return err
	}
	socket, closeSocket, err := f.listen()
	if err != nil {
		return err
	}
	defer closeSocket()
	transport := socketTransport(socket)
	defer transport.CloseIdleConnections()
	var redirects *hostRedirect
	if !rawRedirect {
		redirects = &hostRedirect{}
	}
	if err := mygo.Protocol.Handle("mygo", schemeBridge(transport, redirects)); err != nil {
		return err
	}
	ping := &nativeProbe{}
	if check {
		mygo.BindAs("Fixture", ping)
	}
	var deniedNavigation, deniedPopup atomic.Int32
	result := make(chan error, 1)
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{
			Title: "Arto desktop fixture", Width: 900, Height: 740,
			Page: mygo.PageOptions{Session: mygo.NewEphemeralSession(), Untrusted: true},
		})
		page := w.Page()
		page.OnWillNavigate(func(e *mygo.NavigateEvent) {
			if !navigationAllowed(e.URL) {
				deniedNavigation.Add(1)
				e.PreventDefault()
			}
		})
		page.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions {
			deniedPopup.Add(1)
			return nil
		})
		page.OnDidFailLoad(func(err *mygo.LoadError) { log.Printf("webview load: %v", err) })
		if redirects != nil {
			page.OnDidFinishLoad(func() {
				if page.URL() == appOrigin+statusPath {
					if target := redirects.destination(); target != "" {
						if err := page.LoadURL(target); err != nil {
							log.Printf("host redirect: %v", err)
						}
					}
				}
			})
		}
		w.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu},
			{Label: "Artifact", Submenu: []*mygo.MenuItem{{
				Label: "Copy Link", Accelerator: "CmdOrCtrl+Shift+C", Click: func(*mygo.MenuItem, *mygo.Window) {
					if err := copyLink(page); err != nil {
						log.Print(err)
					}
				},
			}}},
		}))
		if err := page.LoadURL(appOrigin + "/"); err != nil {
			result <- err
			mygo.App.Quit()
			return
		}
		if check {
			go func() {
				result <- nativeChecks(page, f, ping, &deniedNavigation, &deniedPopup, rawRedirect)
				mygo.App.Quit()
			}()
		}
	})
	if err := mygo.App.Run(); err != nil {
		return err
	}
	select {
	case err := <-result:
		return err
	default:
		if check {
			return fmt.Errorf("native suite exited before reporting")
		}
		return nil
	}
}

func mygoVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "github.com/egoist/mygo" {
				return dep.Version
			}
		}
	}
	return "unknown"
}
