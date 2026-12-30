package store_test

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/store/storetest"
)

func TestArtifactFileCheckpointsUpgradeFrom16(t *testing.T) {
	t.Parallel()
	for _, e := range oldEngines {
		t.Run(e.name, func(t *testing.T) {
			t.Parallel()
			old, at, reopen := e.old(t, 16)
			ctx := t.Context()
			seed(t, old, []string{
				`INSERT INTO users (id, display_name, created_at, updated_at) VALUES ('author', 'Author', $1, $1)`,
				`INSERT INTO teams (id, slug, name, created_at, updated_at) VALUES ('default', 'default', 'Team', $1, $1)`,
				`INSERT INTO personas (user_id, handle, name, created_at, updated_at) VALUES ('author', 'writer', 'Writer', $1, $1)`,
			}, at)
			tx, err := old.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if _, err := tx.ExecContext(ctx, `INSERT INTO post_file_sources
				(id, post_id, format, storage_key, size_bytes, sha256, mime, name, validation_version)
				VALUES ('original', 'file', 'txt', $1, 0, $2, 'text/plain', 'old.txt', 1)`,
				"artifact-files/original/"+strings.Repeat("a", 32), strings.Repeat("b", 64)); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO posts
				(id, user_id, team_id, persona_id, slug, title, body_markdown, body_html,
				 body_text, render_version, status, visibility, created_at, updated_at, format, file_source_id)
				SELECT 'file', 'author', 'default', id, 'old', 'Old', '', '', '', 1, 'draft', 'private', $1, $1, 'txt', 'original'
				FROM personas WHERE handle = 'writer'`, at); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			db := reopen(t)
			expect(t, db, map[string]string{
				"schema": `SELECT count(*) FROM schema_migrations WHERE version = 17`,
				"source": `SELECT count(*) FROM post_file_sources f JOIN posts p ON f.id = p.file_source_id
					WHERE f.id = 'original' AND f.name = 'old.txt' AND f.line_checkpoints IS NULL AND p.id = 'file'`,
			})
		})
	}
}

func TestArtifactFilesUpgradeFrom13(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"postgres", "sqlite"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			var old *sql.DB
			var reopen func() *store.DB
			var timestamp any = time.Unix(42, 0).UTC()
			if engine == "postgres" {
				url := storetest.EmptyURL(t)
				old = store.OldPostgres(t, url, 13)
				reopen = func() *store.DB { return storetest.OpenURL(t, url) }
			} else {
				path := filepath.Join(t.TempDir(), "private", "old.db")
				old = store.OldSQLite(t, path, 13)
				timestamp = time.Unix(42, 0).UnixMicro()
				reopen = func() *store.DB {
					db, err := store.OpenSQLite(t.Context(), path)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = db.Close() })
					return db
				}
			}
			ctx := t.Context()
			override := ""
			if engine == "postgres" {
				override = " OVERRIDING SYSTEM VALUE"
			}
			run := func(q string, args ...any) {
				t.Helper()
				if _, err := old.ExecContext(ctx, q, args...); err != nil {
					t.Fatal(err)
				}
			}
			run(`INSERT INTO users (id, display_name, created_at, updated_at) VALUES ('author', 'Author', $1, $1)`, timestamp)
			run(`INSERT INTO teams (id, slug, name, created_at, updated_at) VALUES ('default', 'default', 'Current Team', $1, $1)`, timestamp)
			run(`INSERT INTO personas (id, user_id, handle, name, created_at, updated_at)`+override+`
				VALUES (1, 'author', 'writer', 'Writer', $1, $1)`, timestamp)
			formats := []string{"page", "slides", "html", "markdown", "mermaid"}
			for i, format := range formats {
				document := ""
				if format == "html" {
					document = "<!doctype html><html><head></head><body>Original</body></html>"
				}
				run(`INSERT INTO posts (seq, id, user_id, team_id, persona_id, slug, title,
					body_markdown, body_html, body_text, render_version, status, visibility, created_at, updated_at,
					published_at, format, artifact_html)`+override+`
					VALUES ($1, $2, 'author', 'default', 1, $2, '', 'source', '<p>Original</p>', 'priorindex',
						1, 'published', 'team', $3, $3, $3, $2, $4)`, i+20, format, timestamp, document)
				run(`INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status,
					visibility, created_at, format, artifact_html, audience_team_id, audience_team_name)
					VALUES ($1, 1, '', '', 'historical', 'published', 'team', $2, $1, $3, 'default', 'Historic Team')`,
					format, timestamp, document)
			}
			var rowID int64
			const highWater = 1000
			if engine == "sqlite" {
				if err := old.QueryRowContext(ctx, `SELECT rowid FROM post_revisions WHERE post_id = 'mermaid'`).Scan(&rowID); err != nil {
					t.Fatal(err)
				}
				run(`INSERT INTO posts (seq, id, user_id, team_id, persona_id, slug, body_markdown, body_html,
					body_text, render_version, status, visibility, created_at, updated_at)
					VALUES ($1, 'deleted', 'author', 'default', 1, 'deleted', '', '', '', 1, 'draft', 'private', 42, 42)`, highWater)
				run(`DELETE FROM posts WHERE id = 'deleted'`)
			} else {
				run(`INSERT INTO post_search (post_seq, document)
					SELECT seq, to_tsvector('arto_search', body_text) FROM posts`)
				run(fmt.Sprintf("SELECT setval(pg_get_serial_sequence('posts', 'seq'), %d)", highWater))
			}
			db := reopen()
			var n int
			count := func(q string, want int) {
				t.Helper()
				if err := db.Read.QueryRowContext(ctx, q).Scan(&n); err != nil || n != want {
					t.Fatalf("%s returned %d, %v; want %d", q, n, err, want)
				}
			}
			count("SELECT count(*) FROM schema_migrations WHERE version = 14", 1)
			count(`SELECT count(*) FROM posts p JOIN post_revisions r ON r.post_id = p.id
				WHERE p.title = '' AND p.format = r.format AND p.body_markdown = 'source'
				AND r.body_markdown = 'historical' AND r.audience_team_name = 'Historic Team'
				AND r.audience_team_id = 'default' AND p.artifact_html = r.artifact_html
				AND p.file_source_id IS NULL AND r.file_source_id IS NULL`, 5)
			if engine == "sqlite" {
				count("SELECT count(*) FROM posts_fts WHERE posts_fts MATCH 'priorindex' AND rowid BETWEEN 20 AND 24", 5)
				count("SELECT rowid FROM post_revisions WHERE post_id = 'mermaid'", int(rowID))
				count("SELECT count(*) FROM pragma_foreign_key_check", 0)
				// Includes posts_team_id_key for same-team group references.
				count(`SELECT count(*) FROM sqlite_schema WHERE type = 'index' AND tbl_name = 'posts' AND name LIKE 'posts_%'`, 11)
			} else {
				count("SELECT count(*) FROM post_search WHERE document @@ to_tsquery('arto_search', 'priorindex')", 5)
			}
			var seq int
			err := db.Write.QueryRowContext(ctx, `INSERT INTO posts
				(id, user_id, team_id, persona_id, slug, body_markdown, body_html, body_text, render_version,
				status, visibility, created_at, updated_at)
				VALUES ('new', 'author', 'default', 1, 'new', 'new', 'new', 'new', 1, 'draft', 'private', $1, $1)
				RETURNING seq`, timestamp).Scan(&seq)
			if err != nil || seq != highWater+1 {
				t.Fatalf("new post seq = %d, %v; want %d", seq, err, highWater+1)
			}
			if _, err := db.Write.ExecContext(ctx, "UPDATE posts SET format = 'txt' WHERE id = 'new'"); err == nil {
				t.Fatal("file post without descriptor passed constraints")
			}
		})
	}
}
