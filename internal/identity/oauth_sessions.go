package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/flexdinesh/arto/internal/store"
)

func validOAuthKind(kind OAuthSessionKind) bool {
	switch kind {
	case OAuthCode, OAuthAccess, OAuthRefresh, OAuthPKCE:
		return true
	}
	return false
}

func oauthReplayKind(kind OAuthSessionKind) bool { return kind == OAuthCode || kind == OAuthRefresh }

// CreateOAuthSession stores only a hash of Signature and sanitized adapter state.
// Code/refresh retention is always the connection's absolute expiry, independent
// of credential expiry, so rotation cannot erase replay evidence.
func (s *Service) CreateOAuthSession(ctx context.Context, session OAuthSession) error {
	if !validOAuthKind(session.Kind) {
		return invalid("kind", "must be code, access, refresh or pkce")
	}
	if err := requireUser(session.UserID); err != nil {
		return err
	}
	if err := validOAuthString("signature", session.Signature, 512); err != nil {
		return err
	}
	if err := validOAuthString("request_id", session.RequestID, 256); err != nil {
		return err
	}
	if len(session.Data) == 0 || len(session.Data) > maxOAuthSnapshot {
		return invalid("data", "must contain 1 to 32768 bytes of sanitized adapter state")
	}
	if !session.UsedAt.IsZero() {
		return invalid("used_at", "must be empty for a new credential")
	}
	return s.oauthOp(ctx, func(ctx context.Context) error {
		q := s.oauthQuery(ctx)
		connection, err := s.CheckOAuthConnection(ctx, session.ConnectionID)
		if err != nil {
			return err
		}
		if connection.UserID != session.UserID || connection.ClientID != session.ClientID || connection.TeamID != session.TeamID {
			return ErrNotFound
		}
		now := s.clock()
		if session.ExpiresAt.After(connection.ExpiresAt) {
			session.ExpiresAt = connection.ExpiresAt
		}
		if !now.Before(session.ExpiresAt) {
			return invalid("expires_at", "must be in the future")
		}
		session.RetainUntil = session.ExpiresAt
		if oauthReplayKind(session.Kind) {
			session.RetainUntil = connection.AbsoluteExpiresAt
		}
		if err := s.cleanupOAuth(ctx, q, now); err != nil {
			return err
		}
		if err := oauthCapacity(ctx, q, `SELECT count(*) FROM oauth_sessions`, maxOAuthSessions); err != nil {
			return err
		}
		result, err := q.ExecContext(ctx, `INSERT INTO oauth_sessions
			(kind, signature_hash, request_id, connection_id, user_id, client_id, data, created_at, expires_at, retain_until)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) ON CONFLICT (kind, signature_hash) DO NOTHING`,
			string(session.Kind), hashToken(session.Signature), session.RequestID, session.ConnectionID, session.UserID,
			session.ClientID, session.Data, s.db.TimeArg(now), s.db.TimeArg(session.ExpiresAt), s.db.TimeArg(session.RetainUntil))
		if err != nil {
			return fmt.Errorf("identity: create OAuth session: %w", err)
		}
		if n, err := result.RowsAffected(); err != nil {
			return fmt.Errorf("identity: count OAuth session insert: %w", err)
		} else if n == 0 {
			return ErrConflict
		}
		return nil
	})
}

// OAuthSession is an internal authentication lookup, not an owner management
// read. A used code/refresh returns its snapshot with ErrOAuthUsed and revokes the
// connection, even if the original credential has since expired.
func (s *Service) OAuthSession(ctx context.Context, kind OAuthSessionKind, signature string) (OAuthSession, error) {
	return s.oauthSession(ctx, "", kind, signature)
}

// OAuthClientSession checks client binding before recording credential replay.
// A missing or different client cannot inspect or revoke the connection.
func (s *Service) OAuthClientSession(ctx context.Context, clientID string, kind OAuthSessionKind, signature string) (OAuthSession, error) {
	if clientID == "" {
		return OAuthSession{}, ErrNotFound
	}
	return s.oauthSession(ctx, clientID, kind, signature)
}

