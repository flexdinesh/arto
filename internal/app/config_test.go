package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/backends"
	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/store/storetest"
	"github.com/flexdinesh/arto/internal/testkit"
)

// deployedConfig is a deployed configuration on the Postgres database at url
// with a fresh files directory.
func deployedConfig(t testing.TB, addr, url, baseURL, siteName string) config.Config {
	return deployedConfigOn(t, addr, postgresData(url), baseURL, siteName)
}

// deployedConfigOn is a deployed configuration on data with a fresh files
// directory.
func deployedConfigOn(t testing.TB, addr string, data config.Data, baseURL, siteName string) config.Config {
	return config.Config{
		Path: "/etc/arto/config.toml", Mode: config.ModeDeployed, BaseURL: baseURL,
		Server: config.Server{Addr: addr}, Site: config.Site{Name: siteName},
		Storage: config.Storage{
			Data:  data,
			Files: config.Files{Backend: config.FilesFilesystem, Path: filepath.Join(t.TempDir(), "files")},
		},
	}
}

func postgresData(url string) config.Data {
	return config.Data{Backend: config.DataPostgres, URL: config.NewSecret(url), MaxConns: config.DefaultMaxConns}
}

// sqliteData is [storage.data] on a fresh, migrated SQLite file in an
// owner-only directory (storetest.SQLitePath).
func sqliteData(t testing.TB) config.Data {
	return config.Data{Backend: config.DataSQLite, Path: storetest.SQLitePath(t)}
}

// eachDeployedData runs fn as parallel subtests "postgres" and "sqlite", each
// with deployed [storage.data] on a fresh database of that engine.
func eachDeployedData(t *testing.T, fn func(t *testing.T, data config.Data)) {
	t.Helper()
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		fn(t, postgresData(storetest.URL(t)))
	})
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		fn(t, sqliteData(t))
	})
}

// deployedKit is a testkit env on a deployed app's open backends b, of the
// engine data names.
func deployedKit(t testing.TB, data config.Data, b *backends.Backends, o testkit.Options) *testkit.Env {
	t.Helper()
	o.Backends = b
	if data.Backend == config.DataSQLite {
		return testkit.NewDeployedSQLite(t, o)
	}
	return testkit.New(t, o)
}

