package store_test

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

var storeEpoch = time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)

func count(t *testing.T, db *store.DB, query string) int {
	t.Helper()
	var n int
	if err := db.Read.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func seedCounter(n *int) func(*store.WriteTx, store.LocalOwner) error {
	return func(*store.WriteTx, store.LocalOwner) error {
		*n++
		return nil
	}
}

func TestDeployedClaimRefusesLocal(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := t.Context()
		if n := count(t, db, "SELECT count(*) FROM installation WHERE mode IS NULL AND owner_id IS NULL AND NOT bootstrap_complete"); n != 1 {
			t.Fatal("fresh database is already claimed")
		}
		for range 2 {
			if err := db.ClaimDeployed(ctx); err != nil {
				t.Fatalf("ClaimDeployed: %v", err)
			}
		}
		if n := count(t, db, "SELECT count(*) FROM installation WHERE mode = 'deployed' AND owner_id IS NULL AND bootstrap_complete"); n != 1 {
			t.Fatal("deployed claim not recorded")
		}
		seeds := 0
		_, err := db.BootstrapLocal(ctx, seedCounter(&seeds))
		if !errors.Is(err, store.ErrModeConflict) {
			t.Fatalf("BootstrapLocal on deployed = %v, want ErrModeConflict", err)
		}
		if seeds != 0 || count(t, db, "SELECT count(*) FROM users") != 0 {
			t.Fatalf("conflicting bootstrap wrote: seeds %d", seeds)
		}
	})
}

func TestLocalBootstrapRefusesDeployed(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := t.Context()
		seeds := 0
		owner, err := db.BootstrapLocal(ctx, seedCounter(&seeds))
		if err != nil || owner.ID == "" || owner.DisplayName != "Local owner" {
			t.Fatalf("first bootstrap = %+v, %v", owner, err)
		}
		again, err := db.BootstrapLocal(ctx, seedCounter(&seeds))
		if err != nil || again != owner || seeds != 1 {
			t.Fatalf("restart = %+v, %v (seeds %d), want %+v once", again, err, seeds, owner)
		}
		if n := count(t, db, `SELECT count(*) FROM installation i JOIN users u ON u.id = i.owner_id
			WHERE i.mode = 'local' AND i.bootstrap_complete AND u.email IS NULL AND u.email_normalized IS NULL
			AND u.role = 'admin' AND u.disabled_at IS NULL`); n != 1 {
			t.Fatal("local owner is not the credential-free installation admin")
		}
		if err := db.ClaimDeployed(ctx); !errors.Is(err, store.ErrModeConflict) {
			t.Fatalf("ClaimDeployed on local = %v, want ErrModeConflict", err)
		}
		if n := count(t, db, "SELECT count(*) FROM installation WHERE mode = 'local'"); n != 1 {
			t.Fatal("conflicting claim changed the mode")
		}
	})
}

func TestMissingInstallationFailsBothClaims(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		if _, err := db.Write.ExecContext(t.Context(), "DELETE FROM installation"); err != nil {
			t.Fatal(err)
		}
		if err := db.ClaimDeployed(t.Context()); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("ClaimDeployed = %v, want no rows", err)
		}
		if _, err := db.BootstrapLocal(t.Context(), seedCounter(new(int))); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("BootstrapLocal = %v, want no rows", err)
		}
	})
}

// Concurrent first starts in both modes: exactly one mode wins and every
// start in the other mode fails with ErrModeConflict.
func TestConcurrentClaims(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		const n = 8
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				if i%2 == 0 {
					errs[i] = db.ClaimDeployed(ctx)
					return
				}
				_, errs[i] = db.BootstrapLocal(ctx, seedCounter(new(int)))
			})
		}
		wg.Wait()
		var mode string
		if err := db.Read.QueryRowContext(ctx, "SELECT mode FROM installation WHERE bootstrap_complete").Scan(&mode); err != nil {
			t.Fatal(err)
		}
		for i, err := range errs {
			winner := (i%2 == 0) == (mode == store.ModeDeployed)
			if winner && err != nil {
				t.Errorf("start %d in winning mode %s: %v", i, mode, err)
			}
			if !winner && !errors.Is(err, store.ErrModeConflict) {
				t.Errorf("start %d in losing mode: %v, want ErrModeConflict", i, err)
			}
		}
		wantUsers := 0
		if mode == store.ModeLocal {
			wantUsers = 1
		}
		if got := count(t, db, "SELECT count(*) FROM users"); got != wantUsers {
			t.Errorf("users = %d, want %d in %s mode", got, wantUsers, mode)
		}
	})
}

// The installation and users constraints are the same on both engines.
func TestInstallationAndUserConstraints(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := t.Context()
		at := db.TimeArg(storeEpoch)
		if _, err := db.Write.ExecContext(ctx, `INSERT INTO users (id, display_name, created_at, updated_at)
			VALUES ('owner', 'Owner', $1, $1)`, at); err != nil {
			t.Fatal(err)
		}
		for name, q := range map[string]string{
			"deployed with owner":     "UPDATE installation SET mode = 'deployed', owner_id = 'owner'",
			"owner without mode":      "UPDATE installation SET owner_id = 'owner'",
			"complete without mode":   "UPDATE installation SET bootstrap_complete = true",
			"local complete no owner": "UPDATE installation SET mode = 'local', bootstrap_complete = true",
			"unknown mode":            "UPDATE installation SET mode = 'hosted'",
			"second installation":     "INSERT INTO installation (id) VALUES (2)",
			"email without normal":    "UPDATE users SET email = 'a@example.com'",
			"normal without email":    "UPDATE users SET email_normalized = 'a@example.com'",
			"unknown role":            "UPDATE users SET role = 'owner'",
			"missing role":            "UPDATE users SET role = NULL",
		} {
			if _, err := db.Write.ExecContext(ctx, q); err == nil {
				t.Errorf("%s: accepted %s", name, q)
			}
		}
		if _, err := db.Write.ExecContext(ctx, `INSERT INTO users (id, display_name, email, email_normalized, role, created_at, updated_at)
			VALUES ('a', 'A', 'A@example.com', 'a@example.com', 'admin', $1, $1),
			       ('b', 'B', NULL, NULL, 'member', $1, $1)`, at); err != nil {
			t.Fatalf("valid account and credential-free owner: %v", err)
		}
		if _, err := db.Write.ExecContext(ctx, `INSERT INTO users (id, display_name, email, email_normalized, created_at, updated_at)
			VALUES ('c', 'C', 'a@example.com', 'a@example.com', $1, $1)`, at); !store.IsUniqueViolation(err) {
			t.Errorf("duplicate normalized email = %v, want unique violation", err)
		}
		if n := count(t, db, "SELECT count(*) FROM users WHERE role = 'member' AND id IN ('owner', 'b')"); n != 2 {
			t.Errorf("users default to members: %d of 2", n)
		}
	})
}
