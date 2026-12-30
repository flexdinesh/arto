package identity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

const (
	// passwordLimit is the password attempts one account gets per window.
	passwordLimit  = 10
	throttleWindow = 15 * time.Minute
	// throttlePrune bounds how many expired rows one new window deletes.
	throttlePrune = 100
)

// ClientAction is a request limited per client address.
type ClientAction string

const (
	ClientSignIn   ClientAction = "sign-in"
	ClientRegister ClientAction = "register-app"
)

// clientLimits are the requests one address gets per window. They are well
// above what people behind one shared address need.
var clientLimits = map[ClientAction]int{ClientSignIn: 100, ClientRegister: 60}

// AllowClient counts a request for action from the client address, or
// returns a *ThrottleError when the address has used up its window. An IPv6
// client counts by its /64, which one subscriber controls. It allows
// everything unless Options.RateLimit is set.
func (s *Service) AllowClient(ctx context.Context, action ClientAction, addr netip.Addr) error {
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			addr = p.Addr()
		}
	}
	return s.throttleAttempt(ctx, "client:"+string(action)+":"+addr.String(), clientLimits[action], s.clock())
}

// With Options.RateLimit, the throttle counts attempts per key in fixed windows, in the
// login_throttle table, so every replica shares one count. An attempt is
// counted before the password is checked, so concurrent attempts cannot
// pass the limit; a correct password clears the key. Keys are stored as
// their SHA-256 hex (throttleKey), never the email, user id or address.
func throttleKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// throttleAttempt counts an attempt for key at now, or returns a
// *ThrottleError when key has used up limit attempts in its window.
func (s *Service) throttleAttempt(ctx context.Context, key string, limit int, now time.Time) error {
	if !s.rateLimit {
		return nil
	}
	k := throttleKey(key)
	var fresh bool
	err := s.tx(ctx, func(tx *store.WriteTx) error {
		var (
			start time.Time
			fails int
		)
		fresh = false
		err := tx.QueryRowContext(ctx, `SELECT window_start, fails FROM login_throttle WHERE key = $1`, k).
			Scan(store.ScanTime(&start), &fails)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			start, fails, fresh = now, 0, true
		case err != nil:
			return fmt.Errorf("identity: read throttle: %w", err)
		case !now.Before(start.Add(throttleWindow)):
			start, fails, fresh = now, 0, true
		case fails >= limit:
			return &ThrottleError{RetryAfter: start.Add(throttleWindow).Sub(now)}
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO login_throttle (key, window_start, fails) VALUES ($1, $2, $3)
			ON CONFLICT (key) DO UPDATE SET window_start = excluded.window_start, fails = excluded.fails`,
			k, s.db.TimeArg(start), fails+1)
		if err != nil {
			return fmt.Errorf("identity: count attempt: %w", err)
		}
		return nil
	})
	if err != nil || !fresh {
		return err
	}
	// Starting a window pays for a bounded sweep of expired keys, outside
	// the transaction so it never conflicts with attempts on other keys.
	_, err = s.exec(ctx, `
		DELETE FROM login_throttle WHERE key IN (
			SELECT key FROM login_throttle WHERE window_start <= $1 LIMIT $2)`,
		s.db.TimeArg(now.Add(-throttleWindow)), throttlePrune)
	if err != nil {
		return fmt.Errorf("identity: prune throttle: %w", err)
	}
	return nil
}

// throttleReset clears key after a correct password.
func (s *Service) throttleReset(ctx context.Context, key string) error {
	if !s.rateLimit {
		return nil
	}
	if _, err := s.exec(ctx, `DELETE FROM login_throttle WHERE key = $1`, throttleKey(key)); err != nil {
		return fmt.Errorf("identity: reset throttle: %w", err)
	}
	return nil
}
