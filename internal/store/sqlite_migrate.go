package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	sqlite3 "modernc.org/sqlite/lib"
)

// migrateSQLite holds BEGIN IMMEDIATE from the version check through commit.
// During an upgrade a separate connection snapshots the last committed state
// while this transaction prevents any writer from changing it.
//
// Migrations run with foreign keys off so one can rebuild a table without
// its DROP cascading (https://sqlite.org/lang_altertable.html#otheralter).
// The pragma is a no-op inside a transaction, so it is set on the single
// write connection before BEGIN, confirmed inside it, and every foreign key
// is checked before commit.
func (db *DB) migrateSQLite(ctx context.Context, path string, migs []migration) (err error) {
	if _, err := db.Write.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return fmt.Errorf("store: disable SQLite foreign keys for migration: %w", err)
	}
	defer func() {
		if _, ferr := db.Write.ExecContext(context.WithoutCancel(ctx), "PRAGMA foreign_keys = ON"); ferr != nil {
			err = errors.Join(err, fmt.Errorf("store: re-enable SQLite foreign keys: %w", ferr))
		}
	}()
	// A process opening the database while another migrates it waits for
	// that migration (a fresh install or a large table rebuild can outlast
	// the usual lock wait) instead of failing. Only a busy BEGIN is retried:
	// once the callback runs, this process holds the write lock.
	wait, cancel := context.WithTimeout(ctx, sqliteMigrationWait)
	defer cancel()
	for {
		started := false
		err := db.Tx(ctx, func(tx *WriteTx) error {
			started = true
			return applySQLiteMigrations(ctx, tx, path, migs)
		})
		if err == nil || started || sqliteErrorCode(err)&0xff != sqlite3.SQLITE_BUSY {
			return err
		}
		select {
		case <-wait.Done():
			return errors.Join(err, wait.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// sqliteMigrationWait bounds how long an opener waits for another process's
// migration, beyond the usual sqliteLockWait per attempt.
const sqliteMigrationWait = time.Minute

func applySQLiteMigrations(ctx context.Context, tx *WriteTx, path string, migs []migration) error {
	current, err := sqliteSchemaVersion(ctx, tx)
	if err != nil {
		return fmt.Errorf("store: read SQLite schema version: %w", err)
	}
	if current > len(migs) {
		return fmt.Errorf("%w: SQLite at version %d, build knows %d", ErrSchemaTooNew, current, len(migs))
	}
	if current == len(migs) {
		return nil
	}
	var foreignKeys bool
	if err := tx.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		return fmt.Errorf("store: read SQLite foreign keys: %w", err)
	}
	if foreignKeys {
		return errors.New("store: SQLite foreign keys still enabled for migration")
	}
	if current > 0 {
		if err := snapshotSQLite(ctx, path, current); err != nil {
			return fmt.Errorf("store: back up SQLite schema %d before migration: %w", current, err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY CHECK (version > 0),
			name TEXT NOT NULL,
			applied_at INTEGER NOT NULL
		) STRICT`); err != nil {
			return fmt.Errorf("store: create SQLite migration ledger: %w", err)
		}
	}
	for _, m := range migs[current:] {
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("store: apply SQLite migration %s: %w", m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, applied_at)
			VALUES (?, ?, ?)`, m.version, m.name, time.Now().UnixMicro()); err != nil {
			return fmt.Errorf("store: record SQLite migration %s: %w", m.name, err)
		}
	}
	var violations int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&violations); err != nil {
		return fmt.Errorf("store: check SQLite foreign keys after migration: %w", err)
	}
	if violations != 0 {
		return fmt.Errorf("store: SQLite migration left %d foreign key violations", violations)
	}
	return nil
}

// rowQuerier is a read-only snapshot transaction or a WriteTx.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func sqliteSchemaVersion(ctx context.Context, tx rowQuerier) (int, error) {
	var hasLedger, hasSchema bool
	err := tx.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = 'schema_migrations'),
		EXISTS (SELECT 1 FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*')`).Scan(&hasLedger, &hasSchema)
	if err != nil {
		return 0, err
	}
	if !hasLedger {
		var oldVersion int
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&oldVersion); err != nil {
			return 0, err
		}
		if hasSchema || oldVersion != 0 {
			return 0, errors.New("unrecognized SQLite schema without an Arto migration ledger")
		}
		return 0, nil
	}
	var current, count int
	err = tx.QueryRowContext(ctx, `SELECT coalesce(max(version), 0), count(*) FROM schema_migrations`).Scan(&current, &count)
	if err != nil {
		return 0, err
	}
	if current == 0 || count != current {
		return 0, errors.New("incomplete SQLite migration ledger")
	}
	return current, nil
}

// snapshotPattern matches published upgrade snapshots in backupsDir.
const snapshotPattern = "arto-schema*.db"

func backupsDir(path string) string { return filepath.Join(filepath.Dir(path), "backups") }

// HasUpgradeSnapshots reports whether any upgrade snapshot of this SQLite
// database exists in backups/ beside it. Restoring one brings back rows that
// name blobs deleted since, so callers keep blobs while one exists. Postgres
// takes no snapshots: always false.
func (db *DB) HasUpgradeSnapshots() (bool, error) {
	if !db.sqlite {
		return false, nil
	}
	entries, err := os.ReadDir(backupsDir(db.path))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: list upgrade snapshots: %w", err)
	}
	for _, e := range entries {
		// Names are matched alone: the directory may hold glob characters.
		if ok, _ := filepath.Match(snapshotPattern, e.Name()); ok && e.Type().IsRegular() {
			return true, nil
		}
	}
	return false, nil
}

func snapshotSQLite(ctx context.Context, path string, version int) error {
	dir := backupsDir(path)
	if err := privateDir(dir); err != nil {
		return err
	}
	snapshot, err := os.CreateTemp(dir, ".pending-*.db")
	if err != nil {
		return err
	}
	defer os.Remove(snapshot.Name())
	if err := snapshot.Close(); err != nil {
		return err
	}
	source, err := sql.Open("sqlite", sqliteDSN(path, "rw", false))
	if err != nil {
		return err
	}
	defer source.Close()
	destination := (&url.URL{Scheme: "file", Path: filepath.ToSlash(snapshot.Name())}).String()
	if _, err := source.ExecContext(ctx, "VACUUM main INTO ?", destination); err != nil {
		return err
	}
	if err := syncPath(snapshot.Name()); err != nil {
		return err
	}
	suffix := strings.TrimPrefix(filepath.Base(snapshot.Name()), ".pending-")
	name := fmt.Sprintf("arto-schema%d-%s-%s", version, time.Now().UTC().Format("20060102T150405Z"), suffix)
	if err := os.Rename(snapshot.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	if err := syncPath(dir); err != nil {
		return err
	}
	return syncPath(filepath.Dir(dir))
}

func syncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