// testMedia is a media service on db with a fresh in-memory blob store and
// an unstarted queue (newQueue: jobs.NewPostgres or jobs.NewSQLite).
func testMedia(t testing.TB, db *store.DB, newQueue func(*store.DB, jobs.Options) (*jobs.Queue, error)) *media.Service {
	t.Helper()
	blobs := blob.OpenMemory()
	t.Cleanup(func() { _ = blobs.Close() })
	q, err := newQueue(db, jobs.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return media.NewService(db, media.Options{Blobs: blobs, Jobs: q, RetainBlobs: db.HasUpgradeSnapshots})
}

// localConfig is a local configuration on the SQLite file at path.
func localConfig(path string) config.Config {
	return config.Config{
		Path: filepath.Join(filepath.Dir(path), config.LocalFile), Mode: config.ModeLocal,
		Storage: config.Storage{
			Data:  config.Data{Backend: config.DataSQLite, Path: path},
			Files: config.Files{Backend: config.FilesFilesystem, Path: filepath.Join(filepath.Dir(path), "files")},
		},
	}
}

// Deployed mode runs on either engine: New claims a fresh database for
// deployed mode, persists it, and serves a ready app; a restart verifies it.
func TestDeployedOnEachEngine(t *testing.T) {
	t.Parallel()
	eachDeployedData(t, func(t *testing.T, data config.Data) {
		ctx := t.Context()
		cfg := deployedConfigOn(t, "127.0.0.1:0", data, "http://localhost", "t")
		if err := CheckDeployed(cfg); err != nil {
			t.Fatalf("CheckDeployed = %v", err)
		}
		for range 2 {
			a, err := New(ctx, cfg, "test", slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatalf("New = %v", err)
			}
			rec := httptest.NewRecorder()
			a.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost/readyz", nil))
			if rec.Code != http.StatusOK {
				t.Errorf("GET /readyz = %d, want 200", rec.Code)
			}
			wantCount(t, a.backends.DB, "SELECT count(*) FROM installation WHERE mode = 'deployed'", 1)
			wantCount(t, a.backends.DB, "SELECT count(*) FROM installation", 1)
			a.Close()
		}
	})
}

// [teams] enabled is a deployed capability that no route serves yet: local
// composition refuses it before opening anything, and a deployed app with
// it on logs it, turns on identity's team operations and adds only the team
// pages: signed out, /t/{slug}/settings goes to login instead of the 404 (Admin
// sends everyone signed out to login either way), and nothing else changes.
func TestTeamsConfig(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "data", "arto.db")
	cfg := localConfig(path)
	cfg.Teams.Enabled = true
	if err := CheckLocal(cfg); !errors.Is(err, config.ErrLocalTeams) {
		t.Errorf("CheckLocal = %v, want ErrLocalTeams", err)
	}
	if handler, cleanup, err := OpenLocal(t.Context(), cfg, LocalOptions{}); !errors.Is(err, config.ErrLocalTeams) || handler != nil || cleanup != nil {
		t.Fatalf("OpenLocal with teams = %v", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("OpenLocal with teams created the data directory: %v", err)
	}

	paths := []string{"/", "/readyz", "/login", "/settings", "/admin", "/teams", "/t/default/settings", "/admin/teams"}
	answers := map[bool][]string{}
	for _, on := range []bool{false, true} {
		cfg := deployedConfigOn(t, "127.0.0.1:0", sqliteData(t), "http://localhost", "t")
		cfg.Teams.Enabled = on
		if err := CheckDeployed(cfg); err != nil {
			t.Fatalf("CheckDeployed = %v", err)
		}
		var logs lockedBuffer
		a, err := New(t.Context(), cfg, "test", slog.New(slog.NewJSONHandler(&logs, nil)))
		if err != nil {
			t.Fatalf("New = %v", err)
		}
		t.Cleanup(func() { a.Close() })
		if _, err := a.ids.TeamRoster(t.Context(), "nobody", "nowhere"); errors.Is(err, identity.ErrTeamsDisabled) == on {
			t.Errorf("teams %v: identity TeamRoster = %v", on, err)
		}
		if want := `"msg":"teams configuration","enabled":` + strconv.FormatBool(on); !strings.Contains(logs.String(), want) {
			t.Errorf("startup log lacks %s:\n%s", want, logs.String())
		}
		for _, p := range paths {
			rec := httptest.NewRecorder()
			a.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost"+p, nil))
			answers[on] = append(answers[on], fmt.Sprintf("%s %d %s", p, rec.Code, rec.Header().Get("Location")))
		}
	}
	want := slices.Clone(answers[false])
	i := slices.Index(want, "/t/default/settings 404 ")
	if i < 0 {
		t.Fatalf("teams off: /t/default/settings is not the 404: %q", want)
	}
	want[i] = "/t/default/settings 303 /login?next=%2Ft%2Fdefault%2Fsettings"
	if !slices.Equal(want, answers[true]) {
		t.Errorf("teams changed responses:\noff %q\non  %q", answers[false], answers[true])
	}
}

// A SQLite database already claimed by local mode refuses deployed mode
// before writing any deployed state. The reverse is
// TestLocalPersistedModeMismatch.
func TestDeployedOnLocalSQLite(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	data := sqliteData(t)
	_, closeLocal, err := OpenLocal(ctx, localConfig(data.Path), LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	closeLocal()
	_, err = New(ctx, deployedConfigOn(t, "127.0.0.1:0", data, "http://localhost", "t"), "test", slog.New(slog.DiscardHandler))
	if !errors.Is(err, store.ErrModeConflict) || !strings.Contains(err.Error(), "the database is in local mode and cannot serve deployed mode") {
		t.Fatalf("deployed start on a local SQLite database = %v", err)
	}
	db, err := store.OpenSQLite(ctx, data.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	wantCount(t, db, "SELECT count(*) FROM installation WHERE mode = 'local'", 1)
	wantCount(t, db, `SELECT (SELECT count(*) FROM setup_token) + (SELECT count(*) FROM push_keys)
		+ (SELECT count(*) FROM oauth_keys)`, 0)
}

// Local mode accepts Postgres: it opens the configured database (here an
// unreachable one) without leaking its password.
func TestLocalPostgresAccepted(t *testing.T) {
	t.Parallel()
	localPostgres := localConfig(filepath.Join(t.TempDir(), "local", "arto.db"))
	localPostgres.Storage.Data = config.Data{Backend: config.DataPostgres,
		URL: config.NewSecret("postgres://arto:hunter2-secret@127.0.0.1:1/arto?connect_timeout=1"), MaxConns: 10}
	if err := CheckLocal(localPostgres); err != nil {
		t.Errorf("CheckLocal(local + postgres) = %v", err)
	}
	handler, closeDB, err := OpenLocal(t.Context(), localPostgres, LocalOptions{})
	if err == nil || !strings.Contains(err.Error(), "open local store") || handler != nil || closeDB != nil {
		t.Fatalf("local + unreachable postgres: %v", err)
	}
	if strings.Contains(err.Error(), "hunter2-secret") {
		t.Errorf("error leaks the database password: %v", err)
	}
}

// Each entry point refuses the other mode's configuration.
func TestModeMismatch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	local := localConfig(filepath.Join(dir, "arto.db"))
	if _, err := New(context.Background(), local, "test", slog.New(slog.DiscardHandler)); err == nil ||
		!strings.Contains(err.Error(), "requires the local Arto service") {
		t.Errorf("New(local) = %v", err)
	}
	deployed := localConfig(filepath.Join(dir, "arto.db"))
	deployed.Mode = config.ModeDeployed
	if _, _, err := OpenLocal(t.Context(), deployed, LocalOptions{}); err == nil ||
		!strings.Contains(err.Error(), "conflicts with the local Arto service") {
		t.Errorf("OpenLocal(deployed) = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "arto.db")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("mode mismatch created the database: %v", err)
	}
	if err := CheckLocal(local); err != nil {
		t.Errorf("CheckLocal(local sqlite) = %v", err)
	}
}
