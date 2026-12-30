package localservice

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var testBuild = Build{Identity: "arto", Version: "test", Protocol: Protocol}

func TestInstallationPathsAndLaunchAgent(t *testing.T) {
	t.Parallel()
	env := func(key string) string {
		return map[string]string{"XDG_DATA_HOME": "/fixture/data", "XDG_RUNTIME_DIR": "/fixture/run", "XDG_CONFIG_HOME": "/fixture/config"}[key]
	}
	for _, platform := range []string{"linux", "darwin"} {
		stable, err := resolve(platform, 1000, "arto", "/fixture/home", env)
		if err != nil {
			t.Fatal(err)
		}
		dev, err := resolve(platform, 1000, "arto-dev", "/fixture/home", env)
		if err != nil {
			t.Fatal(err)
		}
		if stable.DataDir == dev.DataDir || stable.Socket() == dev.Socket() || stable.Definition == dev.Definition {
			t.Fatalf("%s paths overlap: %+v and %+v", platform, stable, dev)
		}
		if platform == "linux" && dev.Socket() != "/fixture/run/arto-dev/arto.sock" {
			t.Fatalf("Linux discovery ignored XDG_RUNTIME_DIR: %s", dev.Socket())
		}
	}
	p := Paths{DataDir: "/fixture/Library/Application Support/arto-dev", RuntimeDir: "/private/tmp/arto-runtime-501/arto-dev"}
	executable := "/fixture/Arto & Dev.app/Contents/Resources/arto-dev"
	definition := renderDefinition("darwin", "arto-dev", executable, p)
	var plist struct {
		Dict struct {
			Strings []string `xml:"string"`
			Args    []string `xml:"array>string"`
		} `xml:"dict"`
	}
	if err := xml.Unmarshal(definition, &plist); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(plist.Dict.Strings, " "); got != "io.github.flexdinesh.arto-dev Background" {
		t.Fatalf("launch agent label and session: %q", got)
	}
	if !slices.Equal(plist.Dict.Args, managerArgs(executable, p)) {
		t.Fatalf("launch agent arguments: %q", plist.Dict.Args)
	}
	output := "user/501/io.github.flexdinesh.arto-dev = {\n\tpath = /fixture/agent.plist\n\tstate = running\n\tprogram = " + executable +
		"\n\targuments = {\n\t\t" + strings.Join(managerArgs(executable, p), "\n\t\t") +
		"\n\t}\n\tenvironment = {\n\t\tpid = ignored\n\t}\n\tpid = 23\n\truns = 2\n}\n"
	state := launchdState(output)
	if state.path != "/fixture/agent.plist" || state.pid != 23 || !state.active || state.runs != 2 ||
		state.program != executable || !slices.Equal(state.args, managerArgs(executable, p)) {
		t.Fatalf("launchd status: %+v", state)
	}
}

func fixture(t *testing.T) Paths {
	t.Helper()
	root := "/tmp"
	if runtime.GOOS == "darwin" {
		root = "/private/tmp"
	}
	// Use a short, private fixture even when the test's full name is long.
	base, err := os.MkdirTemp(root, "arto-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	return Paths{DataDir: filepath.Join(base, "data"), RuntimeDir: filepath.Join(base, "run"), Definition: filepath.Join(base, "units", "arto.service")}
}

func testProduct(context.Context, Paths) (http.Handler, func(), error) {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "product") }), nil, nil
}

func waitInstance(t *testing.T, ctx context.Context, p Paths) Instance {
	t.Helper()
	for {
		got, err := probe(ctx, p, testBuild)
		if err == nil {
			return got
		}
		if !errors.Is(err, errOffline) || ctx.Err() != nil {
			t.Fatalf("wait for socket: %v (%v)", err, ctx.Err())
		}
		_ = pause(ctx)
	}
}

func foreground(t *testing.T, p Paths, build Build) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, p, build, false, testProduct) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("foreground service did not exit")
		}
	})
	return cancel, done
}

func TestForegroundReuseAndShutdown(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stop, _ := foreground(t, p, testBuild)
	instance := waitInstance(t, ctx, p)
	if instance.Managed || instance.PID != os.Getpid() {
		t.Fatalf("unexpected foreground instance: %+v", instance)
	}
	dir, _ := os.Stat(p.RuntimeDir)
	sock, err := socketInfo(p.Socket())
	if err != nil || dir.Mode().Perm() != 0o700 || owner(dir) != os.Geteuid() || sock.Mode().Perm() != 0o600 {
		t.Fatalf("private directory and socket: %v", err)
	}
	// A compatible foreground process needs neither a manager nor an executable.
	control := NewController(p, testBuild, "/missing")
	reused, err := control.Ensure(ctx)
	if err != nil || reused.ID != instance.ID {
		t.Fatalf("reuse: %+v, %v", reused, err)
	}
	err = Serve(ctx, Paths{DataDir: p.DataDir, RuntimeDir: p.RuntimeDir + "2"}, testBuild, false, testProduct)
	if !errors.Is(err, ErrInUse) {
		t.Fatalf("second service with same data: %v", err)
	}
	client := HTTPClient(p)
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Origin+"/product", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || string(body) != "product" {
		t.Fatalf("product response: %q, %v", body, err)
	}
	stop()
	for {
		_, err := os.Lstat(p.Socket())
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err := pause(ctx); err != nil {
			t.Fatal("socket survived cancellation")
		}
	}
}

