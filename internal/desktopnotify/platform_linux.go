package desktopnotify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	linuxNotifications = "org.freedesktop.Notifications"
	linuxNotifyPath    = "/org/freedesktop/Notifications"
	linuxBusDaemon     = "org.freedesktop.DBus"
	linuxBusPath       = "/org/freedesktop/DBus"
	linuxCallTimeout   = 2 * time.Second
)

var errLinuxActionsUnavailable = errors.New("notification daemon does not support actions")

type linuxBackend struct {
	install Installation

	mu     sync.Mutex
	bus    *linuxBus
	closed bool
}

type linuxBus struct {
	conn    *dbus.Conn
	address string
	done    chan struct{}

	// The backend mutex protects the current owner's notification IDs.
	owner   string
	notices map[uint32]linuxNotice
	denied  bool
}

type linuxNotice struct {
	artifactID string
	token      string
	ownerSince dbus.Sequence
}

func NewPlatform(install Installation) Backend {
	return &linuxBackend{install: install}
}

func (b *linuxBackend) installed() bool {
	_, launcherToolErr := exec.LookPath("gio")
	return launcherToolErr == nil && (b.install.Identity == "arto" || b.install.Identity == "arto-dev") &&
		b.install.AppID == "io.github.flexdinesh."+b.install.Identity+".desktop" &&
		filepath.IsAbs(b.install.Launcher) && filepath.Base(b.install.Launcher) == b.install.AppID
}

func linuxSessionAddress() string {
	if address := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); address != "" && address != "autolaunch:" {
		return address
	}
	return "unix:path=/run/user/" + strconv.Itoa(os.Geteuid()) + "/bus"
}

func (b *linuxBackend) connect(ctx context.Context) (*linuxBus, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.bus != nil && b.bus.conn.Connected() {
		return b.bus, nil
	}
	address := linuxSessionAddress()
	conn, err := dbus.Dial(address, dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	signals := make(chan *dbus.Signal)
	conn.Signal(signals)
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchSender(linuxBusDaemon),
		dbus.WithMatchObjectPath(linuxBusPath), dbus.WithMatchInterface(linuxBusDaemon),
		dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, linuxNotifications)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchSender(linuxNotifications),
		dbus.WithMatchObjectPath(linuxNotifyPath), dbus.WithMatchInterface(linuxNotifications)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	s := &linuxBus{conn: conn, address: address, done: make(chan struct{}), notices: make(map[uint32]linuxNotice)}
	b.bus = s
	go b.watch(s, signals)
	return s, nil
}

func (s *linuxBus) lookupOwner(ctx context.Context) (string, dbus.Sequence, error) {
	var owner string
	call := s.conn.BusObject().CallWithContext(ctx, linuxBusDaemon+".GetNameOwner", 0, linuxNotifications)
	err := call.Store(&owner)
	if err == nil && !strings.HasPrefix(owner, ":") {
		err = errors.New("notification daemon did not have a unique bus name")
	}
	return owner, call.ResponseSequence, err
}

func (s *linuxBus) checkActions(ctx context.Context) (dbus.Sequence, error) {
	owner, seq, err := s.lookupOwner(ctx)
	if linuxDBusError(err, linuxBusDaemon+".Error.NameHasNoOwner") {
		// Some desktops start their notification daemon on first use.
		err = s.conn.BusObject().CallWithContext(ctx, linuxBusDaemon+".StartServiceByName", 0, linuxNotifications, uint32(0)).Err
		if err == nil {
			owner, seq, err = s.lookupOwner(ctx)
		}
	}
	if owner != s.owner {
		s.owner = owner
		s.denied = false
		clear(s.notices)
	}
	if err != nil {
		return seq, err
	}
	var caps []string
	err = s.conn.Object(owner, linuxNotifyPath).CallWithContext(ctx, linuxNotifications+".GetCapabilities", 0).Store(&caps)
	if err == nil && !slices.Contains(caps, "actions") {
		err = errLinuxActionsUnavailable
	}
	return seq, err
}

func linuxDBusError(err error, name string) bool {
	var dbusErr dbus.Error
	return errors.As(err, &dbusErr) && dbusErr.Name == name
}

func (b *linuxBackend) Permission(ctx context.Context) (Permission, error) {
	return b.permission(ctx, false)
}

