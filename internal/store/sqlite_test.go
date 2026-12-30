package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

func TestSQLiteFreshAndReopened(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "local ? #")
	path := filepath.Join(dir, "arto ? #.db")
	db := openSQLiteTest(t, path)
	if has, err := db.HasUpgradeSnapshots(); err != nil || has {
		t.Fatalf("HasUpgradeSnapshots of a fresh database = %v, %v; want false", has, err)
	}
	if mode := sqliteScalar[string](t, db.Read, "PRAGMA journal_mode"); mode != "wal" {
		t.Fatalf("journal mode = %q", mode)
	}
	for _, pool := range []*sql.DB{db.Read, db.Write} {
		if fk := sqliteScalar[int](t, pool, "PRAGMA foreign_keys"); fk != 1 {
			t.Fatal("foreign keys disabled")
		}
		if wait := sqliteScalar[int64](t, pool, "PRAGMA busy_timeout"); wait != sqliteLockWait.Milliseconds() {
			t.Fatalf("busy timeout = %d", wait)
		}
	}
	if empty := sqliteScalar[bool](t, db.Read, `SELECT mode IS NULL AND owner_id IS NULL AND bootstrap_complete = 0
		FROM installation WHERE id = 1`); !empty {
		t.Fatal("fresh installation already bootstrapped")
	}
	if tables := sqliteScalar[int](t, db.Read, `SELECT count(*) FROM sqlite_schema
		WHERE type = 'table' AND name NOT GLOB 'sqlite_*' AND name NOT GLOB 'posts_fts*'`); tables != 42 {
		// 20 content and metadata tables (file sources, image assets, log levels, staged uploads,
		// groups, group items, teams and per-team preferences included), River's river_job, river_leader, river_queue,
		// river_notification and (unused) river_migration, and 17 deployed-mode
		// tables (team_members and team_invites included).
		t.Fatalf("content, metadata, job and deployed tables = %d, want 42", tables)
	}
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		checkMode(t, name, 0o600)
	}
	checkMode(t, dir, 0o700)
	if _, err := db.Read.ExecContext(t.Context(), "DELETE FROM installation"); err == nil {
		t.Fatal("read pool accepted a write")
	}
	if _, err := db.Write.ExecContext(t.Context(), "UPDATE installation SET owner_id = 'missing'"); err == nil || IsUniqueViolation(err) {
		t.Fatalf("missing owner should fail its foreign key, got %v", err)
	}
	seedSQLiteContent(t, db.Write)
	if _, err := db.Write.ExecContext(t.Context(), "UPDATE posts SET user_id = 'other' WHERE id = 'demo'"); err == nil {
		t.Fatal("post accepted a persona from another owner")
	}
	checkSQLiteSearch(t, db.Read, "cafe*", 1)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openSQLiteTest(t, path)
	checkSQLiteContent(t, db.Read)
	checkSQLiteSearch(t, db.Read, "cafe*", 1)
	if _, err := os.Stat(filepath.Join(dir, "backups")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fresh or unchanged schema produced backup directory: %v", err)
	}
}

func TestSQLiteConcurrentOpensAndWrites(t *testing.T) {
	t.Parallel()
	concurrentSQLite(t, 0)
}

func TestSQLiteConcurrentUpgrade(t *testing.T) {
	t.Parallel()
	concurrentSQLite(t, 1)
}

