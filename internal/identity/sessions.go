package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

// StartSession creates a session for userID and returns its token. A
// disabled user gets ErrDisabled.
func (s *Service) StartSession(ctx context.Context, userID, userAgent string) (Session, error) {
	if len(userAgent) > maxUserAgent {
		userAgent = strings.ToValidUTF8(userAgent[:maxUserAgent], "")
	}
	now := s.clock()
	token := s.newToken()
	expires := now.Add(SessionIdle)
	err := s.tx(ctx, func(tx *store.WriteTx) error {
		u, err := getUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		if u.Disabled {
			return ErrDisabled
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = $1 AND expires_at <= $2`,
			userID, s.db.TimeArg(now)); err != nil {
			return fmt.Errorf("identity: prune sessions: %w", err)
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO sessions (token_hash, user_id, user_agent, created_at, last_seen_at, expires_at)
			VALUES ($1, $2, $3, $4, $4, $5)`,
			hashToken(token), userID, userAgent, s.db.TimeArg(now), s.db.TimeArg(expires))
		if err != nil {
			return fmt.Errorf("identity: insert session: %w", err)
		}
		return nil
	})
	if err != nil {
		return Session{}, err
	}
	return Session{Token: token, ExpiresAt: expires}, nil
}

// Authenticate returns the user of a live session and extends it. It
// returns ErrNotFound for unknown or expired sessions and those of disabled
// users or users without team access (instance admins excepted); those are
// deleted.
func (s *Service) Authenticate(ctx context.Context, token string) (User, error) {
	if token == "" {
		return User{}, ErrNotFound
	}
	h := hashToken(token)
	var (
		created, lastSeen, expires time.Time
		teams                      int
	)
	u, err := scanUser(s.db.Read.QueryRowContext(ctx, `
		SELECT `+userColumns+`, s.created_at, s.last_seen_at, s.expires_at,
			(SELECT count(*) FROM team_members m JOIN teams t ON t.id = m.team_id
				WHERE m.user_id = u.id AND `+s.activeTeam("t")+`)
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = $1`, h),
		store.ScanTime(&created), store.ScanTime(&lastSeen), store.ScanTime(&expires), &teams)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("identity: authenticate: %w", err)
	}
	now := s.clock()
	if u.Disabled || !now.Before(expires) || (!u.IsAdmin() && teams == 0) {
		if _, err := s.exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, h); err != nil {
			return User{}, fmt.Errorf("identity: delete session: %w", err)
		}
		return User{}, ErrNotFound
	}
	if now.Sub(lastSeen) >= sessionSlide {
		next := now.Add(SessionIdle)
		if limit := created.Add(SessionAbsolute); limit.Before(next) {
			next = limit
		}
		if _, err := s.exec(ctx,
			`UPDATE sessions SET last_seen_at = $1, expires_at = $2 WHERE token_hash = $3`,
			s.db.TimeArg(now), s.db.TimeArg(next), h); err != nil {
			return User{}, fmt.Errorf("identity: extend session: %w", err)
		}
	}
	return u, nil
}

// SessionKey is the stored key of the session with token: other domains
// reference a session by it (notify binds push subscriptions to it).
func SessionKey(token string) []byte {
	if token == "" {
		return nil
	}
	return hashToken(token)
}

// EndSession deletes the session for token. Unknown tokens are ignored.
func (s *Service) EndSession(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	if _, err := s.exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, hashToken(token)); err != nil {
		return fmt.Errorf("identity: end session: %w", err)
	}
	return nil
}
