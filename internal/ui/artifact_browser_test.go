package ui

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Both frames use the real response helper. One has no iframe sandbox
// attribute, proving the HTTP policy also protects a direct document visit.
// All network dependencies come from a local TLS fixture, never the internet.
func TestArtifactBrowserBoundary(t *testing.T) {
	t.Parallel()
	parent, err := os.ReadFile("testdata/artifact-boundary.html")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile("testdata/artifact-document.html")
	if err != nil {
		t.Fatal(err)
	}
	var forbidden atomic.Int32
	result := make(chan browserResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(parent)
	})
	mux.HandleFunc("GET /artifact", func(w http.ResponseWriter, r *http.Request) {
		html := strings.ReplaceAll(string(source), "FIXTURE_ORIGIN", "https://"+r.Host)
		if err := RenderArtifact(w, r, html); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	mux.HandleFunc("GET /library.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = fmt.Fprint(w, "window.artifactLibraryLoaded = true;")
	})
	mux.HandleFunc("GET /library.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		_, _ = fmt.Fprint(w, "body { --external-asset: yes; }")
	})
	mux.HandleFunc("GET /api", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"value":42}`)
	})
	mux.HandleFunc("GET /cors-denied", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"private":true}`)
	})
	for _, path := range []string{"/nested", "/popup", "/escaped"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			forbidden.Add(1)
			w.Header().Set("Content-Disposition", `attachment; filename="artifact-blocked.txt"`)
			_, _ = fmt.Fprint(w, "The browser must not request this route")
		})
	}
	mux.HandleFunc("GET /download", func(w http.ResponseWriter, _ *http.Request) {
		// A sandbox may fetch an allowed HTTPS resource before deciding that
		// saving it is forbidden. Network access is deliberately permitted.
		w.Header().Set("Content-Disposition", `attachment; filename="artifact-blocked.txt"`)
		_, _ = fmt.Fprint(w, "Download must not be saved")
	})
	for _, sandboxed := range []bool{false, true} {
		path := "/download-control"
		if sandboxed {
			path = "/download-sandbox"
		}
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			name := "control.txt"
			if sandboxed {
				name = "sandboxed.txt"
			}
			source := `<!doctype html><html><head><title>Generated download</title></head><body><button id="download">Generate file</button><script>
document.getElementById("download").addEventListener("click", () => {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(new Blob(["generated artifact data"], {type:"text/plain"}));
  link.download = "` + name + `";
  document.body.append(link);
  link.click();
});</script></body></html>`
			if sandboxed {
				if err := RenderArtifact(w, r, source); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
				}
			} else {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = fmt.Fprint(w, source)
			}
		})
	}
	mux.HandleFunc("POST /result", func(w http.ResponseWriter, r *http.Request) {
		var got browserResult
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case result <- got:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	got := runArtifactTLSBrowser(t, server, result, artifactBrowserOptions{downloads: true})
	if !got.Passed {
		t.Fatal(got.Detail)
	}
	if count := forbidden.Load(); count != 0 {
		t.Fatalf("sandbox made %d forbidden frame/popup/navigation requests", count)
	}
	t.Log(got.Detail)
}

// browserResult is what a fixture page POSTs to /result.
type browserResult struct {
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

type artifactBrowserOptions struct {
	downloads bool
	clipboard bool
	touch     bool
	// drive continues the test with real input and viewports.
	drive func(devtools *artifactDevTools, session string)
}

func runArtifactTLSBrowser(t *testing.T, server *httptest.Server, results <-chan browserResult, options ...artifactBrowserOptions) browserResult {
	t.Helper()
	browser := os.Getenv("ARTO_BROWSER_BINARY")
	if browser == "" {
		var err error
		browser, err = exec.LookPath("chromium")
		if err != nil {
			if os.Getenv("ARTO_BROWSER_REQUIRED") == "1" {
				t.Fatal("Chromium required but unavailable")
			}
			t.Skip("Chromium unavailable; set ARTO_BROWSER_BINARY to run browser regressions")
		}
	}
	opts := artifactBrowserOptions{}
	if len(options) != 0 {
		opts = options[0]
	}
	debugging := opts.downloads || opts.clipboard || opts.drive != nil
	dir := t.TempDir()
	if root := os.Getenv("ARTO_TEST_ARTIFACT_DIR"); root != "" {
		if !filepath.IsAbs(root) {
			t.Fatal("ARTO_TEST_ARTIFACT_DIR must be absolute")
		}
		var err error
		dir, err = os.MkdirTemp(root, "artifact-browser-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if !t.Failed() {
				_ = os.RemoveAll(dir)
			}
		})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	// Trust only this test server's key, rather than globally ignoring TLS
	// errors. Production CSP continues to require ordinary trusted HTTPS.
	keyHash := sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)
	args := []string{
		"--headless", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
		"--user-data-dir=" + t.TempDir(),
		"--ignore-certificate-errors-spki-list=" + base64.StdEncoding.EncodeToString(keyHash[:]),
	}
	if opts.touch {
		args = append(args, "--blink-settings=primaryPointerType=2,availablePointerTypes=2", "--force-prefers-reduced-motion")
	}
	if os.Getenv("ARTO_BROWSER_NO_SANDBOX") == "1" {
		args = append(args, "--no-sandbox")
	}
	var devtools *artifactDevTools
	var childRead, childWrite, hostRead, hostWrite *os.File
	if debugging {
		var err error
		childRead, hostWrite, err = os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer hostWrite.Close()
		hostRead, childWrite, err = os.Pipe()
		if err != nil {
			childRead.Close()
			t.Fatal(err)
		}
		defer hostRead.Close()
		args = append(args, "--remote-debugging-pipe")
		devtools = &artifactDevTools{write: hostWrite, read: bufio.NewReader(hostRead)}
	}
	cmd := exec.CommandContext(ctx, browser, append(args, server.URL)...)
	if debugging {
		cmd.ExtraFiles = []*os.File{childRead, childWrite}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	stderr, err := os.Create(filepath.Join(dir, "stderr.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		if debugging {
			childRead.Close()
			childWrite.Close()
		}
		t.Fatal(err)
	}
	if debugging {
		childRead.Close()
		childWrite.Close()
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer func() {
		cancel()
		<-exited
	}()
	if opts.clipboard {
		if err := devtools.call("Browser.grantPermissions", "", map[string]any{
			"origin": server.URL, "permissions": []string{"clipboardReadWrite", "clipboardSanitizedWrite"},
		}, nil); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case got := <-results:
		if got.Passed && opts.downloads {
			verifyArtifactDownloads(t, devtools, dir, server.URL)
		}
		if got.Passed && opts.drive != nil {
			opts.drive(devtools, artifactPageSession(t, devtools))
		}
		data, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "result.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		if !got.Passed {
			t.Logf("artifact browser diagnostics: %s", dir)
		}
		return got
	case err := <-exited:
		// Preserve the single completion for the deferred shutdown join.
		exited <- err
		t.Fatalf("Chromium exited before artifact result: %v; diagnostics: %s", err, dir)
	case <-ctx.Done():
		t.Fatalf("artifact browser timed out; diagnostics: %s", dir)
	}
	return browserResult{}
}