func concurrentSQLite(t *testing.T, version int) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "local", "arto.db")
	if version == 1 {
		sqliteV1Fixture(t, path)
	}
	const writers = 8
	start := make(chan struct{})
	results := make(chan error, writers)
	for i := range writers {
		go func() {
			<-start
			db, err := OpenSQLite(t.Context(), path)
			if err == nil {
				err = db.Tx(t.Context(), func(tx *WriteTx) error {
					var count int
					if err := tx.QueryRowContext(t.Context(), "SELECT count(*) FROM users WHERE id LIKE 'writer-%'").Scan(&count); err != nil {
						return err
					}
					_, err := tx.ExecContext(t.Context(), "INSERT INTO users (id, display_name, created_at, updated_at) VALUES (?, ?, 0, 0)",
						fmt.Sprintf("writer-%d", i), fmt.Sprintf("writer-%d", count))
					return err
				})
				err = errors.Join(err, db.Close())
			}
			results <- err
		}()
	}
	close(start)
	for range writers {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	db := openSQLiteTest(t, path)
	if count := sqliteScalar[int](t, db.Read, "SELECT count(*) FROM users WHERE id LIKE 'writer-%'"); count != writers {
		t.Fatalf("committed writes = %d, want %d", count, writers)
	}
	if version == 1 {
		backup := sqliteBackupPath(t, path, 1)
		snapshot := rawSQLiteTest(t, backup, "ro")
		if count := sqliteScalar[int](t, snapshot, "SELECT count(*) FROM users WHERE id LIKE 'writer-%'"); count != 0 {
			t.Fatalf("upgrade snapshot contains %d post-migration writers", count)
		}
	}
}

