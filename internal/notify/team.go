package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/flexdinesh/arto/internal/store"
)

// teamMember is a boolean SQL condition: userExpr is a current member of
// teamExpr (ADR 0042 membership join; the user's enabled state is checked
// by the caller's users join).
func teamMember(teamExpr, userExpr string) string {
	return `EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = ` + teamExpr + ` AND tm.user_id = ` + userExpr + `)`
}

// publishPushOn is a boolean SQL condition: userExpr has not turned team
// publishes off for teamExpr (no row is on).
func publishPushOn(teamExpr, userExpr string) string {
	return `NOT EXISTS (SELECT 1 FROM team_notification_preferences np
		WHERE np.team_id = ` + teamExpr + ` AND np.user_id = ` + userExpr + ` AND NOT np.publish_push)`
}

// teamPublishedTx queues, in tx, a notification about the team-visible p to
// each live device of p's team's other current, enabled members with team
// publishes on. Each delivery carries the team, so the worker skips a
// recipient removed, disabled or opted out before it runs.
func (s *Service) teamPublishedTx(ctx context.Context, tx *store.WriteTx, p Post) error {
	now := s.clock()
	ids, err := subscriptionIDs(ctx, tx, `SELECT ps.id `+live("$1")+` AND ps.user_id <> $2 AND `+
		teamMember("$3", "ps.user_id")+` AND `+publishPushOn("$3", "ps.user_id"),
		[]any{s.db.TimeArg(now), p.AuthorID, p.TeamID})
	if err != nil {
		return fmt.Errorf("notify: team recipients: %w", err)
	}
	if len(ids) == 0 {
		return nil
	}
	var author, team string
	if err := tx.QueryRowContext(ctx, `SELECT u.display_name, t.name FROM users u JOIN teams t ON t.id = $2 WHERE u.id = $1`,
		p.AuthorID, p.TeamID).Scan(&author, &team); err != nil {
		return fmt.Errorf("notify: team publish names: %w", err)
	}
	m := message{Type: "post", Title: postMessage(p).Title, Body: truncate(author+" published in "+team, bodyRunes), URL: p.URL}
	payload, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("notify: encode message: %w", err)
	}
	return s.enqueueIDs(ctx, tx, ids, payload, now, p.TeamID)
}

// memberPreference reads the user's team publishes choice for teamID (no
// row is on). It is ErrNotFound unless the user is an enabled member.
const memberPreference = `SELECT coalesce((SELECT np.publish_push FROM team_notification_preferences np
		WHERE np.team_id = $1 AND np.user_id = $2), true)
	FROM team_members tm JOIN users u ON u.id = tm.user_id AND u.disabled_at IS NULL
	WHERE tm.team_id = $1 AND tm.user_id = $2`

func (s *Service) requireTeams(userID, teamID string) error {
	if err := requireUser(userID); err != nil {
		return err
	}
	if err := requireTeam(teamID); err != nil {
		return err
	}
	if !s.teams {
		return ErrNotFound
	}
	return nil
}

// TeamPublishes reports whether the user's devices get notifications when
// the team's other members publish (on unless they turned it off). It is
// ErrNotFound for a team the user is not an enabled member of, and while
// teams are off.
func (s *Service) TeamPublishes(ctx context.Context, userID, teamID string) (bool, error) {
	if err := s.requireTeams(userID, teamID); err != nil {
		return false, err
	}
	var on bool
	err := s.db.Read.QueryRowContext(ctx, memberPreference, teamID, userID).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, fmt.Errorf("notify: read team publishes: %w", err)
	}
	return on, nil
}

// SetTeamPublishes turns notifications about the team's other members'
// publishes on or off for the user. The choice outlives a removal: a
// rejoin restores it. ErrNotFound as for TeamPublishes.
func (s *Service) SetTeamPublishes(ctx context.Context, userID, teamID string, on bool) error {
	if err := s.requireTeams(userID, teamID); err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *store.WriteTx) error {
		var current bool
		err := tx.QueryRowContext(ctx, memberPreference, teamID, userID).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("notify: check team membership: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO team_notification_preferences (team_id, user_id, publish_push, updated_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (team_id, user_id) DO UPDATE SET publish_push = excluded.publish_push, updated_at = excluded.updated_at`,
			teamID, userID, on, s.db.TimeArg(s.clock())); err != nil {
			return fmt.Errorf("notify: set team publishes: %w", err)
		}
		return nil
	})
}
