package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

// Admin operations: actorID must be an enabled admin.

func requireAdmin(ctx context.Context, q querier, actorID string) error {
	u, err := getUser(ctx, q, actorID)
	if errors.Is(err, ErrNotFound) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if !u.IsAdmin() || u.Disabled {
		return ErrForbidden
	}
	return nil
}

// Users lists every account, oldest first, with its last activity and
// team membership count.
func (s *Service) Users(ctx context.Context, actorID string) ([]User, error) {
	if err := requireAdmin(ctx, s.db.Read, actorID); err != nil {
		return nil, err
	}
	rows, err := s.db.Read.QueryContext(ctx, `
		SELECT `+userColumns+`, (SELECT max(last_seen_at) FROM sessions s WHERE s.user_id = u.id),
			(SELECT count(*) FROM team_members m WHERE m.user_id = u.id)
		FROM users u ORDER BY u.created_at, u.id`)
	if err != nil {
		return nil, fmt.Errorf("identity: list users: %w", err)
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var (
			seen  time.Time
			teams int
		)
		u, err := scanUser(rows, store.ScanTime(&seen), &teams)
		if err != nil {
			return nil, fmt.Errorf("identity: scan user: %w", err)
		}
		u.LastSeenAt, u.Teams = seen, teams
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("identity: list users: %w", err)
	}
	return out, nil
}

// requireOtherAdmin fails unless an enabled admin other than userID exists,
// so taking admin away from userID leaves the instance administrable.
func requireOtherAdmin(ctx context.Context, tx *store.WriteTx, userID string) error {
	var n int
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM users WHERE role = $1 AND disabled_at IS NULL AND id <> $2`,
		string(RoleAdmin), userID).Scan(&n); err != nil {
		return fmt.Errorf("identity: count admins: %w", err)
	}
	if n == 0 {
		return invalid("user", "at least one enabled admin must remain")
	}
	return nil
}

// SetRole changes a user's role. Admins cannot change their own role, and
// demoting the last enabled admin is refused. A demoted user keeps their
// sessions and loses admin access on their next request. Setting the
// current role is a no-op.
func (s *Service) SetRole(ctx context.Context, actorID, userID string, role Role) error {
	if actorID == userID {
		return invalid("user", "you cannot change your own role")
	}
	if err := parseRole(role); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *store.WriteTx) error {
		if err := requireAdmin(ctx, tx, actorID); err != nil {
			return err
		}
		u, err := getUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		if u.Role == role {
			return nil
		}
		if u.IsAdmin() && !u.Disabled {
			if err := requireOtherAdmin(ctx, tx, userID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET role = $1, updated_at = $2 WHERE id = $3`,
			string(role), s.db.TimeArg(s.clock()), userID); err != nil {
			return fmt.Errorf("identity: set role: %w", err)
		}
		return nil
	})
}

// Stats counts accounts by role and status, recently active users and
// usable installation-team invitations.
func (s *Service) Stats(ctx context.Context, actorID string) (UserStats, error) {
	if err := requireAdmin(ctx, s.db.Read, actorID); err != nil {
		return UserStats{}, err
	}
	now := s.clock()
	var st UserStats
	err := s.db.Read.QueryRowContext(ctx, `
		SELECT
			count(*) FILTER (WHERE role = $1),
			count(*) FILTER (WHERE role = $2),
			count(*) FILTER (WHERE disabled_at IS NOT NULL),
			(SELECT count(DISTINCT user_id) FROM sessions WHERE last_seen_at >= $3),
			(SELECT count(*) FROM team_invites
				WHERE team_id = (SELECT team_id FROM installation WHERE id = 1)
				AND used_at IS NULL AND revoked_at IS NULL AND expires_at > $4)
		FROM users`,
		string(RoleMember), string(RoleAdmin), s.db.TimeArg(now.Add(-7*24*time.Hour)), s.db.TimeArg(now),
	).Scan(&st.Members, &st.Admins, &st.Disabled, &st.Active7d, &st.ActiveInvites)
	if err != nil {
		return UserStats{}, fmt.Errorf("identity: stats: %w", err)
	}
	return st, nil
}

// SetDisabled disables or re-enables an account. Disabling ends all of the
// user's sessions and revokes their OAuth connections. Admins cannot disable themselves,
// and disabling the last enabled admin is refused.
func (s *Service) SetDisabled(ctx context.Context, actorID, userID string, disabled bool) error {
	if actorID == userID {
		return invalid("user", "you cannot disable your own account")
	}
	now := s.clock()
	return s.tx(ctx, func(tx *store.WriteTx) error {
		if err := requireAdmin(ctx, tx, actorID); err != nil {
			return err
		}
		u, err := getUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		if disabled && u.IsAdmin() && !u.Disabled {
			if err := requireOtherAdmin(ctx, tx, userID); err != nil {
				return err
			}
		}
		var at time.Time
		if disabled {
			at = now
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET disabled_at = $1, updated_at = $2 WHERE id = $3`,
			s.db.TimeArg(at), s.db.TimeArg(now), userID); err != nil {
			return fmt.Errorf("identity: set disabled: %w", err)
		}
		if !disabled {
			return nil
		}
		if err := s.revokeUserOAuthConnections(ctx, tx, userID, now); err != nil {
			return err
		}
		return deleteSessions(ctx, tx, userID, nil)
	})
}

// FirstAdmin returns the oldest admin account, which owns content that
// predates accounts. It returns ErrNotFound before setup.
func (s *Service) FirstAdmin(ctx context.Context) (User, error) {
	u, err := scanUser(s.db.Read.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.role = $1 ORDER BY u.created_at, u.id LIMIT 1`, string(RoleAdmin)))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("identity: first admin: %w", err)
	}
	return u, nil
}