// Image rows name one stored copy each: storage keys are required and never
// shared, and owners cascade from images.
func TestSQLiteImageConstraints(t *testing.T) {
	t.Parallel()
	db := openSQLiteTest(t, filepath.Join(t.TempDir(), "local", "arto.db"))
	seedSQLiteContent(t, db.Write)
	execSQLite(t, db.Write, `INSERT INTO images (id, content_type, ext, width, height, size, storage_key, created_at)
		VALUES ('blob', 'image/png', 'png', 1, 1, 4, 'media/k1', 20)`)
	execSQLite(t, db.Write, `INSERT INTO image_owners (image_id, team_id, user_id, alt, created_at) VALUES ('blob', 'default', 'local-owner', '', 20)`)
	for name, stmt := range map[string]string{
		"reused key": `INSERT INTO images (id, content_type, ext, width, height, size, storage_key, created_at)
			VALUES ('dup', 'image/png', 'png', 1, 1, 4, 'media/k1', 20)`,
		"missing key": `INSERT INTO images (id, content_type, ext, width, height, size, created_at)
			VALUES ('nokey', 'image/png', 'png', 1, 1, 4, 20)`,
		"missing image": `INSERT INTO image_owners (image_id, team_id, user_id, alt, created_at) VALUES ('missing', 'default', 'local-owner', '', 20)`,
		"missing team":  `INSERT INTO image_owners (image_id, team_id, user_id, alt, created_at) VALUES ('blob', 'missing', 'local-owner', '', 20)`,
	} {
		if _, err := db.Write.ExecContext(t.Context(), stmt); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	execSQLite(t, db.Write, `DELETE FROM images WHERE id = 'blob'`)
	if n := sqliteScalar[int](t, db.Read, `SELECT count(*) FROM image_owners WHERE image_id = 'blob'`); n != 0 {
		t.Fatalf("owners of a deleted image = %d, want cascade", n)
	}
}

func TestSQLiteTransactionRollback(t *testing.T) {
	t.Parallel()
	db := openSQLiteTest(t, filepath.Join(t.TempDir(), "local", "arto.db"))
	seedSQLiteContent(t, db.Write)
	rejected := errors.New("cancel edit")
	err := db.Tx(t.Context(), func(tx *WriteTx) error {
		if _, err := tx.ExecContext(t.Context(), "UPDATE posts SET title = 'Transient', version = 2 WHERE id = 'demo'"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(t.Context(), `INSERT INTO post_revisions
			(post_id, version, title, summary, body_markdown, status, visibility, created_at)
			VALUES ('demo', 2, 'Transient', '', '', 'draft', 'private', 12)`); err != nil {
			return err
		}
		checkSQLiteSearch(t, db.Read, "cafe*", 1)
		checkSQLiteSearch(t, db.Read, "transient", 0)
		return rejected
	})
	if !errors.Is(err, rejected) {
		t.Fatalf("rollback returned %v", err)
	}
	checkSQLiteContent(t, db.Read)
	if n := sqliteScalar[int](t, db.Read, "SELECT count(*) FROM post_revisions"); n != 1 {
		t.Fatalf("rollback left %d revisions", n)
	}
	checkSQLiteSearch(t, db.Read, "transient", 0)
	execSQLite(t, db.Write, "UPDATE posts SET title = 'Durable' WHERE id = 'demo'")
	execSQLite(t, db.Write, "UPDATE personas SET name = 'Renamed' WHERE id = 1")
	checkSQLiteSearch(t, db.Read, "cafe*", 0)
	checkSQLiteSearch(t, db.Read, "durable AND renamed", 1)
	execSQLite(t, db.Write, "DELETE FROM posts WHERE id = 'demo'")
	checkSQLiteSearch(t, db.Read, "durable", 0)
	if n := sqliteScalar[int](t, db.Read, "SELECT count(*) FROM post_revisions"); n != 0 {
		t.Fatalf("deletion left %d revisions", n)
	}
}

func TestSQLiteUpgradeAndRestore(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "local ? #", "arto ? #.db")
	old := sqliteV1Fixture(t, path)
	execSQLite(t, old, `
		INSERT INTO tokens (id, user_id, kind, name, token_hash, scopes, created_at)
		VALUES ('old-token', 'local-owner', 'pat', 'Old agent', zeroblob(32), 'mcp', 10);
		INSERT INTO oauth_connections (id, user_id, client_id, client_name, resource, scopes, created_at, expires_at, absolute_expires_at)
		VALUES ('connection', 'local-owner', 'client', 'OAuth agent', 'https://example.com/mcp', 'mcp', 10, 20, 30);
		INSERT INTO oauth_sessions (kind, signature_hash, request_id, connection_id, user_id, client_id, data, created_at, expires_at, retain_until)
		VALUES ('access', zeroblob(32), 'request', 'connection', 'local-owner', 'client', x'7b7d', 10, 15, 20)`)
	execSQLite(t, old, "PRAGMA wal_autocheckpoint = 0")
	execSQLite(t, old, "PRAGMA wal_checkpoint(TRUNCATE)")
	execSQLite(t, old, "UPDATE posts SET body_text = 'Unswept walmarker' WHERE id = 'demo'")
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("expected committed WAL frames: %v", err)
	}
	db := openSQLiteTest(t, path)
	checkSQLiteSearch(t, db.Read, "cafe* AND walmarker", 1)
	checkSQLiteIntegrity(t, db.Read)
	checkSQLiteContent(t, db.Read)
	if n := sqliteScalar[int](t, db.Read, "SELECT count(*) FROM sqlite_schema WHERE name = 'tokens'"); n != 0 {
		t.Fatal("PAT table survived the upgrade")
	}
	if n := sqliteScalar[int](t, db.Read, `SELECT count(*) FROM oauth_sessions s
		JOIN oauth_connections c ON c.id = s.connection_id
		WHERE s.request_id = 'request' AND c.id = 'connection' AND s.kind = 'access'`); n != 1 {
		t.Fatal("OAuth access session or connection lost during upgrade")
	}
	execSQLite(t, db.Write, "INSERT INTO posts_fts(posts_fts) VALUES ('integrity-check')")
	if has, err := db.HasUpgradeSnapshots(); err != nil || !has {
		t.Fatalf("HasUpgradeSnapshots after upgrade = %v, %v; want true", has, err)
	}
	backup := sqliteBackupPath(t, path, 1)
	checkMode(t, filepath.Dir(backup), 0o700)
	checkMode(t, backup, 0o600)
	execSQLite(t, db.Write, "DELETE FROM posts WHERE id = 'demo'")
	keepSQLiteWAL(t, old)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	// Follow the stopped-service procedure with real SQLite sidecars.
	recovery := filepath.Join(filepath.Dir(path), "recovery")
	if err := os.Mkdir(recovery, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Rename(path+suffix, filepath.Join(recovery, filepath.Base(path)+suffix)); err != nil {
			t.Fatal(err)
		}
	}
	copySQLiteSnapshot(t, backup, path)

	restored := rawSQLiteTest(t, path, "ro")
	checkSQLiteIntegrity(t, restored)
	checkSQLiteContent(t, restored)
	if n := sqliteScalar[int](t, restored, "SELECT count(*) FROM tokens WHERE id = 'old-token'"); n != 1 {
		t.Fatal("pre-upgrade snapshot lost the PAT")
	}
	if version := sqliteScalar[int](t, restored, "SELECT max(version) FROM schema_migrations"); version != 1 {
		t.Fatalf("restored version = %d, want 1", version)
	}
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}
	db = openSQLiteTest(t, path)
	checkSQLiteSearch(t, db.Read, "cafe* AND walmarker", 1)
	checkSQLiteIntegrity(t, db.Read)
	checkSQLiteContent(t, db.Read)
}

