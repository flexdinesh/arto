package ui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The browser's local debugging pipe needs no listening port or third-party
// driver. Tests use only sequential request/reply calls after their fixture
// reports success, for viewport checks and review screenshots.
type artifactDevTools struct {
	write  io.Writer
	read   *bufio.Reader
	next   int
	events []artifactDevToolsEvent
}

type artifactDevToolsEvent struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (d *artifactDevTools) waitEvent(method string, accepts func(json.RawMessage) bool) (json.RawMessage, error) {
	for i, event := range d.events {
		if event.Method == method && accepts(event.Params) {
			d.events = append(d.events[:i], d.events[i+1:]...)
			return event.Params, nil
		}
	}
	for {
		message, err := d.read.ReadBytes(0)
		if err != nil {
			return nil, err
		}
		var event artifactDevToolsEvent
		if err := json.Unmarshal(message[:len(message)-1], &event); err != nil {
			return nil, err
		}
		if event.Method == method && accepts(event.Params) {
			return event.Params, nil
		}
		if event.Method != "" {
			d.events = append(d.events, event)
		}
	}
}

func (d *artifactDevTools) call(method, session string, params any, out any) error {
	d.next++
	message, err := json.Marshal(struct {
		ID        int    `json:"id"`
		Method    string `json:"method"`
		SessionID string `json:"sessionId,omitempty"`
		Params    any    `json:"params"`
	}{d.next, method, session, params})
	if err != nil {
		return err
	}
	if _, err := d.write.Write(append(message, 0)); err != nil {
		return err
	}
	for {
		message, err := d.read.ReadBytes(0)
		if err != nil {
			return err
		}
		var reply struct {
			artifactDevToolsEvent
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(message[:len(message)-1], &reply); err != nil {
			return err
		}
		if reply.ID != d.next {
			if reply.Method != "" {
				d.events = append(d.events, reply.artifactDevToolsEvent)
			}
			continue // Browser events are independent of the current request.
		}
		if reply.Error != nil {
			return fmt.Errorf("%s: %s (%d)", method, reply.Error.Message, reply.Error.Code)
		}
		if out != nil {
			return json.Unmarshal(reply.Result, out)
		}
		return nil
	}
}

func artifactPageSession(t *testing.T, devtools *artifactDevTools) string {
	t.Helper()
	var targets struct {
		Targets []struct {
			ID   string `json:"targetId"`
			Type string `json:"type"`
		} `json:"targetInfos"`
	}
	if err := devtools.call("Target.getTargets", "", map[string]any{}, &targets); err != nil {
		t.Fatal(err)
	}
	id := ""
	for _, target := range targets.Targets {
		if target.Type == "page" {
			id = target.ID
			break
		}
	}
	if id == "" {
		t.Fatal("no artifact page to capture")
	}
	var attached struct {
		Session string `json:"sessionId"`
	}
	if err := devtools.call("Target.attachToTarget", "", map[string]any{"targetId": id, "flatten": true}, &attached); err != nil {
		t.Fatal(err)
	}
	return attached.Session
}

func verifyArtifactDownloads(t *testing.T, devtools *artifactDevTools, dir, origin string) {
	t.Helper()
	session := artifactPageSession(t, devtools)
	downloads := filepath.Join(dir, "downloads")
	if err := os.Mkdir(downloads, 0700); err != nil {
		t.Fatal(err)
	}
	for _, command := range []struct {
		method, session string
		params          any
	}{
		{"Browser.setDownloadBehavior", "", map[string]any{"behavior": "allow", "downloadPath": downloads, "eventsEnabled": true}},
		{"Page.enable", session, map[string]any{}},
		{"Log.enable", session, map[string]any{}},
	} {
		if err := devtools.call(command.method, command.session, command.params, nil); err != nil {
			t.Fatal(err)
		}
	}
	click := func(path string) {
		t.Helper()
		if err := devtools.call("Page.navigate", session, map[string]any{"url": origin + path}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := devtools.waitEvent("Page.loadEventFired", func(json.RawMessage) bool { return true }); err != nil {
			t.Fatal(err)
		}
		if err := devtools.call("Log.clear", session, map[string]any{}, nil); err != nil {
			t.Fatal(err)
		}
		devtools.events = nil
		var evaluated struct {
			Result struct {
				Value struct{ X, Y float64 } `json:"value"`
			} `json:"result"`
		}
		if err := devtools.call("Runtime.evaluate", session, map[string]any{"expression": `(() => { const r=document.getElementById("download").getBoundingClientRect(); return {X:r.x+r.width/2,Y:r.y+r.height/2}; })()`, "returnByValue": true}, &evaluated); err != nil {
			t.Fatal(err)
		}
		if evaluated.Result.Value.X <= 0 || evaluated.Result.Value.Y <= 0 {
			t.Fatal("generated download button is not available")
		}
		for _, kind := range []string{"mousePressed", "mouseReleased"} {
			if err := devtools.call("Input.dispatchMouseEvent", session, map[string]any{"type": kind, "x": evaluated.Result.Value.X, "y": evaluated.Result.Value.Y, "button": "left", "clickCount": 1}, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	click("/download-control")
	completed, err := devtools.waitEvent("Browser.downloadProgress", func(raw json.RawMessage) bool {
		var event struct {
			State string `json:"state"`
		}
		return json.Unmarshal(raw, &event) == nil && (event.State == "completed" || event.State == "canceled")
	})
	if err != nil {
		t.Fatal(err)
	}
	var control struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(completed, &control); err != nil || control.State != "completed" {
		t.Fatalf("generated-download positive control did not complete: %s (%v)", completed, err)
	}
	data, err := os.ReadFile(filepath.Join(downloads, "control.txt"))
	if err != nil || string(data) != "generated artifact data" {
		t.Fatalf("generated-download positive control not saved: %q (%v)", data, err)
	}
	click("/download-sandbox")
	if _, err := devtools.waitEvent("Log.entryAdded", func(raw json.RawMessage) bool {
		var event struct {
			Entry struct {
				Text string `json:"text"`
			} `json:"entry"`
		}
		if json.Unmarshal(raw, &event) != nil {
			return false
		}
		text := strings.ToLower(event.Entry.Text)
		return strings.Contains(text, "download") && strings.Contains(text, "sandbox")
	}); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(downloads)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name() != "control.txt" {
		t.Fatalf("sandbox unexpectedly saved generated download: %v", files)
	}
	t.Log("generated downloads: trusted-click positive control saved; HTTP-sandbox trusted click denied by browser; no sandbox file saved")
}
