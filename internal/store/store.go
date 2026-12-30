// Package store opens Postgres and local SQLite databases, configures their
// connection pools and applies embedded migrations. Domain packages see
// database/sql and the helpers here.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/XSAM/otelsql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
	"go.opentelemetry.io/otel/metric"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// ErrSchemaTooNew is returned when the database was migrated by a newer build.
var ErrSchemaTooNew = errors.New("store: database schema is newer than this build supports")

// DefaultMaxConns is the connection budget shared by both pools.
const DefaultMaxConns = 10

const (
	connectTimeout = 10 * time.Second
	// MaxTxAttempts bounds how often Tx runs fn when Postgres reports a
	// serialization failure or deadlock.
	MaxTxAttempts = 5
	// migrateLockKey is the session advisory lock that serializes migrations
	// across instances starting at once.
	migrateLockKey int64 = 0x62_6c_6f_67_67_6f // "arto"
)

// Session settings applied unless the database URL sets them.
var runtimeDefaults = map[string]string{
	"application_name":                    "arto",
	"TimeZone":                            "UTC",
	"statement_timeout":                   "30s",
	"idle_in_transaction_session_timeout": "60s",
}

// DB holds a write pool and a read-only pool on the same database. Tx runs
// serializable writes; SQLite takes the write lock before invoking the callback.
type DB struct {
	Write  *sql.DB
	Read   *sql.DB
	sqlite bool
	path   string // SQLite: absolute database file path
	stats  []metric.Registration
}

// IsSQLite reports whether the database uses the local SQLite schema.
func (db *DB) IsSQLite() bool { return db.sqlite }

// WriteTx is one attempt of the transaction passed to DB.Tx. Application
// composition can pass it to domain operations that participate in a single
// atomic write. Side effects outside the database go in AfterCommit.
type WriteTx struct {
	tx    *sql.Tx
	mu    sync.Mutex
	hooks []func()
	done  bool
}

// ExecContext runs a statement in the transaction.
func (t *WriteTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return t.tx.ExecContext(ctx, query, args...)
}

// QueryContext runs a query in the transaction.
func (t *WriteTx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.tx.QueryContext(ctx, query, args...)
}

// QueryRowContext runs a single-row query in the transaction.
func (t *WriteTx) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(ctx, query, args...)
}

// SQLTx returns the database/sql transaction under t so internal/jobs can
// hand it to River for transactional enqueue (the architecture test admits no
// other caller). Never Commit or Rollback it: DB.Tx owns its outcome.
func SQLTx(t *WriteTx) *sql.Tx { return t.tx }

// AfterCommit registers f to run once, in registration order with the other
// hooks, after this attempt commits and before DB.Tx returns. It never runs
// when the callback returns an error, the commit fails or a Postgres
// serialization failure discards the attempt (the retry registers its own).
// Calling it after DB.Tx's callback has returned panics.
func (t *WriteTx) AfterCommit(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		panic("store: AfterCommit called after the transaction ended")
	}
	t.hooks = append(t.hooks, f)
}

// finish ends the attempt and returns the hooks to run (none unless committed).
func (t *WriteTx) finish(committed bool) []func() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done = true
	hooks := t.hooks
	t.hooks = nil
	if !committed {
		return nil
	}
	return hooks
}

// Options tunes Open. The zero value is valid.
type Options struct {
	// MaxConns is the total connection budget, at least 2 (default
	// DefaultMaxConns); a third goes to the write pool.
	MaxConns int
}

type migration struct {
	version int
	name    string
	sql     string
}