func TestSQLiteMarkdownFormatUpgrade(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "local", "arto.db")
	old := sqliteFixture(t, path, 4)
	postSeq := sqliteScalar[int64](t, old, "SELECT seq FROM posts WHERE id = 'demo'")
	const deletedSeq = 1000
	execSQLite(t, old, `INSERT INTO posts
		(seq, id, user_id, persona_id, slug, body_markdown, body_html, body_text, render_version,
		 status, visibility, created_at, updated_at)
		VALUES (?, 'deleted', 'local-owner', 1, 'deleted', '', '', '', 12, 'draft', 'private', 10, 11);
		DELETE FROM posts WHERE id = 'deleted'`, deletedSeq)

	db := openSQLiteTest(t, path)
	checkSQLiteContent(t, db.Read)
	if seq := sqliteScalar[int64](t, db.Read, "SELECT rowid FROM posts_fts WHERE posts_fts MATCH 'cafe*'"); seq != postSeq {
		t.Fatalf("indexed post seq = %d, want %d", seq, postSeq)
	}
	execSQLite(t, db.Write, `INSERT INTO posts
		(id, user_id, persona_id, slug, body_markdown, body_html, body_text, render_version,
		 status, visibility, created_at, updated_at, format, team_id)
		VALUES ('doc', 'local-owner', 1, 'doc', 'Runbook', '<p>Runbook</p>', 'Runbook', 12, 'draft', 'private', 10, 11, 'markdown', 'default');
		INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility, created_at, format)
		VALUES ('doc', 1, 'Doc', '', 'Runbook', 'draft', 'private', 11, 'markdown')`)
	if seq := sqliteScalar[int64](t, db.Read, "SELECT rowid FROM posts_fts WHERE posts_fts MATCH 'runbook'"); seq != deletedSeq+1 {
		t.Fatalf("new indexed post seq = %d, want %d", seq, deletedSeq+1)
	}
	for _, stmt := range []string{
		"UPDATE posts SET format = 'deck' WHERE id = 'doc'",
		"UPDATE post_revisions SET format = 'deck' WHERE post_id = 'doc'",
		"UPDATE posts SET artifact_html = '<p>Invalid</p>' WHERE id = 'doc'",
		"UPDATE post_revisions SET artifact_html = '<p>Invalid</p>' WHERE post_id = 'doc'",
	} {
		if _, err := db.Write.ExecContext(t.Context(), stmt); err == nil {
			t.Errorf("accepted invalid format or source: %s", stmt)
		}
	}
}

func TestSQLiteFailedMigrationRollsBack(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "local", "arto.db")
	db := openSQLiteTest(t, path)
	seedSQLiteContent(t, db.Write)
	migs, err := loadMigrationDir(sqliteMigrationFS, "sqlite_migrations")
	if err != nil {
		t.Fatal(err)
	}
	current := len(migs)
	migs = append(migs, migration{version: current + 1, name: "first.sql", sql: "DELETE FROM posts"},
		migration{version: current + 2, name: "broken.sql", sql: "INSERT INTO missing_table VALUES (1)"})
	if err := db.migrateSQLite(t.Context(), path, migs); err == nil || !strings.Contains(err.Error(), "broken.sql") {
		t.Fatalf("wanted SQL migration failure, got %v", err)
	}
	if version := sqliteScalar[int](t, db.Read, "SELECT max(version) FROM schema_migrations"); version != current {
		t.Fatalf("failed migration advanced schema to %d", version)
	}
	checkSQLiteContent(t, db.Read)
	checkSQLiteSearch(t, db.Read, "cafe*", 1)
	backup := sqliteBackupPath(t, path, current)
	snapshot := rawSQLiteTest(t, backup, "rw")
	checkSQLiteContent(t, snapshot)
	checkSQLiteIntegrity(t, snapshot)
	checkSQLiteSearch(t, snapshot, "cafe*", 1)
	execSQLite(t, snapshot, "INSERT INTO posts_fts(posts_fts) VALUES ('integrity-check')")
}

