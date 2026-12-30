package store

import (
	"database/sql"
	"testing"
)

// OldPostgres migrates the empty Postgres database at url (storetest.EmptyURL)
// to schema version and returns a raw handle to it, closed on cleanup.
func OldPostgres(t *testing.T, url string, version int) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	migs, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(t.Context(), db, migs[:version]); err != nil {
		t.Fatal(err)
	}
	return db
}

// OldSQLite creates a SQLite database at path on schema version and returns
// a raw write handle to it, closed on cleanup.
func OldSQLite(t *testing.T, path string, version int) *sql.DB {
	t.Helper()
	if err := prepareSQLiteFile(path); err != nil {
		t.Fatal(err)
	}
	write := rawSQLiteTest(t, path, "rw")
	if err := enableWAL(t.Context(), write); err != nil {
		t.Fatal(err)
	}
	migs, err := loadMigrationDir(sqliteMigrationFS, "sqlite_migrations")
	if err != nil {
		t.Fatal(err)
	}
	if err := (&DB{Write: write}).migrateSQLite(t.Context(), path, migs[:version]); err != nil {
		t.Fatal(err)
	}
	return write
}