// Open connects to the database at url (a postgres:// URL or key=value
// DSN; PG* environment variables fill unset fields), migrates it and checks
// both pools. The caller then claims or verifies the persisted mode
// (ClaimDeployed, BootstrapLocal). Errors never include the password.
func Open(ctx context.Context, url string, opts Options) (*DB, error) {
	if strings.TrimSpace(url) == "" {
		return nil, errors.New("store: empty database URL")
	}
	maxConns := opts.MaxConns
	if maxConns == 0 {
		maxConns = DefaultMaxConns
	}
	if maxConns < 2 {
		return nil, fmt.Errorf("store: max connections must be at least 2, got %d", maxConns)
	}
	migs, err := loadMigrations()
	if err != nil {
		return nil, err
	}
	writeCfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("store: parse database URL: %w", err)
	}
	if writeCfg.ConnectTimeout == 0 {
		writeCfg.ConnectTimeout = connectTimeout
	}
	for k, v := range runtimeDefaults {
		if _, ok := writeCfg.RuntimeParams[k]; !ok {
			writeCfg.RuntimeParams[k] = v
		}
	}
	readCfg := writeCfg.Copy()
	readCfg.RuntimeParams["default_transaction_read_only"] = "on"

	writes := max(1, maxConns/3)
	db := &DB{
		Write: pool(writeCfg, writes, "write"),
		Read:  pool(readCfg, maxConns-writes, "read"),
	}
	if err := db.registerPoolStats(postgresSystem); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: pool metrics: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := db.Ping(pingCtx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrate(ctx, db.Write, migs); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func pool(cfg *pgx.ConnConfig, n int, name string) *sql.DB {
	db := otelsql.OpenDB(stdlib.GetConnector(*cfg, stdlib.OptionAfterConnect(scanUTC)), instrument(postgresSystem, name)...)
	db.SetMaxOpenConns(n)
	db.SetMaxIdleConns(n)
	db.SetConnMaxIdleTime(5 * time.Minute)
	db.SetConnMaxLifetime(30 * time.Minute)
	return db
}

// scanUTC makes timestamptz values scan as UTC times (pgx defaults to the
// process's local zone).
func scanUTC(_ context.Context, conn *pgx.Conn) error {
	conn.TypeMap().RegisterType(&pgtype.Type{
		Name:  "timestamptz",
		OID:   pgtype.TimestamptzOID,
		Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
	})
	return nil
}

// Ping checks both pools.
func (db *DB) Ping(ctx context.Context) error {
	if err := db.Write.PingContext(ctx); err != nil {
		return fmt.Errorf("store: ping write: %w", err)
	}
	if err := db.Read.PingContext(ctx); err != nil {
		return fmt.Errorf("store: ping read: %w", err)
	}
	return nil
}

// Close closes both pools and stops reporting their statistics.
func (db *DB) Close() error {
	return errors.Join(db.unregisterPoolStats(), db.Read.Close(), db.Write.Close())
}

// Tx runs fn in a serializable write transaction, committing if fn returns
// nil. On a serialization failure or deadlock it rolls back and runs fn
// again, up to MaxTxAttempts times, so fn must only touch the database (and
// its own local state): the transaction behaves as if no other ran at once.
// Effects outside the database (blob deletes, notifications, caches) are
// registered with WriteTx.AfterCommit and run only for the committed attempt.
func (db *DB) Tx(ctx context.Context, fn func(*WriteTx) error) error {
	for attempt := 1; ; attempt++ {
		err := db.txOnce(ctx, fn)
		if err == nil || !IsSerializationFailure(err) || attempt == MaxTxAttempts {
			return err
		}
		backoff := time.Duration(attempt) * (5*time.Millisecond + rand.N(10*time.Millisecond))
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(backoff):
		}
	}
}

func (db *DB) txOnce(ctx context.Context, fn func(*WriteTx) error) error {
	tx, err := db.Write.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return fmt.Errorf("store: begin: %w", err)
	}
	wtx := &WriteTx{tx: tx}
	committed := false
	defer func() {
		if !committed {
			wtx.finish(false)
			_ = tx.Rollback()
		}
	}()
	if err := fn(wtx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	committed = true
	for _, hook := range wtx.finish(true) {
		hook()
	}
	return nil
}

// IsSerializationFailure reports whether err is a Postgres serialization
// failure or deadlock: the transaction may succeed if run again.
func IsSerializationFailure(err error) bool {
	code := sqlState(err)
	return code == "40001" || code == "40P01"
}

// IsUniqueViolation reports whether err is a unique or primary key violation.
func IsUniqueViolation(err error) bool {
	return sqlState(err) == "23505" || isSQLiteUniqueViolation(err)
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func loadMigrations() ([]migration, error) {
	return loadMigrationDir(migrationFS, "migrations")
}

func loadMigrationDir(files fs.FS, dir string) ([]migration, error) {
	entries, err := fs.ReadDir(files, dir)
	if err != nil {
		return nil, fmt.Errorf("store: read migrations: %w", err)
	}
	var migs []migration
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(name, "_")
		if !ok {
			return nil, fmt.Errorf("store: bad migration name %q", name)
		}
		v, err := strconv.Atoi(prefix)
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("store: bad migration version in %q", name)
		}
		b, err := fs.ReadFile(files, dir+"/"+name)
		if err != nil {
			return nil, fmt.Errorf("store: read migration %q: %w", name, err)
		}
		migs = append(migs, migration{version: v, name: name, sql: string(b)})
	}
	sort.Slice(migs, func(i, j int) bool { return migs[i].version < migs[j].version })
	for i, m := range migs {
		if m.version != i+1 {
			return nil, fmt.Errorf("store: migrations not contiguous at %q", m.name)
		}
	}
	return migs, nil
}

// migrate applies pending migrations, each in its own transaction, while
// holding an advisory lock so concurrent instances apply each one once.
func migrate(ctx context.Context, db *sql.DB, migs []migration) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("store: migration connection: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrateLockKey); err != nil {
		return fmt.Errorf("store: migration lock: %w", err)
	}
	defer func() {
		// A fresh context: unlock even when ctx ended, or the pooled session
		// keeps the lock.
		_, uerr := conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, migrateLockKey)
		if uerr != nil {
			err = errors.Join(err, fmt.Errorf("store: migration unlock: %w", uerr))
		}
	}()
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    integer PRIMARY KEY,
		name       text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("store: create schema_migrations: %w", err)
	}
	var current int
	if err := conn.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
		return fmt.Errorf("store: read schema version: %w", err)
	}
	if current > len(migs) {
		return fmt.Errorf("%w: database at version %d, build knows %d", ErrSchemaTooNew, current, len(migs))
	}
	for _, m := range migs[current:] {
		if err := apply(ctx, conn, m); err != nil {
			return fmt.Errorf("store: apply migration %s: %w", m.name, err)
		}
	}
	return nil
}

func apply(ctx context.Context, conn *sql.Conn, m migration) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Without arguments the statement runs over the simple protocol, which
	// accepts a whole file of statements.
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.version, m.name); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