func TestSQLiteRefusesDowngrade(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "local", "arto.db")
	db := openSQLiteTest(t, path)
	version := sqliteScalar[int](t, db.Read, "SELECT max(version) FROM schema_migrations") + 1
	execSQLite(t, db.Write, "INSERT INTO schema_migrations VALUES (?, 'future', 0)", version)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	opened, err := OpenSQLite(t.Context(), path)
	if opened != nil || !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("opened=%v, error=%v, want ErrSchemaTooNew", opened != nil, err)
	}
	future := rawSQLiteTest(t, path, "ro")
	if current := sqliteScalar[int](t, future, "SELECT max(version) FROM schema_migrations"); current != version {
		t.Fatalf("downgrade changed the schema version to %d", current)
	}
}

func TestSQLiteBackupFailureLeavesSchemaAndData(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "local")
	path := filepath.Join(dir, "arto.db")
	old := sqliteV1Fixture(t, path)
	if err := os.WriteFile(filepath.Join(dir, "backups"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := OpenSQLite(t.Context(), path)
	if db != nil || err == nil || !strings.Contains(err.Error(), "back up SQLite schema 1") {
		t.Fatalf("opened=%v, error=%v, want backup error", db != nil, err)
	}
	if version := sqliteScalar[int](t, old, "SELECT max(version) FROM schema_migrations"); version != 1 {
		t.Fatalf("failed backup advanced schema to %d", version)
	}
	if objects := sqliteScalar[int](t, old, "SELECT count(*) FROM sqlite_schema WHERE name GLOB 'river_*'"); objects != 0 {
		t.Fatalf("failed backup left %d new job queue objects", objects)
	}
	checkSQLiteIntegrity(t, old)
	checkSQLiteContent(t, old)
}

// A migration that leaves a dangling reference fails its foreign key check
// and rolls back with every earlier one.
func TestSQLiteMigrationForeignKeyViolationRollsBack(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "local", "arto.db")
	db := openSQLiteTest(t, path)
	seedSQLiteContent(t, db.Write)
	migs, err := loadMigrationDir(sqliteMigrationFS, "sqlite_migrations")
	if err != nil {
		t.Fatal(err)
	}
	current := len(migs)
	migs = append(migs, migration{version: current + 1, name: "orphan.sql", sql: "DELETE FROM users WHERE id = 'local-owner'"})
	if err := db.migrateSQLite(t.Context(), path, migs); err == nil || !strings.Contains(err.Error(), "foreign key violations") {
		t.Fatalf("wanted foreign key violation, got %v", err)
	}
	if version := sqliteScalar[int](t, db.Read, "SELECT max(version) FROM schema_migrations"); version != current {
		t.Fatalf("failed migration advanced schema to %d", version)
	}
	checkSQLiteContent(t, db.Read)
	checkSQLiteIntegrity(t, db.Read)
	if fk := sqliteScalar[int](t, db.Write, "PRAGMA foreign_keys"); fk != 1 {
		t.Fatal("foreign keys disabled after a failed migration")
	}
}

