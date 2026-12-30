package identity

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

// The first-admin setup token: one hashed row with an expiry. Each boot
// before setup replaces it (a lost link is recovered by a restart), except
// that replicas starting together share the token issued within
// SetupTokenReuse.

// SetupLink is an issued setup token. Token is the only copy of the secret;
// it is "" when an earlier, still active token was found instead.
type SetupLink struct {
	Token     string
	ExpiresAt time.Time
}

// EnsureSetupToken issues a new setup token, replacing any earlier one,
// unless an unexpired token was issued within SetupTokenReuse: then it
// returns that one's expiry with no Token, so replicas starting together
// share one link. It fails with ErrSetupDone once any account exists.
func (s *Service) EnsureSetupToken(ctx context.Context) (SetupLink, error) {
	return s.issueSetupToken(ctx, false)
}

// ReissueSetupToken replaces any setup token with a new one at once (dev
// seeding). It fails with ErrSetupDone once any account exists.
func (s *Service) ReissueSetupToken(ctx context.Context) (SetupLink, error) {
	return s.issueSetupToken(ctx, true)
}

func (s *Service) issueSetupToken(ctx context.Context, replace bool) (SetupLink, error) {
	now := s.clock()
	token := s.newToken()
	var out SetupLink
	err := s.tx(ctx, func(tx *store.WriteTx) error {
		if n, err := countUsers(ctx, tx); err != nil {
			return err
		} else if n > 0 {
			return ErrSetupDone
		}
		if !replace {
			var created, expires time.Time
			err := tx.QueryRowContext(ctx, `SELECT created_at, expires_at FROM setup_token`).Scan(store.ScanTime(&created), store.ScanTime(&expires))
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("identity: read setup token: %w", err)
			}
			if err == nil && now.Before(expires) && now.Sub(created) < SetupTokenReuse {
				out = SetupLink{ExpiresAt: expires}
				return nil
			}
		}
		out = SetupLink{Token: token, ExpiresAt: now.Add(SetupTokenTTL)}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO setup_token (singleton, token_hash, created_at, expires_at) VALUES (true, $1, $2, $3)
			ON CONFLICT (singleton) DO UPDATE SET token_hash = $1, created_at = $2, expires_at = $3`,
			hashToken(token), s.db.TimeArg(now), s.db.TimeArg(out.ExpiresAt)); err != nil {
			return fmt.Errorf("identity: store setup token: %w", err)
		}
		return nil
	})
	if err != nil {
		return SetupLink{}, err
	}
	return out, nil
}

// SetupTokenValid reports whether token is the current, unexpired setup
// token.
func (s *Service) SetupTokenValid(ctx context.Context, token string) (bool, error) {
	return setupTokenValid(ctx, s.db.Read, token, s.clock())
}

func setupTokenValid(ctx context.Context, q querier, token string, now time.Time) (bool, error) {
	if token == "" {
		return false, nil
	}
	var (
		hash    []byte
		expires time.Time
	)
	err := q.QueryRowContext(ctx, `SELECT token_hash, expires_at FROM setup_token`).Scan(&hash, store.ScanTime(&expires))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("identity: read setup token: %w", err)
	}
	return now.Before(expires) && subtle.ConstantTimeCompare(hash, hashToken(token)) == 1, nil
}
