package desktopnotify

import (
	"bufio"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestLinuxNotificationProtocol(t *testing.T) {
	if _, err := exec.LookPath("gio"); err != nil {
		t.Skip("gio is required to launch the test desktop entry")
	}
	address, disconnect := linuxTestSessionBus(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XDG_ACTIVATION_TOKEN", "stale-token")
	t.Setenv("DESKTOP_STARTUP_ID", "stale-token")

	dir := t.TempDir()
	install := Installation{Identity: "arto-dev", Name: "Arto Dev", AppID: "io.github.flexdinesh.arto-dev.desktop"}
	install.Launcher = filepath.Join(dir, install.AppID)
	install.Executable = filepath.Join(dir, "arto-dev-desktop")
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	launches := filepath.Join(dir, "launches")
	t.Setenv("ARTO_TEST_LAUNCHES", launches)
	write(install.Executable, `#!/bin/sh
printf '%s|%s|%s|%s|%s\n' "$1" "$DISPLAY" "$WAYLAND_DISPLAY" "$XDG_ACTIVATION_TOKEN" "$DESKTOP_STARTUP_ID" >> "$ARTO_TEST_LAUNCHES"
`, 0o700)
	write(install.Launcher, fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Arto Dev\nExec=%q %%u\n", install.Executable), 0o600)

	ctx := t.Context()
	backend := NewPlatform(install)
	t.Cleanup(backend.Close)
	if got, err := backend.Permission(ctx); err != nil || got != Unavailable {
		t.Fatalf("without daemon, permission = %q, %v", got, err)
	}
	first := linuxTestNotificationDaemon(t, address)
	first.claim(t)
	first.denied.Store(true)
	if got, err := backend.Request(ctx); err != nil || got != Denied {
		t.Fatalf("access denied, permission = %q, %v", got, err)
	}
	first.denied.Store(false)
	if got, err := backend.Permission(ctx); err != nil || got != ManagedByDesktop {
		t.Fatalf("live daemon, permission = %q, %v", got, err)
	}
	if err := backend.Show(ctx, Notice{ArtifactID: "invalid/id", Title: "Invalid"}); err == nil {
		t.Fatal("invalid artifact ID was accepted")
	}

	manager := linuxTestConnect(t, address)
	if _, err := manager.RequestName("org.freedesktop.systemd1", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	properties := map[string]any{"Get": func(iface, property string) (dbus.Variant, *dbus.Error) {
		if iface != "org.freedesktop.systemd1.Manager" || property != "Environment" {
			return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unexpected property %s.%s", iface, property))
		}
		return dbus.MakeVariant([]string{"DISPLAY=:73", "WAYLAND_DISPLAY=wayland-fixture"}), nil
	}}
	if err := manager.ExportMethodTable(properties, "/org/freedesktop/systemd1", linuxBusDaemon+".Properties"); err != nil {
		t.Fatal(err)
	}

	show := func(daemon *linuxTestDaemon, id string) linuxTestDelivery {
		t.Helper()
		if err := backend.Show(ctx, Notice{ArtifactID: id, Title: "Published <artifact>"}); err != nil {
			t.Fatal(err)
		}
		delivery := linuxTestReceive(t, daemon.shown)
		if delivery.app != "Arto Dev" || delivery.replaces != 0 || delivery.summary != "Published <artifact>" ||
			delivery.hint != "io.github.flexdinesh.arto-dev" || delivery.id == 0 {
			t.Fatalf("unexpected delivery: %+v", delivery)
		}
		return delivery
	}
	first.passive.Store(true)
	if got, err := backend.Permission(ctx); err != nil || got != Unavailable {
		t.Fatalf("daemon without actions, permission = %q, %v", got, err)
	}
	if err := backend.Show(ctx, Notice{ArtifactID: "passive", Title: "No actions"}); err == nil {
		t.Fatal("sent a notification without a click action")
	}
	first.passive.Store(false)
	clicked := show(first, "clicked234")
	if want := []string{"default", "Open artifact", "open", "Open artifact"}; !slices.Equal(clicked.actions, want) {
		t.Fatalf("notification actions = %v, want %v", clicked.actions, want)
	}
	dismissed := show(first, "dismissed")
	if _, err := os.Stat(launches); !os.IsNotExist(err) {
		t.Fatalf("launcher ran before click: %v", err)
	}

	// A unicast signal from another client bypasses the bus match rule.
	linuxTestSignal(t, manager, clicked, "ActionInvoked", "default")
	linuxTestSignal(t, first.conn, dismissed, "NotificationClosed", uint32(2))
	linuxTestSignal(t, first.conn, dismissed, "ActionInvoked", "open")
	linuxTestSignal(t, first.conn, clicked, "ActionInvoked", "unknown")
	linuxTestSignal(t, first.conn, clicked, "ActivationToken", "fixture-token")
	linuxTestSignal(t, first.conn, clicked, "ActionInvoked", "default")
	linuxTestSignal(t, first.conn, clicked, "ActionInvoked", "open")
	linuxTestLaunches(t, launches, "arto-dev://artifact/clicked234|:73|wayland-fixture|fixture-token|fixture-token\n")
	if err := backend.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if closed := linuxTestReceive(t, first.closed); closed != clicked.id {
		t.Fatalf("closed ID = %d, want %d", closed, clicked.id)
	}
	select {
	case id := <-first.closed:
		t.Fatalf("closed dismissed ID %d", id)
	default:
	}

	old := show(first, "oldowner")
	if _, err := first.conn.ReleaseName(linuxNotifications); err != nil {
		t.Fatal(err)
	}
	second := linuxTestNotificationDaemon(t, address)
	second.next.Store(old.id - 1) // A restarted daemon may reuse an earlier ID.
	second.claim(t)
	current := show(second, "newowner")
	linuxTestSignal(t, first.conn, old, "ActivationToken", "wrong-owner")
	linuxTestSignal(t, first.conn, old, "ActionInvoked", "default")
	linuxTestSignal(t, second.conn, current, "ActionInvoked", "open")
	wantLaunches := "arto-dev://artifact/clicked234|:73|wayland-fixture|fixture-token|fixture-token\n" +
		"arto-dev://artifact/newowner|:73|wayland-fixture||\n"
	linuxTestLaunches(t, launches, wantLaunches)

	platform := backend.(*linuxBackend)
	platform.mu.Lock()
	outgoingBus := platform.bus
	platform.mu.Unlock()
	disconnect()
	linuxTestReceive(t, outgoingBus.done)
	address, _ = linuxTestSessionBus(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	reconnected := linuxTestNotificationDaemon(t, address)
	reconnected.claim(t)
	newDelivery := show(reconnected, "afterdisconnect")
	linuxTestSignal(t, reconnected.conn, newDelivery, "ActionInvoked", "default")
	linuxTestLaunches(t, launches, wantLaunches+"arto-dev://artifact/afterdisconnect||||\n")
	backend.Close()
	if id := linuxTestReceive(t, reconnected.closed); id != newDelivery.id {
		t.Fatalf("shutdown closed ID %d, want %d", id, newDelivery.id)
	}
	if got, err := backend.Permission(ctx); err != nil || got != Unavailable {
		t.Fatalf("after close, permission = %q, %v", got, err)
	}
}

type linuxTestDelivery struct {
	sender, app, summary string
	hint                 any
	id, replaces         uint32
	actions              []string
}

type linuxTestDaemon struct {
	conn    *dbus.Conn
	next    atomic.Uint32
	denied  atomic.Bool
	passive atomic.Bool
	shown   chan linuxTestDelivery
	closed  chan uint32
}

func linuxTestSessionBus(t *testing.T) (string, func()) {
	t.Helper()
	tool, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon is required for the isolated session bus")
	}
	ctx, cancel := context.WithCancel(t.Context())
	config := filepath.Join(t.TempDir(), "bus.conf")
	body := `<busconfig>
<type>session</type>
<listen>unix:abstract=arto-notify-` + rand.Text() + `</listen>
<auth>EXTERNAL</auth>
<policy context="default">
  <allow send_destination="*"/>
  <allow receive_sender="*"/>
  <allow own="*"/>
</policy>
</busconfig>`
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, tool, "--config-file="+config, "--nofork", "--print-address=1")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() {
		cancel()
		_ = cmd.Wait()
	})
	t.Cleanup(stop)
	address := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		address <- strings.TrimSpace(line)
	}()
	if got := linuxTestReceive(t, address); got != "" {
		return got, stop
	}
	t.Fatal("session bus did not print its address")
	return "", nil
}

func linuxTestConnect(t *testing.T, address string) *dbus.Conn {
	t.Helper()
	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func linuxTestNotificationDaemon(t *testing.T, address string) *linuxTestDaemon {
	t.Helper()
	d := &linuxTestDaemon{conn: linuxTestConnect(t, address), shown: make(chan linuxTestDelivery, 8), closed: make(chan uint32, 8)}
	if err := d.conn.Export(d, linuxNotifyPath, linuxNotifications); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *linuxTestDaemon) claim(t *testing.T) {
	t.Helper()
	if result, err := d.conn.RequestName(linuxNotifications, dbus.NameFlagDoNotQueue); err != nil || result != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("claim notification service: %v, %v", result, err)
	}
}

func (d *linuxTestDaemon) GetCapabilities() ([]string, *dbus.Error) {
	if d.denied.Load() {
		return nil, dbus.NewError(linuxBusDaemon+".Error.AccessDenied", nil)
	}
	if d.passive.Load() {
		return []string{}, nil
	}
	return []string{"actions"}, nil
}

func (d *linuxTestDaemon) Notify(sender dbus.Sender, app string, replaces uint32, _ string, summary, _ string, actions []string, hints map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	id := d.next.Add(1)
	d.shown <- linuxTestDelivery{sender: string(sender), id: id, app: app, replaces: replaces, summary: summary, actions: actions, hint: hints["desktop-entry"].Value()}
	return id, nil
}

func (d *linuxTestDaemon) CloseNotification(id uint32) *dbus.Error {
	d.closed <- id
	return nil
}

func linuxTestSignal(t *testing.T, conn *dbus.Conn, n linuxTestDelivery, member string, value any) {
	t.Helper()
	body := []any{n.id, value}
	msg := &dbus.Message{Type: dbus.TypeSignal, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldDestination: dbus.MakeVariant(n.sender),
		dbus.FieldPath:        dbus.MakeVariant(dbus.ObjectPath(linuxNotifyPath)),
		dbus.FieldInterface:   dbus.MakeVariant(linuxNotifications),
		dbus.FieldMember:      dbus.MakeVariant(member),
		dbus.FieldSignature:   dbus.MakeVariant(dbus.SignatureOf(body...)),
	}, Body: body}
	if err := conn.Send(msg, nil).Err; err != nil {
		t.Fatal(err)
	}
	// The bus processes requests from a connection in send order.
	if err := conn.BusObject().Call(linuxBusDaemon+".GetId", 0).Err; err != nil {
		t.Fatal(err)
	}
}

func linuxTestReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Linux notification fixture")
		var zero T
		return zero
	}
}

func linuxTestLaunches(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := os.ReadFile(path)
		if string(got) == want {
			return
		}
		if err != nil && !os.IsNotExist(err) || !strings.HasPrefix(want, string(got)) || time.Now().After(deadline) {
			t.Fatalf("launches = %q (%v), want %q", got, err, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