func openSQLiteTest(t *testing.T, path string) *DB {
	t.Helper()
	db, err := OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func rawSQLiteTest(t *testing.T, path, mode string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteDSN(path, mode, true))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func sqliteV1Fixture(t *testing.T, path string) *sql.DB {
	t.Helper()
	return sqliteFixture(t, path, 1)
}

// sqliteFixture is a database at schema version with representative content.
func sqliteFixture(t *testing.T, path string, version int) *sql.DB {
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
	seedSQLiteContent(t, write)
	return write
}

// seedSQLiteContent adds representative content on any schema version: the
// local owner's account, persona, post preference, artifact, revision and
// image. From the team schema (0010) on, they belong to the default team.
func seedSQLiteContent(t *testing.T, db *sql.DB) {
	t.Helper()
	execSQLite(t, db, `INSERT INTO users (id, display_name, created_at, updated_at)
		VALUES ('local-owner', 'Writer', 10, 10), ('other', 'Other', 10, 10)`)
	if !sqliteHasColumn(t, db, "posts", "team_id") {
		execSQLite(t, db, `UPDATE installation SET mode = 'local', owner_id = 'local-owner', bootstrap_complete = 1;
			INSERT INTO personas (user_id, handle, name, brief, created_at, updated_at)
				VALUES ('local-owner', 'writer', 'Notebook', 'Keep source', 10, 10);
			INSERT INTO post_preferences VALUES ('local-owner', 0, 10);
			INSERT INTO posts (id, user_id, persona_id, slug, title, summary, body_markdown, body_html, body_text,
				render_version, status, visibility, created_at, updated_at, published_at, format, artifact_html)
				VALUES ('demo', 'local-owner', 1, 'demo', 'Café', 'Summary', '**explanation**', '<strong>explanation</strong>',
					'explanation', 12, 'published', 'private', 10, 11, 11, 'html', '<article>interactive</article>');
			INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility,
				via, created_at, format, artifact_html)
				VALUES ('demo', 1, 'Café', 'Summary', '**explanation**', 'published', 'private',
					'mcp', 11, 'html', '<article>interactive</article>');
			INSERT INTO images (id, content_type, ext, width, height, size, storage_key, created_at)
				VALUES ('thumb', 'image/png', 'png', 1, 1, 4, 'media/thumb', 10);
			INSERT INTO image_owners VALUES ('thumb', 'local-owner', 'Example', 10);`)
		return
	}
	execSQLite(t, db, `INSERT INTO teams (id, slug, name, created_at, updated_at) VALUES ('default', 'default', 'Default team', 10, 10);
		INSERT INTO team_members (team_id, user_id, role, created_at, updated_at)
			VALUES ('default', 'local-owner', 'admin', 10, 10), ('default', 'other', 'member', 10, 10);
		UPDATE installation SET mode = 'local', owner_id = 'local-owner', bootstrap_complete = 1, team_id = 'default';
		INSERT INTO personas (user_id, handle, name, brief, created_at, updated_at)
			VALUES ('local-owner', 'writer', 'Notebook', 'Keep source', 10, 10);
		INSERT INTO team_post_preferences VALUES ('default', 'local-owner', 'private', 10);
		INSERT INTO posts (id, user_id, team_id, persona_id, slug, title, summary, body_markdown, body_html, body_text,
			render_version, status, visibility, created_at, updated_at, published_at, format, artifact_html)
			VALUES ('demo', 'local-owner', 'default', 1, 'demo', 'Café', 'Summary', '**explanation**', '<strong>explanation</strong>',
				'explanation', 12, 'published', 'private', 10, 11, 11, 'html', '<article>interactive</article>');
		INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility,
			via, created_at, format, artifact_html)
			VALUES ('demo', 1, 'Café', 'Summary', '**explanation**', 'published', 'private',
				'mcp', 11, 'html', '<article>interactive</article>');
		INSERT INTO images (id, content_type, ext, width, height, size, storage_key, created_at)
			VALUES ('thumb', 'image/png', 'png', 1, 1, 4, 'media/thumb', 10);
		INSERT INTO image_owners (image_id, team_id, user_id, alt, created_at) VALUES ('thumb', 'default', 'local-owner', 'Example', 10);`)
}

func sqliteHasColumn(t *testing.T, db *sql.DB, table, column string) bool {
	t.Helper()
	return sqliteScalar[int](t, db, "SELECT count(*) FROM pragma_table_info(?) WHERE name = ?", table, column) == 1
}

func checkSQLiteContent(t *testing.T, db *sql.DB) {
	t.Helper()
	// The private new-post preference: per user before the team schema
	// (0010), per user and team after it.
	preference := "JOIN post_preferences d ON d.user_id = u.id AND NOT d.new_posts_unlisted"
	if sqliteHasColumn(t, db, "posts", "team_id") {
		preference = `JOIN team_post_preferences d ON d.user_id = u.id AND d.team_id = s.team_id
			AND d.default_visibility = 'private'
			JOIN team_members m ON m.team_id = s.team_id AND m.user_id = u.id`
	}
	if n := sqliteScalar[int](t, db, `SELECT count(*) FROM installation s
		JOIN users u ON u.id = s.owner_id
		`+preference+`
		JOIN posts p ON p.user_id = u.id
		JOIN personas a ON a.id = p.persona_id AND a.user_id = u.id
		JOIN post_revisions r ON r.post_id = p.id AND r.version = p.version
		JOIN image_owners o ON o.user_id = u.id
		JOIN images i ON i.id = o.image_id
		WHERE s.mode = 'local' AND s.bootstrap_complete AND u.id = 'local-owner'
		AND a.brief = 'Keep source' AND p.id = 'demo'
		AND p.status = 'published' AND p.visibility = 'private' AND p.published_at = 11
		AND p.title = 'Café' AND p.body_markdown = '**explanation**' AND p.render_version = 12
		AND p.format = 'html' AND p.artifact_html = '<article>interactive</article>'
		AND r.format = p.format AND r.artifact_html = p.artifact_html AND r.via = 'mcp'
		AND o.alt = 'Example' AND i.storage_key = 'media/thumb'`); n != 1 {
		t.Fatalf("representative installation record count = %d, want 1", n)
	}
}

func checkSQLiteSearch(t *testing.T, db *sql.DB, query string, want int) {
	t.Helper()
	if count := sqliteScalar[int](t, db, "SELECT count(*) FROM posts_fts WHERE posts_fts MATCH ?", query); count != want {
		t.Fatalf("search %q matched %d rows, want %d", query, count, want)
	}
}

func checkSQLiteIntegrity(t *testing.T, db *sql.DB) {
	t.Helper()
	if result := sqliteScalar[string](t, db, "PRAGMA integrity_check"); result != "ok" {
		t.Fatalf("integrity check = %q", result)
	}
	if n := sqliteScalar[int](t, db, "SELECT count(*) FROM pragma_foreign_key_check"); n != 0 {
		t.Fatalf("foreign key check found %d violations", n)
	}
}

func sqliteBackupPath(t *testing.T, path string, version int) string {
	t.Helper()
	pattern := fmt.Sprintf("arto-schema%d-*.db", version)
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(path), "backups", pattern))
	if err != nil || len(paths) != 1 {
		t.Fatalf("want exactly one schema %d backup, got %v (%v)", version, paths, err)
	}
	return paths[0]
}

func keepSQLiteWAL(t *testing.T, db *sql.DB) {
	t.Helper()
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Raw(func(driver any) error {
		fc, ok := driver.(sqlite.FileControl)
		if !ok {
			return errors.New("driver lacks SQLite file controls")
		}
		_, err := fc.FileControlPersistWAL("main", 1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func copySQLiteSnapshot(t *testing.T, from, to string) {
	t.Helper()
	source, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(target, source)
	if err := errors.Join(err, target.Close()); err != nil {
		t.Fatal(err)
	}
}

func checkMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != want {
		t.Fatalf("%s mode = %o, want %o", path, mode, want)
	}
}

func execSQLite(t *testing.T, db *sql.DB, stmt string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), stmt, args...); err != nil {
		t.Fatalf("execute SQLite statement: %v", err)
	}
}

func sqliteScalar[T any](t *testing.T, db *sql.DB, stmt string, args ...any) T {
	t.Helper()
	var value T
	if err := db.QueryRowContext(t.Context(), stmt, args...).Scan(&value); err != nil {
		t.Fatalf("query SQLite scalar: %v", err)
	}
	return value
}
