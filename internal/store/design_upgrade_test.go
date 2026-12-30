package store_test

import (
	"strings"
	"testing"
)

// Migration 24 rebuilds the SQLite post tables, so later columns must survive.
func TestDesignFormatUpgradeFrom23(t *testing.T) {
	t.Parallel()
	for _, e := range oldEngines {
		t.Run(e.name, func(t *testing.T) {
			t.Parallel()
			old, at, reopen := e.old(t, 23)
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
				VALUES ('original', 'picture', 'image', $1, 1, $2, 'image/png', 'map.png', 1)`,
				"artifact-files/original/"+strings.Repeat("a", 32), strings.Repeat("b", 64)); err != nil {
				t.Fatal(err)
			}
			for _, q := range []string{
				`INSERT INTO posts (id, user_id, team_id, persona_id, slug, title, body_markdown, body_html, body_text,
					render_version, status, visibility, created_at, updated_at, format, file_source_id, alt_text)
					SELECT 'picture', 'author', 'default', id, 'map', 'Map', '', '', '', 1, 'draft', 'private', $1, $1, 'image', 'original', 'A map'
					FROM personas`,
				`INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility, created_at,
					format, file_source_id, slug, cover_image_url, canonical_url, alt_text)
					VALUES ('picture', 1, 'Map', '', '', 'draft', 'private', $1, 'image', 'original', 'map', '', '', 'A map')`,
			} {
				if _, err := tx.ExecContext(ctx, q, at); err != nil {
					t.Fatal(err)
				}
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}

			db := reopen(t)
			const insert = `INSERT INTO posts (id, user_id, team_id, persona_id, slug, title, body_markdown, body_html, body_text,
				render_version, status, visibility, created_at, updated_at, format, artifact_html, screen_count)
				SELECT 'preview', 'author', 'default', id, 'preview', 'Preview', '', '', '', 1, 'draft', 'private', $1, $1, 'design', '<html>', `
			if _, err := db.Write.ExecContext(ctx, insert+`0 FROM personas`, at); err == nil {
				t.Fatal("a design without screens passed constraints")
			}
			if _, err := db.Write.ExecContext(ctx, insert+`2 FROM personas`, at); err != nil {
				t.Fatal(err)
			}
			expect(t, db, map[string]string{
				"file post and revision": `SELECT count(*) FROM posts p JOIN post_revisions r ON r.post_id = p.id
					WHERE p.id = 'picture' AND p.file_source_id = 'original' AND p.alt_text = 'A map' AND p.screen_count = 0
						AND r.file_source_id = 'original' AND r.alt_text = 'A map' AND r.slug = 'map'`,
				"design": `SELECT count(*) FROM posts WHERE id = 'preview' AND screen_count = 2`,
			})
		})
	}
}
