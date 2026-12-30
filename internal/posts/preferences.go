package posts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/flexdinesh/arto/internal/store"
)

// DefaultVisibility is the visibility the actor's new posts in its team get
// unless created with one: the actor's override in the team, else the
// team's default, while it is settable here; else private. A non-member
// gets ErrNotFound.
func (s *Service) DefaultVisibility(ctx context.Context, a Actor) (Visibility, error) {
	if err := requireActor(a); err != nil {
		return "", err
	}
	return s.defaultVisibility(ctx, s.db.Read, a)
}

// VisibilityOverride reports the actor's own default in its team, if set.
// A non-member gets ErrNotFound.
func (s *Service) VisibilityOverride(ctx context.Context, a Actor) (Visibility, bool, error) {
	if err := requireActor(a); err != nil {
		return "", false, err
	}
	if err := requireMember(ctx, s.db.Read, s.teams, a); err != nil {
		return "", false, err
	}
	var v string
	err := s.db.Read.QueryRowContext(ctx, `SELECT default_visibility FROM team_post_preferences WHERE team_id = $1 AND user_id = $2`,
		a.TeamID, a.UserID).Scan(&v)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("posts: read preferences: %w", err)
	}
	return Visibility(v), true, nil
}

// SetVisibilityOverride sets the actor's default for new posts in its team;
// existing posts keep theirs. v must be settable. A non-member gets
// ErrNotFound.
func (s *Service) SetVisibilityOverride(ctx context.Context, a Actor, v Visibility) error {
	if err := requireActor(a); err != nil {
		return err
	}
	if !s.settable(v) {
		return s.invalidVisibility()
	}
	return s.db.Tx(ctx, func(tx *store.WriteTx) error {
		if err := requireMember(ctx, tx, s.teams, a); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO team_post_preferences (team_id, user_id, default_visibility, updated_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (team_id, user_id) DO UPDATE SET default_visibility = excluded.default_visibility, updated_at = excluded.updated_at`,
			a.TeamID, a.UserID, string(v), s.db.TimeArg(s.clock()))
		if err != nil {
			return fmt.Errorf("posts: set preferences: %w", err)
		}
		return nil
	})
}

// ClearVisibilityOverride drops the actor's default in its team, so new
// posts get the team's. A non-member gets ErrNotFound.
func (s *Service) ClearVisibilityOverride(ctx context.Context, a Actor) error {
	if err := requireActor(a); err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *store.WriteTx) error {
		if err := requireMember(ctx, tx, s.teams, a); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM team_post_preferences WHERE team_id = $1 AND user_id = $2`,
			a.TeamID, a.UserID); err != nil {
			return fmt.Errorf("posts: clear preferences: %w", err)
		}
		return nil
	})
}

// defaultVisibility is the visibility of the actor's new posts: the
// override, else the team's default, clamped to SettableVisibilities (else
// private).
func (s *Service) defaultVisibility(ctx context.Context, q querier, a Actor) (Visibility, error) {
	if err := requireMember(ctx, q, s.teams, a); err != nil {
		return "", err
	}
	var v string
	err := q.QueryRowContext(ctx, `SELECT COALESCE((SELECT default_visibility FROM team_post_preferences
		WHERE team_id = $1 AND user_id = $2), t.default_visibility) FROM teams t WHERE t.id = $1`,
		a.TeamID, a.UserID).Scan(&v)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", ErrNotFound
	case err != nil:
		return "", fmt.Errorf("posts: read preferences: %w", err)
	case s.settable(Visibility(v)):
		return Visibility(v), nil
	}
	return VisibilityPrivate, nil
}
