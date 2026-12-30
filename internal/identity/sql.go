package identity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type scanner interface{ Scan(dest ...any) error }

func countUsers(ctx context.Context, q querier) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("identity: count users: %w", err)
	}
	return n, nil
}

const userColumns = `u.id, u.email, u.display_name, u.role, u.email_verified_at, u.disabled_at, u.created_at`

func scanUser(s scanner, extra ...any) (User, error) {
	var (
		u                  User
		role               string
		verified, disabled time.Time
	)
	dest := []any{&u.ID, &u.Email, &u.DisplayName, &role,
		store.ScanTime(&verified), store.ScanTime(&disabled), store.ScanTime(&u.CreatedAt)}
	if err := s.Scan(append(dest, extra...)...); err != nil {
		return User{}, err
	}
	u.Role = Role(role)
	u.EmailVerified = !verified.IsZero()
	u.Disabled = !disabled.IsZero()
	return u, nil
}

func getUser(ctx context.Context, q querier, id string) (User, error) {
	u, err := scanUser(q.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("identity: get user: %w", err)
	}
	return u, nil
}

func emailExists(ctx context.Context, q querier, normalized string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE email_normalized = $1`, normalized).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("identity: check email: %w", err)
	}
	return n > 0, nil
}

// insertUser adds an account in tx, in no team: callers add its membership
// (Setup the installation team, signups their invitation's). hash is the
// password hash, "" for none; verified marks the email as verified (by
// Google) at now.
func (s *Service) insertUser(ctx context.Context, tx *store.WriteTx, id string, e email, name string, role Role, hash string, verified bool, now time.Time) error {
	if taken, err := emailExists(ctx, tx, e.normalized); err != nil {
		return err
	} else if taken {
		return ErrEmailTaken
	}
	var verifiedAt time.Time
	if verified {
		verifiedAt = now
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO users (id, email, email_normalized, email_verified_at, display_name, role, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`,
		id, e.display, e.normalized, s.db.TimeArg(verifiedAt), name, string(role), s.db.TimeArg(now))
	if store.IsUniqueViolation(err) {
		return ErrEmailTaken
	}
	if err != nil {
		return fmt.Errorf("identity: insert user: %w", err)
	}
	if hash == "" {
		return nil
	}
	return s.setPassword(ctx, tx, id, hash, now)
}

func (s *Service) setPassword(ctx context.Context, q querier, userID, hash string, now time.Time) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET hash = excluded.hash, updated_at = excluded.updated_at`,
		userID, hash, s.db.TimeArg(now))
	if err != nil {
		return fmt.Errorf("identity: set password: %w", err)
	}
	return nil
}

// passwordHash returns the stored hash, or "" if the user has no password.
func passwordHash(ctx context.Context, q querier, userID string) (string, error) {
	var h string
	err := q.QueryRowContext(ctx, `SELECT hash FROM password_credentials WHERE user_id = $1`, userID).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("identity: read password: %w", err)
	}
	return h, nil
}

const inviteColumns = `id, kind, email_normalized, coalesce(user_id, ''), created_by, created_at, expires_at, used_at, revoked_at`

func scanInvite(s scanner) (Invite, error) {
	var (
		i    Invite
		kind string
	)
	if err := s.Scan(&i.ID, &kind, &i.Email, &i.UserID, &i.CreatedBy, store.ScanTime(&i.CreatedAt), store.ScanTime(&i.ExpiresAt),
		store.ScanTime(&i.UsedAt), store.ScanTime(&i.RevokedAt)); err != nil {
		return Invite{}, err
	}
	i.Kind = InviteKind(kind)
	return i, nil
}

// activeInvite loads the invite of kind whose token is token and checks that
// it is usable at now: also that its issuer is still an enabled admin, so
// demoting an admin ends the links they made.
func activeInvite(ctx context.Context, q querier, kind InviteKind, token string, now time.Time) (Invite, error) {
	if token == "" {
		return Invite{}, ErrInviteInvalid
	}
	i, err := scanInvite(q.QueryRowContext(ctx,
		`SELECT `+inviteColumns+` FROM invites WHERE token_hash = $1 AND kind = $2
			AND created_by IN (SELECT id FROM users WHERE role = $3 AND disabled_at IS NULL)`, hashToken(token), string(kind), string(RoleAdmin)))
	if errors.Is(err, sql.ErrNoRows) {
		return Invite{}, ErrInviteInvalid
	}
	if err != nil {
		return Invite{}, fmt.Errorf("identity: get invite: %w", err)
	}
	if i.Status(now) != InviteActive {
		return Invite{}, ErrInviteInvalid
	}
	return i, nil
}

func (s *Service) useInvite(ctx context.Context, q querier, id string, now time.Time) error {
	if _, err := q.ExecContext(ctx, `UPDATE invites SET used_at = $1 WHERE id = $2`, s.db.TimeArg(now), id); err != nil {
		return fmt.Errorf("identity: use invite: %w", err)
	}
	return nil
}

// deleteSessions ends every session of userID except the one whose token
// hash is keepHash (nil keeps none).
func deleteSessions(ctx context.Context, q querier, userID string, keepHash []byte) error {
	var err error
	if keepHash == nil {
		_, err = q.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID)
	} else {
		_, err = q.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`, userID, keepHash)
	}
	if err != nil {
		return fmt.Errorf("identity: delete sessions: %w", err)
	}
	return nil
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}
