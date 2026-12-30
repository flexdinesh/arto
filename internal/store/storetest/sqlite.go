package storetest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/flexdinesh/arto/internal/store"
)

// OpenSQLite returns a fresh migrated database and its file path.
// Cleanup closes the pools before removing the private data directory.
func OpenSQLite(t testing.TB) (*store.DB, string) {
	t.Helper()
	path := SQLitePath(t)
	return OpenSQLitePath(t, path), path
}

// SQLitePath writes a copy of a migrated SQLite database to a fresh
// private directory and returns the file's path, for opening through
// store.OpenSQLite or a [storage.data] config. Migrations run once per test
// process into a template; each copy starts at the current schema, as a
// fresh database opened by this build would, without paying for the
// migrations again. Tests of migrating itself open an empty path instead.
func SQLitePath(t testing.TB) string {
	t.Helper()
	tmpl, err := sqliteTemplate()
	if err != nil {
		t.Fatalf("storetest: SQLite template: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "local")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("storetest: SQLite directory: %v", err)
	}
	path := filepath.Join(dir, "arto.db")
	if err := os.WriteFile(path, tmpl, 0o600); err != nil {
		t.Fatalf("storetest: copy SQLite template: %v", err)
	}
	return path
}

var sqliteTemplate = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "arto-sqlite-template-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "arto.db")
	db, err := store.OpenSQLite(context.Background(), path)
	if err != nil {
		return nil, err
	}
	// Closing the last connection checkpoints the WAL into the file.
	if err := db.Close(); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path + "-wal"); err == nil {
		return nil, fmt.Errorf("template WAL not checkpointed")
	}
	return os.ReadFile(path)
})

// OpenSQLitePath opens the SQLite database at path, closed on cleanup.
// Opening a path again gives another set of pools, as a restarted process has.
func OpenSQLitePath(t testing.TB, path string) *store.DB {
	t.Helper()
	db, err := store.OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatalf("storetest: open SQLite: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("storetest: close SQLite: %v", err)
		}
	})
	return db
}
