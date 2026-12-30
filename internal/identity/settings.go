package identity

import (
	"context"
	"fmt"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

// Instance settings: the sign-in settings admins change in Admin.
// They live in one database row. Pages read an in-memory snapshot
// (CurrentSettings), refreshed by RunSettingsRefresh; signups re-read the
// row inside their transaction, so a stale snapshot only changes which form
// a page shows, never what is accepted.

// Settings are the instance's sign-in settings.
type Settings struct {
	// PasswordSignup allows invited people to create an account with an
	// email and password. Existing passwords sign in whatever its value.
	PasswordSignup bool
}

// DefaultSettings are the settings of a new instance: password signup on.
var DefaultSettings = Settings{PasswordSignup: true}

// CurrentSettings returns the snapshot of the settings: the last value read
// or written by this Service, DefaultSettings before any.
func (s *Service) CurrentSettings() Settings {
	if p := s.settings.Load(); p != nil {
		return *p
	}
	return DefaultSettings
}

// Settings reads the settings from the database and updates the snapshot.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	v, err := readSettings(ctx, s.db.Read)
	if err != nil {
		return Settings{}, err
	}
	s.settings.Store(&v)
	return v, nil
}

// UpdateSettings replaces the settings as the admin actorID and updates the
// snapshot.
func (s *Service) UpdateSettings(ctx context.Context, actorID string, v Settings) error {
	now := s.clock()
	err := s.tx(ctx, func(tx *store.WriteTx) error {
		if err := requireAdmin(ctx, tx, actorID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE instance_settings
			SET password_signup = $1, updated_at = $2, updated_by = $3`,
			v.PasswordSignup, s.db.TimeArg(now), actorID); err != nil {
			return fmt.Errorf("identity: update settings: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.settings.Store(&v)
	return nil
}

// RunSettingsRefresh re-reads the settings every interval until ctx ends.
// onChange is called with the new settings when they differ from the
// snapshot, onError with each failed read (the snapshot is kept).
func (s *Service) RunSettingsRefresh(ctx context.Context, interval time.Duration, onChange func(Settings), onError func(error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		before := s.CurrentSettings()
		v, err := s.Settings(ctx)
		if err != nil {
			if ctx.Err() == nil {
				onError(err)
			}
			continue
		}
		if v != before {
			onChange(v)
		}
	}
}

func readSettings(ctx context.Context, q querier) (Settings, error) {
	var v Settings
	if err := q.QueryRowContext(ctx, `SELECT password_signup FROM instance_settings`).
		Scan(&v.PasswordSignup); err != nil {
		return Settings{}, fmt.Errorf("identity: read settings: %w", err)
	}
	return v, nil
}