func TestForeignPathsArePreserved(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"symlink directory", "public directory", "file", "symlink", "active socket", "hardlink lock"} {
		t.Run(kind, func(t *testing.T) {
			p := fixture(t)
			foreign := filepath.Join(filepath.Dir(p.RuntimeDir), "foreign")
			if err := os.WriteFile(foreign, []byte("untouched"), 0o600); err != nil {
				t.Fatal(err)
			}
			if kind != "symlink directory" {
				if err := os.Mkdir(p.RuntimeDir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			path := p.Socket()
			var err error
			switch kind {
			case "symlink directory":
				path = p.RuntimeDir
				err = os.Symlink(filepath.Dir(foreign), path)
			case "public directory":
				path = p.RuntimeDir
				err = os.Chmod(path, 0o755)
			case "file":
				err = os.WriteFile(path, []byte("untouched"), 0o600)
			case "symlink":
				err = os.Symlink(foreign, path)
			case "active socket":
				listener, listenErr := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
				if listenErr != nil {
					t.Fatal(listenErr)
				}
				defer listener.Close()
				err = os.Chmod(path, 0o600)
			case "hardlink lock":
				path = filepath.Join(p.RuntimeDir, "socket.lock")
				err = os.Link(foreign, path)
			}
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := Serve(t.Context(), p, testBuild, false, testProduct); err == nil {
				t.Fatal("service accepted a foreign path")
			}
			after, err := os.Lstat(path)
			got, readErr := os.ReadFile(foreign)
			if err != nil || !os.SameFile(before, after) || readErr != nil || string(got) != "untouched" {
				t.Fatalf("foreign path changed: %v, %q, %v", err, got, readErr)
			}
		})
	}
}

func TestStaleSocketRecoveryAndEarlyCancellation(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	if err := os.Mkdir(p.RuntimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: p.Socket(), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	if err := os.Chmod(p.Socket(), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = listener.Close()
	wait, cancelWait := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancelWait()
	// Other parallel tests fork subprocesses. A fork can retain the listening
	// FD until exec closes it. Wait for the fixture to become genuinely stale.
	for {
		var dial net.Dialer
		conn, err := dial.DialContext(wait, "unix", p.Socket())
		if conn == nil {
			if err == nil || wait.Err() != nil {
				t.Fatalf("stale fixture did not stop listening: %v", err)
			}
			break
		}
		_ = conn.Close()
		if err := pause(wait); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	closed := false
	err = Serve(ctx, p, testBuild, false, func(ctx context.Context, _ Paths) (http.Handler, func(), error) {
		cancel()
		return nil, func() { closed = true }, ctx.Err()
	})
	if !errors.Is(err, context.Canceled) || !closed {
		t.Fatalf("cancelled startup: cleanup=%t, %v", closed, err)
	}
	if _, err := os.Lstat(p.Socket()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("startup left a socket: %v", err)
	}
	foreground(t, p, testBuild)
	ready, cancelReady := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelReady()
	waitInstance(t, ready, p)
}

func TestRejectsOldAndUnresponsiveProcess(t *testing.T) {
	t.Parallel()
	t.Run("old protocol", func(t *testing.T) {
		p := fixture(t)
		old := testBuild
		old.Protocol++
		foreground(t, p, old)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		for {
			_, err := probe(ctx, p, old)
			if err == nil {
				break
			}
			if !errors.Is(err, errOffline) || pause(ctx) != nil {
				t.Fatal(err)
			}
		}
		if _, err := NewController(p, testBuild, "/missing").Ensure(ctx); !errors.Is(err, ErrIncompatible) {
			t.Fatalf("old protocol: %v", err)
		}
	})
	t.Run("hung listener", func(t *testing.T) {
		p := fixture(t)
		if err := os.Mkdir(p.RuntimeDir, 0o700); err != nil {
			t.Fatal(err)
		}
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: p.Socket(), Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		if err := os.Chmod(p.Socket(), 0o600); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = NewController(p, testBuild, "/missing").Ensure(t.Context())
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
			t.Fatalf("unresponsive probe: %v", err)
		}
		if _, err := socketInfo(p.Socket()); err != nil {
			t.Fatalf("hung socket was removed: %v", err)
		}
	})
}

type testManager struct {
	mu            sync.Mutex
	p             Paths
	open          OpenProduct
	starts        int
	stops         int
	reloads       int
	stopChild     context.CancelFunc
	done          chan struct{}
	failed        bool
	inspectErr    error
	inspectResult *managedState
}

func (m *testManager) reload(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reloads++
	return nil
}

func (m *testManager) inspect(context.Context) (managedState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inspectErr != nil {
		return managedState{}, m.inspectErr
	}
	if m.inspectResult != nil {
		return *m.inspectResult, nil
	}
	if _, err := os.Stat(m.p.Definition); errors.Is(err, fs.ErrNotExist) {
		return managedState{}, nil
	}
	state := managedState{loaded: true, path: m.p.Definition, failed: m.failed}
	if m.stopChild != nil && !m.failed {
		state.active, state.pid = true, os.Getpid()
	}
	return state, nil
}

func (m *testManager) start(context.Context, managedState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.starts++
	m.failed = false
	ctx, cancel := context.WithCancel(context.Background())
	m.stopChild = cancel
	m.done = make(chan struct{})
	go func(done chan struct{}) {
		defer close(done)
		if err := Serve(ctx, m.p, testBuild, true, m.open); err != nil && !errors.Is(err, context.Canceled) {
			if f, logErr := m.p.OpenLog(); logErr == nil {
				_, _ = f.WriteString(err.Error())
				_ = f.Close()
			}
			m.mu.Lock()
			m.failed = true
			m.mu.Unlock()
		}
	}(m.done)
	return nil
}

func (m *testManager) stop(ctx context.Context) error {
	m.mu.Lock()
	m.stops++
	cancel, done := m.stopChild, m.done
	m.mu.Unlock()
	if cancel != nil {
		cancel()
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	m.mu.Lock()
	m.stopChild = nil
	m.mu.Unlock()
	return nil
}

func fakeController(t *testing.T, open OpenProduct) (*Controller, *testManager) {
	t.Helper()
	p := fixture(t)
	exe := filepath.Join(filepath.Dir(p.DataDir), "arto")
	response, err := json.Marshal(testBuild)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nprintf '%s\\n' '"+string(response)+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := &testManager{p: p, open: open}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.stop(ctx)
	})
	return &Controller{paths: p, build: testBuild, exe: exe, mgr: m, goos: "linux"}, m
}

func TestConcurrentManagedStartAndExplicitRestart(t *testing.T) {
	t.Parallel()
	c, m := fakeController(t, testProduct)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	const clients = 8
	ids := make(chan string, clients)
	var callers sync.WaitGroup
	for range clients {
		callers.Go(func() {
			instance, err := c.Ensure(ctx)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- instance.ID
		})
	}
	callers.Wait()
	close(ids)
	var first string
	for id := range ids {
		if first == "" {
			first = id
		} else if id != first {
			t.Fatalf("concurrent clients got two instances: %s and %s", first, id)
		}
	}
	if m.starts != 1 {
		t.Fatalf("started %d processes", m.starts)
	}
	instance, err := c.Restart(ctx)
	if err != nil || instance.ID == first {
		t.Fatalf("restart: %+v, %v", instance, err)
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if got := c.Status(ctx); got.State != "stopped" {
		t.Fatalf("status after stop: %+v", got)
	}
	alias := c.exe + "-symlink"
	if err := os.Symlink(c.exe, alias); err != nil {
		t.Fatal(err)
	}
	fromDesktop := *c
	fromDesktop.exe = alias
	if _, err := fromDesktop.Ensure(ctx); err != nil {
		t.Fatalf("start the same installation via an executable alias: %v", err)
	}
	def, err := readDefinition(m.p)
	if err != nil || def.executable != c.exe {
		t.Fatalf("start through alias changed the registered executable: %+v, %v", def, err)
	}
	if err := c.Uninstall(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.p.DataDir); err != nil {
		t.Fatalf("uninstall removed the data directory: %v", err)
	}
}

func TestManagedStartFailureAndCancellation(t *testing.T) {
	t.Parallel()
	t.Run("actionable error", func(t *testing.T) {
		c, m := fakeController(t, func(context.Context, Paths) (http.Handler, func(), error) {
			return nil, nil, errors.New("fixture initialization failed: restore the local database")
		})
		_, err := c.Ensure(t.Context())
		if err == nil || !strings.Contains(err.Error(), "restore the local database") || m.stops != 1 {
			t.Fatalf("failure result: %v (stop calls %d)", err, m.stops)
		}
	})
	t.Run("cancel a new managed process", func(t *testing.T) {
		entered := make(chan struct{})
		c, m := fakeController(t, func(ctx context.Context, _ Paths) (http.Handler, func(), error) {
			close(entered)
			<-ctx.Done()
			return nil, nil, ctx.Err()
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			select {
			case <-entered:
				cancel()
			case <-ctx.Done():
			}
		}()
		_, err := c.Ensure(ctx)
		if !errors.Is(err, context.Canceled) || m.stops != 1 || m.stopChild != nil {
			t.Fatalf("cancelled start: %v (stop calls %d)", err, m.stops)
		}
	})
}
