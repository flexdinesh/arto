package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

// oauthConnectionSelect reads connections aliased c with their team's name
// and whether the user is still a member of that team while it is active.
func (s *Service) oauthConnectionSelect() string {
	return `SELECT c.id, c.user_id, c.team_id, t.name, c.client_id, c.client_name, c.resource, c.scopes,
		c.created_at, c.last_used_at, c.expires_at, c.absolute_expires_at, c.revoked_at,
		EXISTS (SELECT 1 FROM team_members m WHERE m.team_id = c.team_id AND m.user_id = c.user_id) AND ` + s.activeTeam("t") + `
		FROM oauth_connections c JOIN teams t ON t.id = c.team_id`
}

func scanOAuthConnection(row scanner) (OAuthConnection, error) {
	var c OAuthConnection
	var scopes string
	if err := row.Scan(&c.ID, &c.UserID, &c.TeamID, &c.TeamName, &c.ClientID, &c.ClientName, &c.Resource, &scopes,
		store.ScanTime(&c.CreatedAt), store.ScanTime(&c.LastUsedAt), store.ScanTime(&c.ExpiresAt),
		store.ScanTime(&c.AbsoluteExpiresAt), store.ScanTime(&c.RevokedAt), &c.InTeam); err != nil {
		return OAuthConnection{}, err
	}
	c.Scopes = strings.Fields(scopes)
	return c, nil
}

func (s *Service) getOAuthConnection(ctx context.Context, q querier, id string) (OAuthConnection, error) {
	c, err := scanOAuthConnection(q.QueryRowContext(ctx, s.oauthConnectionSelect()+` WHERE c.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthConnection{}, ErrNotFound
	}
	if err != nil {
		return OAuthConnection{}, fmt.Errorf("identity: get OAuth connection: %w", err)
	}
	return c, nil
}

func requireTeam(teamID string) error {
	if teamID == "" {
		return invalid("team", "required")
	}
	return nil
}

// CreateOAuthConnection grants one enabled user's MCP permission to a
// client, acting in teamID: an active team the user belongs to, else
// ErrNotFound.
func (s *Service) CreateOAuthConnection(ctx context.Context, userID, teamID, clientID, resource string, scopes []string) (OAuthConnection, error) {
	if err := requireUser(userID); err != nil {
		return OAuthConnection{}, err
	}
	if err := requireTeam(teamID); err != nil {
		return OAuthConnection{}, err
	}
	if err := validOAuthScope(scopes); err != nil {
		return OAuthConnection{}, err
	}
	u, err := url.Parse(resource)
	if err != nil || validateOAuthRedirect(resource) != nil || u.RawQuery != "" || u.ForceQuery {
		return OAuthConnection{}, invalid("resource", "must be an absolute HTTPS or HTTP loopback URL of at most 2048 bytes, without credentials, query or fragment")
	}
	now := s.clock()
	c := OAuthConnection{ID: s.newID(), UserID: userID, TeamID: teamID, InTeam: true, ClientID: clientID, Resource: resource,
		Scopes: []string{ScopeMCP}, CreatedAt: now, ExpiresAt: now.Add(OAuthRefreshIdle), AbsoluteExpiresAt: now.Add(OAuthAbsolute)}
	err = s.oauthOp(ctx, func(ctx context.Context) error {
		q := s.oauthQuery(ctx)
		user, err := getUser(ctx, q, userID)
		if err != nil {
			return err
		}
		if user.Disabled {
			return ErrNotFound
		}
		m, err := s.membership(ctx, q, teamID, userID)
		if err != nil {
			return err
		}
		c.TeamName = m.Team.Name
		client, err := s.OAuthClient(ctx, clientID)
		if err != nil {
			return err
		}
		c.ClientName = client.Name
		if err := s.cleanupOAuth(ctx, q, now); err != nil {
			return err
		}
		if err := oauthCapacity(ctx, q, `SELECT count(*) FROM oauth_connections`, 10000); err != nil {
			return err
		}
		var count int
		if err := q.QueryRowContext(ctx, `SELECT count(*) FROM oauth_connections WHERE user_id = $1
			AND revoked_at IS NULL AND expires_at > $2 AND absolute_expires_at > $2`, userID, s.db.TimeArg(now)).Scan(&count); err != nil {
			return fmt.Errorf("identity: count OAuth connections: %w", err)
		}
		if count >= maxOAuthConnections {
			return ErrOAuthLimit
		}
		_, err = q.ExecContext(ctx, `INSERT INTO oauth_connections
			(id, user_id, client_id, client_name, resource, scopes, created_at, expires_at, absolute_expires_at, team_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, c.ID, userID, clientID, client.Name, resource, ScopeMCP,
			s.db.TimeArg(now), s.db.TimeArg(c.ExpiresAt), s.db.TimeArg(c.AbsoluteExpiresAt), teamID)
		if err != nil {
			return fmt.Errorf("identity: create OAuth connection: %w", err)
		}
		// A late-created grant must not lose its registration before family expiry.
		if _, err := q.ExecContext(ctx, `UPDATE oauth_clients SET expires_at = $1 WHERE id = $2 AND expires_at < $1`,
			s.db.TimeArg(c.AbsoluteExpiresAt), clientID); err != nil {
			return fmt.Errorf("identity: retain OAuth client snapshot: %w", err)
		}
		return nil
	})
	if err != nil {
		return OAuthConnection{}, err
	}
	return c, nil
}

