package app

import (
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/store/storetest"
)

// localPostgresConfig is a local configuration on the Postgres database at url.
func localPostgresConfig(t *testing.T, url string) config.Config {
	cfg := localConfig(filepath.Join(t.TempDir(), "arto.db"))
	cfg.Storage.Data = config.Data{Backend: config.DataPostgres, URL: config.NewSecret(url), MaxConns: config.DefaultMaxConns}
	return cfg
}

// Local mode on Postgres claims a fresh database on first boot, seeds it once
// and reuses the same owner on restart; the deployed web app then refuses it.
func TestLocalModeOnPostgres(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	url := storetest.URL(t)
	cfg := localPostgresConfig(t, url)
	db, err := store.Open(ctx, url, store.Options{MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	wantCount(t, db, "SELECT count(*) FROM installation WHERE mode IS NULL AND NOT bootstrap_complete", 1)

	t.Run("concurrent first boot", func(t *testing.T) {
		for range 4 {
			t.Run("open", func(t *testing.T) {
				t.Parallel()
				_, closeDB, err := OpenLocal(t.Context(), cfg, LocalOptions{})
				if err != nil {
					t.Fatal(err)
				}
				closeDB()
			})
		}
	})
	var ownerID string
	if err := db.Read.QueryRowContext(ctx, `SELECT i.owner_id FROM installation i JOIN users u ON u.id = i.owner_id
		WHERE i.mode = 'local' AND i.bootstrap_complete AND u.email IS NULL AND u.role = 'admin'`).Scan(&ownerID); err != nil {
		t.Fatalf("local owner after first boot: %v", err)
	}
	wantCount(t, db, "SELECT count(*) FROM users", 1)
	wantCount(t, db, "SELECT count(*) FROM posts WHERE title = 'Welcome to Arto'", 1)
	// No override row: new local posts are private by the rule.
	wantCount(t, db, "SELECT count(*) FROM team_post_preferences", 0)

	svc := posts.NewService(db, posts.NewPostgresIndex(db), posts.Options{})
	page, err := svc.Search(ctx, posts.SearchQuery{Actor: posts.Actor{UserID: ownerID, TeamID: store.DefaultTeamID}, Q: "terminal"})
	if err != nil || len(page.Hits) != 1 {
		t.Fatalf("welcome search = %+v, %v", page, err)
	}

	_, closeDB, err := OpenLocal(ctx, cfg, LocalOptions{})
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	closeDB()
	wantCount(t, db, "SELECT count(*) FROM users", 1)
	wantCount(t, db, "SELECT count(*) FROM posts", 1)
	var restartedOwner string
	if err := db.Read.QueryRowContext(ctx, "SELECT owner_id FROM installation WHERE mode = 'local'").Scan(&restartedOwner); err != nil || restartedOwner != ownerID {
		t.Fatalf("restart owner = %q, want %q (%v)", restartedOwner, ownerID, err)
	}

	deployed := deployedConfig(t, "127.0.0.1:0", url, "http://localhost", "t")
	if _, err := New(ctx, deployed, "test", slog.New(slog.DiscardHandler)); !errors.Is(err, store.ErrModeConflict) ||
		!strings.Contains(err.Error(), "the database is in local mode and cannot serve deployed mode") {
		t.Fatalf("deployed start on a local database = %v", err)
	}
	wantCount(t, db, `SELECT (SELECT count(*) FROM setup_token) + (SELECT count(*) FROM push_keys)
		+ (SELECT count(*) FROM oauth_keys)`, 0)
	wantCount(t, db, "SELECT count(*) FROM installation WHERE mode = 'local'", 1)
}

// A Postgres database claimed by the deployed web app refuses local mode
// before seeding anything.
func TestLocalModeOnDeployedPostgres(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	url := storetest.URL(t)
	db, err := store.Open(ctx, url, store.Options{MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.ClaimDeployed(ctx); err != nil {
		t.Fatal(err)
	}
	handler, closeDB, err := OpenLocal(ctx, localPostgresConfig(t, url), LocalOptions{})
	if !errors.Is(err, store.ErrModeConflict) || !strings.Contains(err.Error(), "the database is in deployed mode and cannot serve local mode") ||
		handler != nil || closeDB != nil {
		t.Fatalf("local start on a deployed database = %v", err)
	}
	wantCount(t, db, "SELECT count(*) FROM users", 0)
	wantCount(t, db, "SELECT count(*) FROM posts", 0)
}