func (s *Service) oauthSession(ctx context.Context, clientID string, kind OAuthSessionKind, signature string) (OAuthSession, error) {
	if !validOAuthKind(kind) || signature == "" || len(signature) > 512 {
		return OAuthSession{}, ErrNotFound
	}
	var session OAuthSession
	lookup := func(ctx context.Context) error {
		q := s.oauthQuery(ctx)
		err := q.QueryRowContext(ctx, `SELECT request_id, connection_id, user_id, client_id, data, created_at, expires_at, retain_until, used_at
			FROM oauth_sessions WHERE kind = $1 AND signature_hash = $2 AND retain_until > $3 AND ($4 = '' OR client_id = $4)`,
			string(kind), hashToken(signature), s.db.TimeArg(s.clock()), clientID).Scan(&session.RequestID, &session.ConnectionID,
			&session.UserID, &session.ClientID, &session.Data, store.ScanTime(&session.CreatedAt), store.ScanTime(&session.ExpiresAt),
			store.ScanTime(&session.RetainUntil), store.ScanTime(&session.UsedAt))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("identity: get OAuth session: %w", err)
		}
		session.Kind, session.Signature = kind, signature
		if !session.UsedAt.IsZero() {
			if oauthReplayKind(kind) {
				state := s.oauthTransaction(ctx)
				state.replays[session.ConnectionID] = struct{}{}
				if err := s.revokeOAuthConnection(ctx, q, session.ConnectionID, s.clock()); err != nil {
					return err
				}
				return ErrOAuthUsed
			}
			return ErrNotFound
		}
		if !s.clock().Before(session.ExpiresAt) {
			return ErrNotFound
		}
		connection, err := s.CheckOAuthConnection(ctx, session.ConnectionID)
		if err != nil {
			return err
		}
		if session.UserID != connection.UserID || session.ClientID != connection.ClientID {
			return ErrNotFound
		}
		session.TeamID = connection.TeamID
		return nil
	}
	// Only code/refresh reads can record a replay (a write). Access and PKCE
	// reads outside a transaction use the read pool, so verifying an access
	// token never opens a write transaction.
	var err error
	if oauthReplayKind(kind) {
		err = s.oauthOp(ctx, lookup)
	} else {
		err = lookup(ctx)
	}
	if err != nil && !errors.Is(err, ErrOAuthUsed) {
		return OAuthSession{}, err
	}
	return session, err
}

// ConsumeOAuthSession atomically marks a code or refresh token used. Used rows
// remain as tombstones. Access and PKCE consumption removes their rows.
func (s *Service) ConsumeOAuthSession(ctx context.Context, kind OAuthSessionKind, signature string) error {
	return s.oauthOp(ctx, func(ctx context.Context) error {
		if _, err := s.OAuthSession(ctx, kind, signature); err != nil {
			return err
		}
		q := s.oauthQuery(ctx)
		if oauthReplayKind(kind) {
			if _, err := q.ExecContext(ctx, `UPDATE oauth_sessions SET used_at = $1 WHERE kind = $2 AND signature_hash = $3`,
				s.db.TimeArg(s.clock()), string(kind), hashToken(signature)); err != nil {
				return fmt.Errorf("identity: consume OAuth session: %w", err)
			}
		} else {
			if _, err := q.ExecContext(ctx, `DELETE FROM oauth_sessions WHERE kind = $1 AND signature_hash = $2`,
				string(kind), hashToken(signature)); err != nil {
				return fmt.Errorf("identity: consume OAuth session: %w", err)
			}
		}
		return nil
	})
}

// DeleteOAuthSession retains replay tombstones for codes/refresh credentials.
func (s *Service) DeleteOAuthSession(ctx context.Context, kind OAuthSessionKind, signature string) error {
	if !validOAuthKind(kind) {
		return invalid("kind", "must be code, access, refresh or pkce")
	}
	if oauthReplayKind(kind) {
		return s.ConsumeOAuthSession(ctx, kind, signature)
	}
	return s.oauthOp(ctx, func(ctx context.Context) error {
		if _, err := s.oauthQuery(ctx).ExecContext(ctx, `DELETE FROM oauth_sessions WHERE kind = $1 AND signature_hash = $2`,
			string(kind), hashToken(signature)); err != nil {
			return fmt.Errorf("identity: delete OAuth session: %w", err)
		}
		return nil
	})
}

// DeleteOAuthRequestSessions invalidates a request's credentials while preserving
// code/refresh replay evidence. Repeated request invalidation is idempotent.
func (s *Service) DeleteOAuthRequestSessions(ctx context.Context, kind OAuthSessionKind, requestID string) error {
	if !validOAuthKind(kind) {
		return invalid("kind", "must be code, access, refresh or pkce")
	}
	if err := validOAuthString("request_id", requestID, 256); err != nil {
		return err
	}
	return s.oauthOp(ctx, func(ctx context.Context) error {
		q := s.oauthQuery(ctx)
		var err error
		if oauthReplayKind(kind) {
			_, err = q.ExecContext(ctx, `UPDATE oauth_sessions SET used_at = coalesce(used_at, $1) WHERE kind = $2 AND request_id = $3`,
				s.db.TimeArg(s.clock()), string(kind), requestID)
		} else {
			_, err = q.ExecContext(ctx, `DELETE FROM oauth_sessions WHERE kind = $1 AND request_id = $2`, string(kind), requestID)
		}
		if err != nil {
			return fmt.Errorf("identity: delete OAuth request sessions: %w", err)
		}
		return nil
	})
}
