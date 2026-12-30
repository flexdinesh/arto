package localnotify

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/desktopnotify"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/testkit"
)

// backend is a stand-in desktop whose permission request answers granted.
type backend struct {
	mu         sync.Mutex
	permission desktopnotify.Permission
	granted    desktopnotify.Permission
	permErr    error
	clears     int
}

func (b *backend) Permission(context.Context) (desktopnotify.Permission, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.permission, b.permErr
}

func (b *backend) Request(context.Context) (desktopnotify.Permission, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.permission = b.granted
	return b.granted, nil
}

func (b *backend) Show(context.Context, desktopnotify.Notice) error { return nil }

func (b *backend) Clear(context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clears++
	return nil
}

func (b *backend) Close() {}

func (b *backend) set(p desktopnotify.Permission) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.permission = p
}

func TestSettingsTurnNoticesOnAndOff(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		b := &backend{permission: desktopnotify.Prompt, granted: desktopnotify.Authorized}
		native := notify.NewNative(env.DB, notify.NativeOptions{Jobs: env.Jobs, Desktop: Desktop(b)})
		svc := New(ctx, native, b, nil)
		t.Cleanup(svc.Close)
		settings := func() Settings {
			t.Helper()
			s, err := svc.Settings(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}

		// Turning on asks for permission, then turns the preference on.
		if err := svc.SetEnabled(ctx, true); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for s := settings(); !s.Enabled || s.Requesting; s = settings() {
			if time.Now().After(deadline) {
				t.Fatalf("permission request did not turn notices on: %+v", s)
			}
			time.Sleep(10 * time.Millisecond)
		}

		// Turning off clears shown notices.
		if err := svc.SetEnabled(ctx, false); err != nil {
			t.Fatal(err)
		}
		if s := settings(); s.Enabled || b.clears != 1 {
			t.Fatalf("after disable: %+v, clears %d", s, b.clears)
		}

		// A permission revoked in the system turns notices off.
		if err := svc.SetEnabled(ctx, true); err != nil {
			t.Fatal(err)
		}
		b.set(desktopnotify.Denied)
		if s := settings(); s.Enabled || s.Permission != desktopnotify.Denied {
			t.Fatalf("after revoke: %+v", s)
		}
	})
}

func TestDesktopMapsPermissions(t *testing.T) {
	t.Parallel()
	for p, want := range map[desktopnotify.Permission]notify.DesktopPermission{
		desktopnotify.Authorized:       notify.DesktopAllowed,
		desktopnotify.ManagedByDesktop: notify.DesktopAllowed,
		desktopnotify.Denied:           notify.DesktopRevoked,
		desktopnotify.Prompt:           notify.DesktopRevoked,
		desktopnotify.Unavailable:      notify.DesktopUnavailable,
	} {
		if got, err := Desktop(&backend{permission: p}).Permission(t.Context()); err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", p, got, err, want)
		}
	}
	failing := &backend{permission: desktopnotify.Authorized, permErr: errors.New("no service")}
	if got, err := Desktop(failing).Permission(t.Context()); err == nil || got != notify.DesktopUnavailable {
		t.Errorf("failing backend = %v, %v; want unavailable with the error", got, err)
	}
}
