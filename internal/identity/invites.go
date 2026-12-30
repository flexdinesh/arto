package identity

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/flexdinesh/arto/internal/store"
)

// Set-password links: single-use invites rows holding only a token hash.

func (s *Service) insertInvite(ctx context.Context, q querier, inv Invite, token string) error {
	var userID sql.NullString
	if inv.UserID != "" {
		userID = sql.NullString{String: inv.UserID, Valid: true}
	}
	_, err := q.ExecContext(ctx, `
		INSERT INTO invites (id, token_hash, kind, email_normalized, user_id, created_by, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		inv.ID, hashToken(token), string(inv.Kind), inv.Email, userID, inv.CreatedBy,
		s.db.TimeArg(inv.CreatedAt), s.db.TimeArg(inv.ExpiresAt))
	if err != nil {
		return fmt.Errorf("identity: insert invite: %w", err)
	}
	return nil
}

// PasswordResetLink issues a one-time set-password link for another user,
// revoking their earlier unused links, and returns it with its token and
// the user. actorID must be an enabled admin (ErrForbidden); an admin
// changes their own password in settings, so userID may not be the actor's.
// A disabled user gets ErrDisabled, an unknown one ErrNotFound. Any user
// may get one, including Google-only accounts, which gain a password.
func (s *Service) PasswordResetLink(ctx context.Context, actorID, userID string) (Invite, string, User, error) {
	if actorID == userID {
		return Invite{}, "", User{}, invalid("user", "change your own password in settings")
	}
	now := s.clock()
	token := s.newToken()
	inv := Invite{
		ID: s.newID(), Kind: InviteSetPassword, UserID: userID, CreatedBy: actorID,
		CreatedAt: now, ExpiresAt: now.Add(PasswordLinkTTL),
	}
	var target User
	err := s.tx(ctx, func(tx *store.WriteTx) error {
		if err := requireAdmin(ctx, tx, actorID); err != nil {
			return err
		}
		u, err := getUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		if u.Disabled {
			return ErrDisabled
		}
		target = u
		if _, err := tx.ExecContext(ctx, `UPDATE invites SET revoked_at = $1
			WHERE kind = $2 AND user_id = $3 AND used_at IS NULL AND revoked_at IS NULL`,
			s.db.TimeArg(now), string(InviteSetPassword), userID); err != nil {
			return fmt.Errorf("identity: revoke old links: %w", err)
		}
		return s.insertInvite(ctx, tx, inv, token)
	})
	if err != nil {
		return Invite{}, "", User{}, err
	}
	return inv, token, target, nil
}

// PasswordLink returns the user an active set-password link is for.
func (s *Service) PasswordLink(ctx context.Context, token string) (User, error) {
	inv, err := activeInvite(ctx, s.db.Read, InviteSetPassword, token, s.clock())
	if err != nil {
		return User{}, err
	}
	return getUser(ctx, s.db.Read, inv.UserID)
}

// SetPasswordWithLink sets a new password through a set-password link, uses
// up the link and ends all of the user's sessions.
func (s *Service) SetPasswordWithLink(ctx context.Context, token, password string) (User, error) {
	u, err := s.PasswordLink(ctx, token)
	if err != nil {
		return User{}, err
	}
	if u.Disabled {
		return User{}, ErrDisabled
	}
	if err := validatePassword("password", password, strings.ToLower(u.Email)); err != nil {
		return User{}, err
	}
	hash, err := s.hasher.hash(ctx, password)
	if err != nil {
		return User{}, err
	}
	now := s.clock()
	err = s.tx(ctx, func(tx *store.WriteTx) error {
		inv, err := activeInvite(ctx, tx, InviteSetPassword, token, now)
		if err != nil {
			return err
		}
		if err := s.useInvite(ctx, tx, inv.ID, now); err != nil {
			return err
		}
		if err := s.setPassword(ctx, tx, inv.UserID, hash, now); err != nil {
			return err
		}
		if err := s.revokeUserOAuthConnections(ctx, tx, inv.UserID, now); err != nil {
			return err
		}
		return deleteSessions(ctx, tx, inv.UserID, nil)
	})
	if err != nil {
		return User{}, err
	}
	return u, nil
}
