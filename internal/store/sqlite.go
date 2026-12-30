package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/XSAM/otelsql"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed sqlite_migrations/*.sql
var sqliteMigrationFS embed.FS

const sqliteLockWait = 5 * time.Second

// SQLiteSupportedSchema is the newest local schema this build can open.
func SQLiteSupportedSchema() (int, error) {
	migs, err := loadMigrationDir(sqliteMigrationFS, "sqlite_migrations")
	return len(migs), err
}

// InspectSQLiteSchema reads the committed schema without creating a database or
// migrating it. A missing database has schema zero.
func InspectSQLiteSchema(ctx context.Context, path string) (int, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	if err := checkSQLiteFiles(path); err != nil {
		return 0, err
	}
	db, err := sql.Open("sqlite", sqliteDSN(path, "ro", false))
	if err != nil {
		return 0, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	return sqliteSchemaVersion(ctx, tx)
}

// OpenSQLite opens an on-disk local database and applies pending migrations.
// Its parent directory must be private to the OS user and on a local filesystem.
// Before upgrading a populated schema, it saves a snapshot in backups/ beside
// the database. An empty database has no owner until local bootstrap.
func OpenSQLite(ctx context.Context, path string) (*DB, error) {
	if path == "" {
		return nil, errors.New("store: empty SQLite path")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("store: resolve SQLite path: %w", err)
	}
	migs, err := loadMigrationDir(sqliteMigrationFS, "sqlite_migrations")
	if err != nil {
		return nil, err
	}
	if err := prepareSQLiteFile(path); err != nil {
		return nil, err
	}
	write, err := otelsql.Open("sqlite", sqliteDSN(path, "rw", true), instrument(sqliteSystem, "write")...)
	if err != nil {
		return nil, fmt.Errorf("store: open SQLite write pool: %w", err)
	}
	write.SetMaxOpenConns(1)
	write.SetMaxIdleConns(1)
	read, err := otelsql.Open("sqlite", sqliteDSN(path, "ro", false), instrument(sqliteSystem, "read")...)
	if err != nil {
		_ = write.Close()
		return nil, fmt.Errorf("store: open SQLite read pool: %w", err)
	}
	read.SetMaxOpenConns(DefaultMaxConns - 1)
	read.SetMaxIdleConns(DefaultMaxConns - 1)
	db := &DB{Write: write, Read: read, sqlite: true, path: path}
	if err := db.registerPoolStats(sqliteSystem); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: pool metrics: %w", err)
	}
	if err := db.openSQLite(ctx, path, migs); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) openSQLite(ctx context.Context, path string, migs []migration) error {
	if err := enableWAL(ctx, db.Write); err != nil {
		return fmt.Errorf("store: enable SQLite WAL: %w", err)
	}
	if err := db.migrateSQLite(ctx, path, migs); err != nil {
		return err
	}
	return db.Ping(ctx)
}

func sqliteDSN(path, mode string, immediate bool) string {
	q := url.Values{
		"mode":    {mode},
		"_pragma": {"busy_timeout(" + strconv.FormatInt(sqliteLockWait.Milliseconds(), 10) + ")", "foreign_keys(1)", "synchronous(FULL)"},
	}
	if immediate {
		q.Set("_txlock", "immediate")
	}
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: q.Encode()}).String()
}

// WAL persists across connections. Concurrent first opens may contend while
// switching from the default rollback journal, which can return BUSY immediately.
func enableWAL(ctx context.Context, db *sql.DB) error {
	ctx, cancel := context.WithTimeout(ctx, sqliteLockWait)
	defer cancel()
	for {
		var mode string
		err := db.QueryRowContext(ctx, "PRAGMA journal_mode = WAL").Scan(&mode)
		if err == nil {
			if mode != "wal" {
				return fmt.Errorf("SQLite reports journal mode %q", mode)
			}
			return nil
		}
		if sqliteErrorCode(err)&0xff != sqlite3.SQLITE_BUSY {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func prepareSQLiteFile(path string) error {
	if err := privateDir(filepath.Dir(path)); err != nil {
		return fmt.Errorf("store: SQLite data directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	case err == nil:
		if err := f.Close(); err != nil {
			return fmt.Errorf("store: close new SQLite file: %w", err)
		}
	case !errors.Is(err, os.ErrExist):
		return fmt.Errorf("store: create SQLite file: %w", err)
	}
	return checkSQLiteFiles(path)
}

func checkSQLiteFiles(path string) error {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		info, err := os.Lstat(path + suffix)
		if suffix != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("store: check SQLite file: %w", err)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
			return fmt.Errorf("store: SQLite file %q must be regular and owner-private", path+suffix)
		}
	}
	return nil
}

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%q must be a real directory with owner-only permissions", path)
	}
	return nil
}

func sqliteErrorCode(err error) int {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		return sqliteErr.Code()
	}
	return 0
}

func isSQLiteUniqueViolation(err error) bool {
	code := sqliteErrorCode(err)
	return code == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY || code == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}
