package identity_test

import (
	"context"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/store"
)

func TestUpdateSettings(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		ctx := context.Background()
		admin := f.setup(t)
		m := f.member(t, admin, "bob@example.com")
		disabledAdmin := f.member(t, admin, "ada@example.com")
		f.promote(t, admin, disabledAdmin.ID)
		if err := f.svc.SetDisabled(ctx, admin.ID, disabledAdmin.ID, true); err != nil {
			t.Fatal(err)
		}

		off := identity.Settings{}
		for _, actor := range []string{m.ID, disabledAdmin.ID, "unknown-actor", ""} {
			assertIs(t, f.svc.UpdateSettings(ctx, actor, off), identity.ErrForbidden)
		}
		if got := f.svc.CurrentSettings(); got != identity.DefaultSettings {
			t.Errorf("snapshot after refused updates = %+v, want defaults", got)
		}
		if got, err := f.svc.Settings(ctx); err != nil || got != identity.DefaultSettings {
			t.Fatalf("Settings after refused updates = %+v, %v; want defaults", got, err)
		}

		// A second replica reads the defaults before the change.
		other := f.otherService()
		if _, err := other.Settings(ctx); err != nil {
			t.Fatal(err)
		}

		f.clock.Advance(time.Minute)
		if err := f.svc.UpdateSettings(ctx, admin.ID, off); err != nil {
			t.Fatalf("UpdateSettings: %v", err)
		}
		if got := f.svc.CurrentSettings(); got != off {
			t.Errorf("snapshot = %+v, want %+v", got, off)
		}
		var (
			by string
			at time.Time
		)
		if err := f.db.Read.QueryRowContext(ctx, `SELECT updated_by, updated_at FROM instance_settings`).Scan(&by, store.ScanTime(&at)); err != nil {
			t.Fatal(err)
		}
		if by != admin.ID || !at.Equal(f.clock.Now()) {
			t.Errorf("updated by %q at %v, want %q at %v", by, at, admin.ID, f.clock.Now())
		}

		// The other replica's snapshot is stale until it reads the database.
		if got := other.CurrentSettings(); got != identity.DefaultSettings {
			t.Errorf("other snapshot before refresh = %+v, want stale defaults", got)
		}
		if got, err := other.Settings(ctx); err != nil || got != off {
			t.Fatalf("other Settings = %+v, %v; want %+v", got, err, off)
		}
		if got := other.CurrentSettings(); got != off {
			t.Errorf("other snapshot after refresh = %+v, want %+v", got, off)
		}

		// Both values are stored.
		for _, v := range []identity.Settings{{PasswordSignup: true}, {}, identity.DefaultSettings} {
			if err := other.UpdateSettings(ctx, admin.ID, v); err != nil {
				t.Fatalf("UpdateSettings %+v: %v", v, err)
			}
			if got, err := f.svc.Settings(ctx); err != nil || got != v {
				t.Fatalf("Settings = %+v, %v; want %+v", got, err, v)
			}
		}
	})
}

// RunSettingsRefresh brings the snapshot up to date with changes made by
// another replica, reports them, and returns when its context ends.
func TestRunSettingsRefresh(t *testing.T) {
	t.Parallel()
	eachFixture(t, identity.Options{}, func(t *testing.T, f fixture) {
		admin := f.setup(t)
		if _, err := f.svc.Settings(context.Background()); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		changes := make(chan identity.Settings, 16)
		errs := make(chan error, 16)
		done := make(chan struct{})
		go func() {
			defer close(done)
			f.svc.RunSettingsRefresh(ctx, time.Millisecond,
				func(v identity.Settings) { changes <- v },
				func(err error) { errs <- err })
		}()

		want := identity.Settings{}
		if err := f.otherService().UpdateSettings(context.Background(), admin.ID, want); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-changes:
			if got != want {
				t.Fatalf("onChange(%+v), want %+v", got, want)
			}
		case err := <-errs:
			t.Fatalf("onError(%v)", err)
		case <-time.After(10 * time.Second):
			t.Fatal("no change reported")
		}
		if got := f.svc.CurrentSettings(); got != want {
			t.Errorf("snapshot = %+v, want %+v", got, want)
		}

		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("RunSettingsRefresh did not return after cancel")
		}
		// Unchanged reads report nothing.
		select {
		case v := <-changes:
			t.Errorf("extra onChange(%+v)", v)
		default:
		}
	})
}