func (b *linuxBackend) permission(ctx context.Context, retry bool) (Permission, error) {
	ctx, cancel := context.WithTimeout(ctx, linuxCallTimeout)
	defer cancel()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || !b.installed() {
		return Unavailable, nil
	}
	s, err := b.connect(ctx)
	if err == nil {
		_, err = s.checkActions(ctx)
		if retry && err == nil {
			s.denied = false
		}
	}
	switch {
	case err == nil && s.denied:
		return Denied, nil
	case err == nil:
		return ManagedByDesktop, nil
	case linuxDBusError(err, linuxBusDaemon+".Error.AccessDenied"):
		return Denied, nil
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, dbus.ErrClosed),
		errors.Is(err, errLinuxActionsUnavailable),
		linuxDBusError(err, linuxBusDaemon+".Error.ServiceUnknown"), linuxDBusError(err, linuxBusDaemon+".Error.NameHasNoOwner"):
		return Unavailable, nil
	default:
		return Unavailable, fmt.Errorf("check Linux desktop notifications: %w", err)
	}
}

func (b *linuxBackend) Request(ctx context.Context) (Permission, error) {
	return b.permission(ctx, true)
}

func (b *linuxBackend) Show(ctx context.Context, notice Notice) error {
	if !validArtifactID(notice.ArtifactID) {
		return errors.New("invalid artifact ID for Linux desktop notification")
	}
	ctx, cancel := context.WithTimeout(ctx, linuxCallTimeout)
	defer cancel()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || !b.installed() {
		return errors.New("desktop notifications unavailable")
	}
	s, err := b.connect(ctx)
	if err != nil {
		return fmt.Errorf("connect to Linux notification bus: %w", err)
	}
	ownerSince, err := s.checkActions(ctx)
	if err != nil {
		return fmt.Errorf("check Linux notification capabilities: %w", err)
	}
	entry := strings.TrimSuffix(b.install.AppID, ".desktop")
	hints := map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant(entry)}
	actions := []string{"default", "Open artifact", "open", "Open artifact"}
	title := strings.ReplaceAll(strings.ToValidUTF8(notice.Title, "�"), "\x00", "�")
	var id uint32
	err = s.conn.Object(s.owner, linuxNotifyPath).CallWithContext(ctx, linuxNotifications+".Notify", 0,
		b.install.Name, uint32(0), "", title, "Artifact published", actions, hints, int32(-1)).Store(&id)
	if err != nil {
		s.denied = linuxDBusError(err, linuxBusDaemon+".Error.AccessDenied")
		return fmt.Errorf("send Linux desktop notification: %w", err)
	}
	if id == 0 {
		return errors.New("notification daemon returned a zero ID")
	}
	s.notices[id] = linuxNotice{artifactID: notice.ArtifactID, ownerSince: ownerSince}
	return nil
}

func (b *linuxBackend) Clear(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, linuxCallTimeout)
	defer cancel()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.clear(ctx)
}

func (b *linuxBackend) clear(ctx context.Context) error {
	s := b.bus
	if s == nil || !s.conn.Connected() || len(s.notices) == 0 {
		return nil
	}
	for id, notice := range s.notices {
		notice.artifactID, notice.token = "", ""
		s.notices[id] = notice
	}
	owner, _, err := s.lookupOwner(ctx)
	if linuxDBusError(err, linuxBusDaemon+".Error.NameHasNoOwner") || err == nil && owner != s.owner {
		clear(s.notices)
		return nil
	}
	if err != nil {
		return fmt.Errorf("find Linux notification daemon: %w", err)
	}
	var result error
	for id := range s.notices {
		err := s.conn.Object(owner, linuxNotifyPath).CallWithContext(ctx, linuxNotifications+".CloseNotification", 0, id).Err
		var dbusErr dbus.Error
		// The spec uses an empty error reply for an already closed notification.
		if err == nil || errors.As(err, &dbusErr) && len(dbusErr.Body) == 0 && dbusErr.Name != linuxBusDaemon+".Error.AccessDenied" {
			delete(s.notices, id)
		} else {
			result = errors.Join(result, fmt.Errorf("close Linux desktop notification %d: %w", id, err))
		}
		if ctx.Err() != nil {
			break
		}
	}
	return result
}

