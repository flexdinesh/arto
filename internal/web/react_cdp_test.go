package web_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// As in internal/ui's browser suite, use a private debugging pipe and trust
// only this fixture's TLS key. Keep the browser and all its children bounded.
type pilotBrowser struct {
	t       *testing.T
	in      *bufio.Reader
	out     *os.File
	session string
	id      int
	shown   bool
}

func openPilotBrowser(t *testing.T, server *httptest.Server) *pilotBrowser {
	t.Helper()
	binary := os.Getenv("ARTO_BROWSER_BINARY")
	if binary == "" {
		var err error
		binary, err = exec.LookPath("chromium")
		if err != nil {
			if os.Getenv("ARTO_BROWSER_REQUIRED") == "1" {
				t.Fatal(err)
			}
			t.Skip("Chromium unavailable; set ARTO_BROWSER_BINARY")
		}
	}
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close(); w.Close() })
		return r, w
	}
	read, out := pipe()
	in, write := pipe()
	hash := sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)
	args := []string{
		"--headless", "--disable-gpu", "--no-first-run", "--remote-debugging-pipe",
		"--user-data-dir=" + t.TempDir(),
		"--ignore-certificate-errors-spki-list=" + base64.StdEncoding.EncodeToString(hash[:]),
	}
	if os.Getenv("ARTO_BROWSER_NO_SANDBOX") == "1" {
		args = append(args, "--no-sandbox")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	cmd := exec.CommandContext(ctx, binary, append(args, "about:blank")...)
	cmd.ExtraFiles = []*os.File{read, write}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	read.Close()
	write.Close()
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	b := &pilotBrowser{t: t, in: bufio.NewReader(in), out: out}
	var target struct{ TargetID string }
	b.call("Target.createTarget", map[string]any{"url": "about:blank"}, &target)
	var attached struct{ SessionID string }
	b.call("Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached)
	b.session = attached.SessionID
	for _, domain := range []string{"Network", "Page", "Runtime"} {
		b.call(domain+".enable", nil, nil)
	}
	return b
}

func (b *pilotBrowser) call(method string, params map[string]any, out any) {
	b.t.Helper()
	b.id++
	msg, err := json.Marshal(struct {
		ID      int            `json:"id"`
		Method  string         `json:"method"`
		Session string         `json:"sessionId,omitempty"`
		Params  map[string]any `json:"params,omitempty"`
	}{b.id, method, b.session, params})
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err = b.out.Write(append(msg, 0)); err != nil {
		b.t.Fatal(err)
	}
	b.read(method, out)
}

// Page loads can finish before the input command returns. Remember pageshow
// across command replies, including a history restore without another load.
func (b *pilotBrowser) read(method string, out any) {
	b.t.Helper()
	if method == "pageshow" && b.shown {
		b.shown = false
		return
	}
	for {
		raw, err := b.in.ReadBytes(0)
		if err != nil {
			b.t.Fatalf("Chromium %s: %v", method, err)
		}
		var msg struct {
			ID            int
			Method        string
			Error, Result json.RawMessage
			Params        struct {
				Type     string
				Response struct {
					URL    string
					Status int
				}
				Canceled bool
			}
		}
		if err = json.Unmarshal(raw[:len(raw)-1], &msg); err != nil {
			b.t.Fatal(err)
		}
		if msg.ID == b.id {
			if msg.Error != nil {
				b.t.Fatalf("%s: %s", method, msg.Error)
			}
			if out != nil {
				if err = json.Unmarshal(msg.Result, out); err != nil {
					b.t.Fatal(err)
				}
			}
			return
		}
		p := msg.Params
		switch msg.Method {
		case "Runtime.bindingCalled":
			if method == "pageshow" {
				return
			}
			b.shown = true
		case "Runtime.exceptionThrown":
			b.t.Errorf("uncaught exception: %.1200s", raw)
		case "Runtime.consoleAPICalled":
			if p.Type == "error" {
				b.t.Errorf("console error: %.1200s", raw)
			}
		case "Network.responseReceived":
			// A refused form answers 422 with a page.
			if p.Response.Status >= 400 && (p.Type != "Document" || p.Response.Status != http.StatusUnprocessableEntity) {
				b.t.Errorf("%s returned %d", p.Response.URL, p.Response.Status)
			}
		case "Network.loadingFailed":
			if !p.Canceled {
				b.t.Errorf("load failed: %.700s", raw)
			}
		}
	}
}

func (b *pilotBrowser) eval(expression string) {
	b.t.Helper()
	var answer struct {
		ExceptionDetails *struct{ Text string }
		Result           struct{ Value json.RawMessage }
	}
	b.call("Runtime.evaluate", map[string]any{"expression": expression, "awaitPromise": true, "returnByValue": true}, &answer)
	if answer.ExceptionDetails != nil {
		b.t.Fatalf("%s: %s", expression, answer.ExceptionDetails.Text)
	}
	if len(answer.Result.Value) > 0 {
		b.t.Logf("%s: %s", expression, answer.Result.Value)
	}
}

func (b *pilotBrowser) key(key string, code int) {
	b.t.Helper()
	params := map[string]any{"type": "keyDown", "key": key, "windowsVirtualKeyCode": code}
	if key == "Enter" {
		params["text"] = "\r"
	}
	b.call("Input.dispatchKeyEvent", params, nil)
	b.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key, "windowsVirtualKeyCode": code}, nil)
}
