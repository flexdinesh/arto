package localservice

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemdUnavailableRecognizesMissingManager(t *testing.T) {
	t.Parallel()
	for _, output := range []string{
		"Failed to connect to user scope bus via local transport: No such file or directory",
		"Failed to get properties: Process org.freedesktop.systemd1 exited with status 1",
		"Failed to get properties: The name org.freedesktop.systemd1 was not provided by any .service files",
	} {
		if !systemdUnavailable(output) {
			t.Errorf("missing manager reported as a service error: %s", output)
		}
	}
	if systemdUnavailable("Failed to get properties: Access denied") {
		t.Fatal("permission denial misclassified as an unavailable manager")
	}
}

func TestMaintenanceQuiescesAndRestartsOwnedService(t *testing.T) {
	t.Parallel()
	c, mgr := fakeController(t, testProduct)
	before, err := c.Ensure(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var after Instance
	err = c.Maintain(t.Context(), func(m *Maintenance) error {
		if !m.WasRunning() || !m.ManagerAvailable() || mgr.stops != 0 {
			t.Fatal("preflight stopped the service or lost its running state")
		}
		if _, err := lock(c.paths.Definition + ".lock"); !errors.Is(err, ErrInUse) {
			t.Fatalf("definition lock: %v", err)
		}
		if err := m.Stop(); err != nil {
			return err
		}
		if _, err := lock(m.lockPath()); !errors.Is(err, ErrInUse) || !m.DataLocked() {
			t.Fatalf("data lock: %v", err)
		}
		if err := m.Register(); err != nil {
			return err
		}
		if mgr.starts != 1 || mgr.reloads != 2 {
			t.Fatalf("registration side effects: starts=%d reloads=%d", mgr.starts, mgr.reloads)
		}
		after, err = m.Start()
		return err
	})
	if err != nil || !after.Managed || before.ID == after.ID || mgr.stops != 1 {
		t.Fatalf("maintenance restart: before=%+v after=%+v stops=%d err=%v", before, after, mgr.stops, err)
	}
}

func TestMaintenanceFailedStartRecoversDataLock(t *testing.T) {
	t.Parallel()
	canStart := false
	c, mgr := fakeController(t, func(ctx context.Context, paths Paths) (http.Handler, func(), error) {
		if !canStart {
			return nil, nil, errors.New("cannot start this version")
		}
		return testProduct(ctx, paths)
	})
	err := c.Maintain(t.Context(), func(m *Maintenance) error {
		if err := m.Stop(); err != nil {
			return err
		}
		if err := m.Register(); err != nil {
			return err
		}
		_, err := m.Start()
		if err == nil || !strings.Contains(err.Error(), "cannot start this version") || !m.DataLocked() {
			t.Fatalf("failed start: data locked=%t, err=%v", m.DataLocked(), err)
		}
		if _, err := lock(m.lockPath()); !errors.Is(err, ErrInUse) {
			t.Fatalf("startup failure released the data lock: %v", err)
		}
		canStart = true
		_, err = m.Start()
		return err
	})
	if err != nil || mgr.starts != 2 || mgr.stops != 1 {
		t.Fatalf("rollback launch: starts=%d stops=%d err=%v", mgr.starts, mgr.stops, err)
	}
}

func TestMaintenanceWithoutManager(t *testing.T) {
	t.Parallel()
	c, mgr := fakeController(t, testProduct)
	mgr.inspectErr = errManagerUnavailable
	err := c.Maintain(t.Context(), func(m *Maintenance) error {
		if m.WasRunning() || m.ManagerAvailable() {
			t.Fatal("unexpected manager state")
		}
		if err := m.Stop(); err != nil {
			return err
		}
		if !m.DataLocked() {
			t.Fatal("stopped service did not secure the data lock")
		}
		if err := m.Register(); err != nil {
			return err
		}
		got, err := os.ReadFile(c.paths.Definition)
		want := renderDefinition(c.goos, c.build.Identity, c.exe, c.paths)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("registered definition: %q, %v", got, err)
		}
		if _, err := m.Start(); !errors.Is(err, errManagerUnavailable) || !m.DataLocked() {
			t.Fatalf("offline start: data locked=%t, err=%v", m.DataLocked(), err)
		}
		return m.Remove()
	})
	if err != nil || mgr.starts != 0 || mgr.stops != 0 || mgr.reloads != 0 {
		t.Fatalf("offline maintenance: starts=%d stops=%d reloads=%d err=%v", mgr.starts, mgr.stops, mgr.reloads, err)
	}
	if _, err := os.Stat(c.paths.Definition); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("offline removal: %v", err)
	}
}

