package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The product modes a database can be claimed for. The installation record
// has the same shape on both engines; a database is claimed once, on first
// start, and never changes mode (ADR 0023).
const (
	ModeLocal    = "local"
	ModeDeployed = "deployed"
)

// ErrModeConflict reports a database already claimed for the other mode.
var ErrModeConflict = errors.New("persisted instance mode conflicts")

// LocalOwner is the credential-free owner of a local-mode installation and
// TeamID its installation team.
type LocalOwner struct {
	ID          string
	DisplayName string
	TeamID      string
}

type installation struct {
	mode     sql.NullString
	ownerID  sql.NullString
	complete bool
}

func readInstallation(ctx context.Context, tx *WriteTx) (installation, error) {
	var in installation
	err := tx.QueryRowContext(ctx, `SELECT mode, owner_id, bootstrap_complete
		FROM installation WHERE id = 1`).Scan(&in.mode, &in.ownerID, &in.complete)
	if err != nil {
		return installation{}, fmt.Errorf("read persisted instance mode: %w", err)
	}
	return in, nil
}

func modeConflict(persisted, requested string) error {
	return fmt.Errorf("%w: the database is in %s mode and cannot serve %s mode", ErrModeConflict, persisted, requested)
}

// ClaimDeployed records deployed mode on an unclaimed database, or verifies
// it on a deployed one. A local database returns ErrModeConflict. The web app
// calls it before any other write.
func (db *DB) ClaimDeployed(ctx context.Context) error {
	err := db.Tx(ctx, func(tx *WriteTx) error {
		in, err := readInstallation(ctx, tx)
		if err != nil {
			return err
		}
		switch {
		case !in.mode.Valid:
			_, err := tx.ExecContext(ctx, `UPDATE installation
				SET mode = $1, bootstrap_complete = $2 WHERE id = 1`, ModeDeployed, true)
			if err != nil {
				return fmt.Errorf("record deployed mode: %w", err)
			}
			return nil
		case in.mode.String != ModeDeployed:
			return modeConflict(in.mode.String, ModeDeployed)
		case !in.complete:
			return errors.New("deployed installation is not marked complete")
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: claim deployed mode: %w", err)
	}
	return nil
}

// BootstrapLocal returns the persisted local owner, or claims an unclaimed
// database for local mode: it creates the owner and the default team, runs
// seed and marks the installation complete in one transaction. Seed runs only
// on first boot. A deployed database returns ErrModeConflict.
func (db *DB) BootstrapLocal(ctx context.Context, seed func(*WriteTx, LocalOwner) error) (LocalOwner, error) {
	var owner LocalOwner
	err := db.Tx(ctx, func(tx *WriteTx) error {
		in, err := readInstallation(ctx, tx)
		if err != nil {
			return err
		}
		if in.mode.Valid && in.mode.String != ModeLocal {
			return modeConflict(in.mode.String, ModeLocal)
		}
		if in.complete {
			if !in.ownerID.Valid || in.ownerID.String == "" {
				return errors.New("completed local installation is missing its owner")
			}
			if err := tx.QueryRowContext(ctx, `SELECT u.id, u.display_name, COALESCE(i.team_id, '')
				FROM installation i JOIN users u ON u.id = i.owner_id WHERE i.id = 1`).Scan(&owner.ID, &owner.DisplayName, &owner.TeamID); err != nil {
				return fmt.Errorf("read local owner: %w", err)
			}
			if owner.TeamID == "" {
				return errors.New("completed local installation is missing its team")
			}
			return nil
		}
		if in.mode.Valid || in.ownerID.Valid {
			return errors.New("incomplete local installation already has a mode or owner")
		}

		owner = LocalOwner{ID: strings.ToLower(rand.Text()), DisplayName: "Local owner"}
		now := db.TimeArg(time.Now())
		// The owner has no email: it signs in through the OS user, not an
		// account. It owns the installation.
		if _, err := tx.ExecContext(ctx, `INSERT INTO users (id, display_name, role, created_at, updated_at)
			VALUES ($1, $2, 'admin', $3, $4)`, owner.ID, owner.DisplayName, now, now); err != nil {
			return fmt.Errorf("create local owner: %w", err)
		}
		if err := JoinDefaultTeam(ctx, tx, owner.ID, TeamRoleAdmin); err != nil {
			return err
		}
		owner.TeamID = DefaultTeamID
		if err := seed(tx, owner); err != nil {
			return fmt.Errorf("seed local content: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE installation
			SET mode = $1, owner_id = $2, bootstrap_complete = $3 WHERE id = 1`, ModeLocal, owner.ID, true); err != nil {
			return fmt.Errorf("mark local bootstrap complete: %w", err)
		}
		return nil
	})
	if err != nil {
		return LocalOwner{}, fmt.Errorf("store: bootstrap local: %w", err)
	}
	return owner, nil
}
