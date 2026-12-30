package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/flexdinesh/arto/internal/store"
)

// CreateOAuthPending stores short-lived, browser-bound, sanitized protocol state.
// The oldest requests make room when the table is full.
func (s *Service) CreateOAuthPending(ctx context.Context, pending OAuthPending) (OAuthPending, error) {
	if pending.ID == "" {
		pending.ID = s.newToken()
	}
	if err := validOAuthString("pending_id", pending.ID, 256); err != nil {
		return OAuthPending{}, err
	}
	if len(pending.BrowserHash) != 32 {
		return OAuthPending{}, invalid("browser_hash", "must be a 32-byte SHA-256 hash")
	}
	if len(pending.Data) == 0 || len(pending.Data) > maxOAuthSnapshot {
		return OAuthPending{}, invalid("data", "must contain 1 to 32768 bytes of sanitized adapter state")
	}
	now := s.clock()
	pending.CreatedAt = now
	if pending.ExpiresAt.IsZero() {
		pending.ExpiresAt = now.Add(OAuthPendingTTL)
	}
	if !now.Before(pending.ExpiresAt) || pending.ExpiresAt.After(now.Add(OAuthPendingTTL)) {
		return OAuthPending{}, invalid("expires_at", "must be in the future and at most 10 minutes away")
	}
	err := s.oauthOp(ctx, func(ctx context.Context) error {
		q := s.oauthQuery(ctx)
		if _, err := s.OAuthClient(ctx, pending.ClientID); err != nil {
			return err
		}
		if err := s.cleanupOAuth(ctx, q, now); err != nil {
			return err
		}
		if err := makeOAuthRoom(ctx, q, "oauth_pending", `TRUE`, maxOAuthPending); err != nil {
			return err
		}
		result, err := q.ExecContext(ctx, `INSERT INTO oauth_pending(id, client_id, browser_hash, data, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (id) DO NOTHING`, pending.ID, pending.ClientID, pending.BrowserHash,
			pending.Data, s.db.TimeArg(now), s.db.TimeArg(pending.ExpiresAt))
		if err != nil {
			return fmt.Errorf("identity: create OAuth pending request: %w", err)
		}
		if n, err := result.RowsAffected(); err != nil {
			return fmt.Errorf("identity: count OAuth pending insert: %w", err)
		} else if n == 0 {
			return ErrConflict
		}
		return nil
	})
	if err != nil {
		return OAuthPending{}, err
	}
	return pending, nil
}

// OAuthPending returns only unexpired state bound to this browser hash.
func (s *Service) OAuthPending(ctx context.Context, id string, browserHash []byte) (OAuthPending, error) {
	if len(browserHash) != 32 {
		return OAuthPending{}, ErrNotFound
	}
	var pending OAuthPending
	err := s.oauthQuery(ctx).QueryRowContext(ctx, `SELECT id, client_id, browser_hash, data, created_at, expires_at
		FROM oauth_pending WHERE id = $1 AND browser_hash = $2 AND expires_at > $3`, id, browserHash, s.db.TimeArg(s.clock())).Scan(
		&pending.ID, &pending.ClientID, &pending.BrowserHash, &pending.Data, store.ScanTime(&pending.CreatedAt), store.ScanTime(&pending.ExpiresAt))
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthPending{}, ErrNotFound
	}
	if err != nil {
		return OAuthPending{}, fmt.Errorf("identity: get OAuth pending request: %w", err)
	}
	return pending, nil
}

// ConsumeOAuthPending returns and removes browser-bound state atomically.
func (s *Service) ConsumeOAuthPending(ctx context.Context, id string, browserHash []byte) (OAuthPending, error) {
	var pending OAuthPending
	err := s.oauthOp(ctx, func(ctx context.Context) error {
		var err error
		pending, err = s.OAuthPending(ctx, id, browserHash)
		if err != nil {
			return err
		}
		if _, err := s.oauthQuery(ctx).ExecContext(ctx, `DELETE FROM oauth_pending WHERE id = $1`, pending.ID); err != nil {
			return fmt.Errorf("identity: consume OAuth pending request: %w", err)
		}
		return nil
	})
	if err != nil {
		return OAuthPending{}, err
	}
	return pending, nil
}