func TestMaintenanceRefusesForegroundBeforeReadiness(t *testing.T) {
	t.Parallel()
	c, mgr := fakeController(t, testProduct)
	mgr.inspectErr = errManagerUnavailable
	if err := directory(c.paths.DataDir, true, true); err != nil {
		t.Fatal(err)
	}
	held, err := lock(filepath.Join(c.paths.DataDir, "data.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	err = c.Maintain(t.Context(), func(m *Maintenance) error {
		t.Fatal("callback ran while an unverified process held the data lock")
		return nil
	})
	if !errors.Is(err, ErrInUse) || mgr.stops != 0 {
		t.Fatalf("foreground startup: stops=%d err=%v", mgr.stops, err)
	}
}

func TestMaintenanceRefusesForeignDefinitions(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"altered content", "foreign executable", "different binding", "shadow", "override", "stale running unit", "different launchd arguments", "inspection failure"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c, mgr := fakeController(t, testProduct)
			state := managedState{loaded: true, active: true, path: c.paths.Definition}
			mgr.inspectResult = &state
			content := renderDefinition(c.goos, c.build.Identity, c.exe, c.paths)
			switch kind {
			case "altered content":
				content = append(content, []byte("ExecStop=/bin/false\n")...)
			case "foreign executable":
				content = renderDefinition(c.goos, c.build.Identity, c.exe+"-foreign", c.paths)
			case "different binding":
				paths := c.paths
				paths.DataDir += "-foreign"
				content = renderDefinition(c.goos, c.build.Identity, c.exe, paths)
			case "shadow":
				state.path += "-shadow"
			case "override":
				state.overrides = "override.conf"
			case "stale running unit":
				state.reload = true
			case "different launchd arguments":
				c.goos = "darwin"
				content = renderDefinition(c.goos, c.build.Identity, c.exe, c.paths)
				state.program = c.exe
				state.args = managerArgs(c.exe, c.paths)
				state.args[len(state.args)-1] += "-foreign"
			case "inspection failure":
				mgr.inspectErr = errors.New("inspection failed")
			}
			if err := writeDefinition(c.paths.Definition, content); err != nil {
				t.Fatal(err)
			}
			err := c.Maintain(t.Context(), func(m *Maintenance) error {
				t.Fatal("callback ran with unverified service ownership")
				return nil
			})
			after, readErr := os.ReadFile(c.paths.Definition)
			if err == nil || mgr.stops != 0 || readErr != nil || !bytes.Equal(after, content) {
				t.Fatalf("foreign service touched: stops=%d err=%v read=%v", mgr.stops, err, readErr)
			}
		})
	}
}

func TestMaintenancePreservesOwnedCLILink(t *testing.T) {
	t.Parallel()
	c, mgr := fakeController(t, testProduct)
	link := c.exe + "-link"
	if err := os.Symlink(filepath.Base(c.exe), link); err != nil {
		t.Fatal(err)
	}
	content := renderDefinition(c.goos, c.build.Identity, link, c.paths)
	if err := writeDefinition(c.paths.Definition, content); err != nil {
		t.Fatal(err)
	}
	err := c.Maintain(t.Context(), func(m *Maintenance) error {
		if err := m.Stop(); err != nil {
			return err
		}
		return m.Register()
	})
	after, readErr := os.ReadFile(c.paths.Definition)
	if err != nil || readErr != nil || !bytes.Equal(after, content) || mgr.stops != 0 {
		t.Fatalf("equivalent link: stops=%d err=%v read=%v", mgr.stops, err, readErr)
	}
}
