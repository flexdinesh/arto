package store

import (
	"context"
	"fmt"
)

// DefaultTeamID is the id (and slug) of the installation's default team
// (ADR 0042): the team every account belongs to, recorded in
// installation.team_id. Migration 0010 creates it for existing databases,
// CreateInstallationTeam at setup and JoinDefaultTeam with the local owner.
const DefaultTeamID = "default"

// Team roles stored in team_members.role (ADR 0042).
const (
	TeamRoleAdmin  = "admin"
	TeamRoleMember = "member"
)

// JoinDefaultTeam adds the user, inserted earlier in tx, to the default team
// with role, creating the team and recording it on the installation when this
// is the first account. Only the local bootstrap and store tests use it;
// deployed setup uses CreateInstallationTeam. A second membership for the
// same user is a unique violation.
func JoinDefaultTeam(ctx context.Context, tx *WriteTx, userID, role string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO teams (id, slug, name, default_visibility, created_at, updated_at)
		SELECT $1, $1, 'Default team', 'private', created_at, created_at FROM users WHERE id = $2
		ON CONFLICT (id) DO NOTHING`, DefaultTeamID, userID); err != nil {
		return fmt.Errorf("store: create default team: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE installation SET team_id = $1
		WHERE id = 1 AND team_id IS NULL AND EXISTS (SELECT 1 FROM teams WHERE id = $1)`, DefaultTeamID); err != nil {
		return fmt.Errorf("store: record default team: %w", err)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at, updated_at)
		SELECT $1, id, $2, created_at, created_at FROM users WHERE id = $3`, DefaultTeamID, role, userID)
	if err != nil {
		return fmt.Errorf("store: join default team: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: join default team: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("store: join default team: user %q not found", userID)
	}
	return nil
}

// CreateInstallationTeam creates the installation team (id DefaultTeamID)
// named name with slug at setup, records it on the installation and makes
// userID, the first account inserted earlier in tx, its admin. A second call
// is a unique violation.
func CreateInstallationTeam(ctx context.Context, tx *WriteTx, userID, name, slug string) error {
	res, err := tx.ExecContext(ctx, `INSERT INTO teams (id, slug, name, default_visibility, created_at, updated_at)
		SELECT $1, $2, $3, 'private', created_at, created_at FROM users WHERE id = $4`, DefaultTeamID, slug, name, userID)
	if err != nil {
		return fmt.Errorf("store: create installation team: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("store: create installation team: %w", err)
	} else if n != 1 {
		return fmt.Errorf("store: create installation team: user %q not found", userID)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE installation SET team_id = $1 WHERE id = 1`, DefaultTeamID); err != nil {
		return fmt.Errorf("store: record installation team: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at, updated_at)
		SELECT $1, id, $2, created_at, created_at FROM users WHERE id = $3`, DefaultTeamID, TeamRoleAdmin, userID); err != nil {
		return fmt.Errorf("store: join installation team: %w", err)
	}
	return nil
}