func (b *linuxBackend) Close() {
	b.mu.Lock()
	s := b.bus
	if !b.closed {
		b.closed = true
		if s != nil {
			ctx, cancel := context.WithTimeout(context.Background(), linuxCallTimeout)
			_ = b.clear(ctx)
			cancel()
			_ = s.conn.Close()
		}
	}
	b.mu.Unlock()
	if s != nil {
		<-s.done
	}
}

func (b *linuxBackend) watch(s *linuxBus, signals <-chan *dbus.Signal) {
	defer close(s.done)
	for signal := range signals {
		b.mu.Lock()
		if !b.closed && b.bus == s && s.conn.Connected() {
			if action := s.handleSignal(signal); action.artifactID != "" {
				b.launch(s, signal.Sender, action)
			}
		}
		b.mu.Unlock()
	}
	b.mu.Lock()
	clear(s.notices)
	b.mu.Unlock()
}

func (s *linuxBus) handleSignal(signal *dbus.Signal) linuxNotice {
	if signal.Sender == linuxBusDaemon && signal.Path == linuxBusPath && signal.Name == linuxBusDaemon+".NameOwnerChanged" {
		var name, oldOwner, newOwner string
		if dbus.Store(signal.Body, &name, &oldOwner, &newOwner) == nil && name == linuxNotifications && oldOwner == s.owner {
			for id, notice := range s.notices {
				if notice.ownerSince < signal.Sequence {
					delete(s.notices, id)
				}
			}
		}
		return linuxNotice{}
	}
	if signal.Sender != s.owner || signal.Path != linuxNotifyPath || len(signal.Body) != 2 {
		return linuxNotice{}
	}
	id, ok := signal.Body[0].(uint32)
	notice, exists := s.notices[id]
	if !ok || !exists || notice.ownerSince >= signal.Sequence {
		return linuxNotice{}
	}
	switch signal.Name {
	case linuxNotifications + ".NotificationClosed":
		if _, ok := signal.Body[1].(uint32); ok {
			delete(s.notices, id)
		}
	case linuxNotifications + ".ActivationToken":
		if token, ok := signal.Body[1].(string); ok && notice.artifactID != "" {
			notice.token = token
			s.notices[id] = notice
		}
	case linuxNotifications + ".ActionInvoked":
		if key, ok := signal.Body[1].(string); ok && (key == "default" || key == "open") {
			s.notices[id] = linuxNotice{ownerSince: notice.ownerSince}
			return notice
		}
	}
	return linuxNotice{}
}

func (b *linuxBackend) launch(s *linuxBus, sender string, notice linuxNotice) {
	ctx, cancel := context.WithTimeout(s.conn.Context(), linuxCallTimeout)
	defer cancel()
	uri := b.install.Identity + "://artifact/" + notice.artifactID
	cmd := exec.CommandContext(ctx, "gio", "launch", b.install.Launcher, uri)
	cmd.Env = linuxLaunchEnvironment(ctx, s, notice.token)
	// Signals and method replies arrive independently. Check the live owner
	// before acting on a click queued just as the service lost its bus name.
	if owner, _, err := s.lookupOwner(ctx); err == nil && owner == sender {
		_ = cmd.Run()
	}
}

func linuxLaunchEnvironment(ctx context.Context, s *linuxBus, token string) []string {
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "XDG_ACTIVATION_TOKEN=") || strings.HasPrefix(entry, "DESKTOP_STARTUP_ID=")
	})
	// A long-running user service may predate the graphical login. Read the
	// user manager's current display environment only when launching a click.
	managerCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	var property dbus.Variant
	if err := s.conn.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1").CallWithContext(managerCtx,
		linuxBusDaemon+".Properties.Get", dbus.FlagNoAutoStart, "org.freedesktop.systemd1.Manager", "Environment").Store(&property); err == nil {
		if values, ok := property.Value().([]string); ok {
			for _, entry := range values {
				name, _, _ := strings.Cut(entry, "=")
				switch name {
				case "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE":
					env = append(env, entry)
				}
			}
		}
	}
	env = append(env, "DBUS_SESSION_BUS_ADDRESS="+s.address)
	if token != "" {
		env = append(env, "XDG_ACTIVATION_TOKEN="+token, "DESKTOP_STARTUP_ID="+token)
	}
	return env
}