// OAuthConnection returns a connection only to its owner, including inactive rows.
func (s *Service) OAuthConnection(ctx context.Context, userID, id string) (OAuthConnection, error) {
	if err := requireUser(userID); err != nil {
		return OAuthConnection{}, err
	}
	c, err := scanOAuthConnection(s.oauthQuery(ctx).QueryRowContext(ctx,
		s.oauthConnectionSelect()+` WHERE c.id = $1 AND c.user_id = $2`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthConnection{}, ErrNotFound
	}
	if err != nil {
		return OAuthConnection{}, fmt.Errorf("identity: owner OAuth connection: %w", err)
	}
	return c, nil
}

// OAuthConnections lists only this owner's connections, newest first.
func (s *Service) OAuthConnections(ctx context.Context, userID string) ([]OAuthConnection, error) {
	if err := requireUser(userID); err != nil {
		return nil, err
	}
	rows, err := s.oauthQuery(ctx).QueryContext(ctx, s.oauthConnectionSelect()+`
		WHERE c.user_id = $1 ORDER BY c.created_at DESC, c.id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("identity: list OAuth connections: %w", err)
	}
	defer rows.Close()
	var connections []OAuthConnection
	for rows.Next() {
		c, err := scanOAuthConnection(rows)
		if err != nil {
			return nil, fmt.Errorf("identity: scan OAuth connection: %w", err)
		}
		connections = append(connections, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("identity: list OAuth connections: %w", err)
	}
	return connections, nil
}

// CheckOAuthConnection verifies a connection for authentication: unrevoked,
// unexpired, its user enabled and still a member of its active team.
// Removing a member leaves the connection unusable, not revoked: rejoining
// before it expires restores it. Adapters use OAuthConnection for
// owner-facing management reads.
func (s *Service) CheckOAuthConnection(ctx context.Context, id string) (OAuthConnection, error) {
	q := s.oauthQuery(ctx)
	c, err := s.getOAuthConnection(ctx, q, id)
	if err != nil {
		return OAuthConnection{}, err
	}
	now := s.clock()
	if !c.RevokedAt.IsZero() || !now.Before(c.ExpiresAt) || !now.Before(c.AbsoluteExpiresAt) || !c.InTeam {
		return OAuthConnection{}, ErrNotFound
	}
	user, err := getUser(ctx, q, c.UserID)
	if err != nil {
		return OAuthConnection{}, err
	}
	if user.Disabled {
		return OAuthConnection{}, ErrNotFound
	}
	return c, nil
}

// RefreshOAuthConnection extends idle expiry, capped at the original absolute
// deadline. Access-token authentication must never call this method.
func (s *Service) RefreshOAuthConnection(ctx context.Context, id string) (OAuthConnection, error) {
	var c OAuthConnection
	err := s.oauthOp(ctx, func(ctx context.Context) error {
		var err error
		c, err = s.CheckOAuthConnection(ctx, id)
		if err != nil {
			return err
		}
		now := s.clock()
		c.ExpiresAt = now.Add(OAuthRefreshIdle)
		if c.ExpiresAt.After(c.AbsoluteExpiresAt) {
			c.ExpiresAt = c.AbsoluteExpiresAt
		}
		c.LastUsedAt = now
		if _, err := s.oauthQuery(ctx).ExecContext(ctx, `UPDATE oauth_connections SET expires_at = $1, last_used_at = $2 WHERE id = $3`,
			s.db.TimeArg(c.ExpiresAt), s.db.TimeArg(now), id); err != nil {
			return fmt.Errorf("identity: refresh OAuth connection: %w", err)
		}
		return nil
	})
	if err != nil {
		return OAuthConnection{}, err
	}
	return c, nil
}

// TouchOAuthConnection records activity at most once per minute, without renewing
// refresh idle expiry. It always checks revocation and enabled account status.
// The check runs on the read pool; only a due touch opens a write transaction.
func (s *Service) TouchOAuthConnection(ctx context.Context, id string) error {
	c, err := s.CheckOAuthConnection(ctx, id)
	if err != nil || touchedRecently(c, s.clock()) {
		return err
	}
	return s.oauthOp(ctx, func(ctx context.Context) error {
		c, err := s.CheckOAuthConnection(ctx, id)
		if err != nil {
			return err
		}
		now := s.clock()
		if touchedRecently(c, now) {
			return nil
		}
		if _, err := s.oauthQuery(ctx).ExecContext(ctx, `UPDATE oauth_connections SET last_used_at = $1 WHERE id = $2`, s.db.TimeArg(now), id); err != nil {
			return fmt.Errorf("identity: touch OAuth connection: %w", err)
		}
		return nil
	})
}

func touchedRecently(c OAuthConnection, now time.Time) bool {
	return !c.LastUsedAt.IsZero() && now.Sub(c.LastUsedAt) < time.Minute
}

// RevokeOAuthConnection revokes only the owner's grant and forgets client consent.
func (s *Service) RevokeOAuthConnection(ctx context.Context, userID, id string) error {
	if err := requireUser(userID); err != nil {
		return err
	}
	return s.oauthOp(ctx, func(ctx context.Context) error {
		if _, err := s.OAuthConnection(ctx, userID, id); err != nil {
			return err
		}
		return s.revokeOAuthConnection(ctx, s.oauthQuery(ctx), id, s.clock())
	})
}

func (s *Service) revokeOAuthConnection(ctx context.Context, q querier, id string, now time.Time) error {
	c, err := s.getOAuthConnection(ctx, q, id)
	if err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `UPDATE oauth_connections SET revoked_at = $1 WHERE id = $2 AND revoked_at IS NULL`, s.db.TimeArg(now), id); err != nil {
		return fmt.Errorf("identity: revoke OAuth connection: %w", err)
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM oauth_consents WHERE user_id = $1 AND team_id = $2 AND client_id = $3`, c.UserID, c.TeamID, c.ClientID); err != nil {
		return fmt.Errorf("identity: forget OAuth consent: %w", err)
	}
	return nil
}

func (s *Service) revokeUserOAuthConnections(ctx context.Context, q querier, userID string, now time.Time) error {
	if _, err := q.ExecContext(ctx, `UPDATE oauth_connections SET revoked_at = $1 WHERE user_id = $2 AND revoked_at IS NULL`, s.db.TimeArg(now), userID); err != nil {
		return fmt.Errorf("identity: revoke user's OAuth connections: %w", err)
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM oauth_consents WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("identity: forget user's OAuth consent: %w", err)
	}
	return nil
}

// RememberOAuthConsent remembers exactly the supported permission set for
// one team, bounded by the newest active grant's absolute deadline in that
// team. Create the connection first.
func (s *Service) RememberOAuthConsent(ctx context.Context, userID, teamID, clientID string, scopes []string) error {
	if err := requireUser(userID); err != nil {
		return err
	}
	if err := requireTeam(teamID); err != nil {
		return err
	}
	if err := validOAuthScope(scopes); err != nil {
		return err
	}
	return s.oauthOp(ctx, func(ctx context.Context) error {
		q := s.oauthQuery(ctx)
		now := s.clock()
		var expiry time.Time
		if err := q.QueryRowContext(ctx, `SELECT max(c.absolute_expires_at) FROM oauth_connections c JOIN users u ON u.id = c.user_id
			WHERE c.user_id = $1 AND c.client_id = $2 AND c.scopes = $3 AND c.revoked_at IS NULL AND u.disabled_at IS NULL
			AND c.expires_at > $4 AND c.absolute_expires_at > $4 AND c.team_id = $5`, userID, clientID, ScopeMCP, s.db.TimeArg(now), teamID).Scan(store.ScanTime(&expiry)); err != nil {
			return fmt.Errorf("identity: find OAuth consent grant: %w", err)
		}
		if expiry.IsZero() {
			return ErrNotFound
		}
		if _, err := q.ExecContext(ctx, `INSERT INTO oauth_consents (user_id, team_id, client_id, scopes, expires_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (user_id, team_id, client_id, scopes) DO UPDATE SET expires_at = excluded.expires_at`,
			userID, teamID, clientID, ScopeMCP, s.db.TimeArg(expiry)); err != nil {
			return fmt.Errorf("identity: remember OAuth consent: %w", err)
		}
		return nil
	})
}

// HasOAuthConsent reports only this owner's unexpired remembered permission
// set for teamID, while the owner is enabled and a member of that active
// team.
func (s *Service) HasOAuthConsent(ctx context.Context, userID, teamID, clientID string, scopes []string) (bool, error) {
	if err := requireUser(userID); err != nil {
		return false, err
	}
	if err := requireTeam(teamID); err != nil {
		return false, err
	}
	if err := validOAuthScope(scopes); err != nil {
		return false, err
	}
	var count int
	err := s.oauthQuery(ctx).QueryRowContext(ctx, `SELECT count(*) FROM oauth_consents c JOIN users u ON u.id = c.user_id
		JOIN team_members m ON m.team_id = c.team_id AND m.user_id = c.user_id
		JOIN teams t ON t.id = c.team_id
		WHERE c.user_id = $1 AND c.team_id = $2 AND c.client_id = $3 AND c.scopes = $4 AND c.expires_at > $5
		AND u.disabled_at IS NULL AND `+s.activeTeam("t"),
		userID, teamID, clientID, ScopeMCP, s.db.TimeArg(s.clock())).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("identity: check OAuth consent: %w", err)
	}
	return count != 0, nil
}
