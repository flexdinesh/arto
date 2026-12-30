package store_test

import (
	"testing"

	"github.com/flexdinesh/arto/internal/store/storetest"
)

// Both tables enforce the format/source relationship and a byte limit,
// including multibyte text that would pass a character-count-only check.
// Postgres only: the limit is checked with repeat(), which SQLite lacks.
func TestHTMLArtifactConstraints(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := storetest.Open(t)
	if _, err := db.Write.ExecContext(ctx, `
INSERT INTO users (id, display_name, created_at, updated_at) VALUES ('author', 'Author', now(), now());
INSERT INTO teams (id, slug, name, created_at, updated_at) VALUES ('default', 'default', 'Default team', now(), now());
WITH persona AS (
  INSERT INTO personas (user_id, handle, name, created_at, updated_at)
  VALUES ('author', 'author', 'Author', now(), now()) RETURNING id
), added AS (
  INSERT INTO posts (id, user_id, team_id, persona_id, slug, title, body_markdown, body_html, body_text,
    render_version, status, visibility, created_at, updated_at)
  SELECT 'page-before', 'author', 'default', persona.id, 'page-before', 'Title', 'Body', '<p>Body</p>',
    'Body', 1, 'draft', 'private', now(), now()
  FROM persona
  RETURNING id
)
INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility, created_at)
SELECT id, 1, 'Title', '', 'Body', 'draft', 'private', now() FROM added`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	for _, table := range []struct{ name, key string }{{"posts", "id"}, {"post_revisions", "post_id"}} {
		for name, fields := range map[string]string{
			"missing source":     "format = 'html'",
			"source on page":     "artifact_html = '<html><head></head><body></body></html>'",
			"source on markdown": "format = 'markdown', artifact_html = '<html><head></head><body></body></html>'",
			"retired format":     "format = 'article'",
			"unknown format":     "format = 'deck'",
			"oversized bytes":    "format = 'html', artifact_html = repeat('é', 524289)",
		} {
			_, err := db.Write.ExecContext(ctx, "UPDATE "+table.name+" SET "+fields+" WHERE "+table.key+" = 'page-before'")
			if err == nil {
				t.Errorf("%s accepted %s", table.name, name)
			}
		}
		if _, err := db.Write.ExecContext(ctx, "UPDATE "+table.name+" SET format = 'markdown' WHERE "+table.key+" = 'page-before'"); err != nil {
			t.Errorf("%s rejects Markdown without HTML source: %v", table.name, err)
		}
		source := "<!doctype html>\n<html><head></head><body>Updated</body></html>\n"
		if _, err := db.Write.ExecContext(ctx, "UPDATE "+table.name+" SET format = 'html', artifact_html = $1 WHERE "+table.key+" = 'page-before'", source); err != nil {
			t.Errorf("%s rejects valid HTML source: %v", table.name, err)
		}
		var stored string
		if err := db.Read.QueryRowContext(ctx, "SELECT artifact_html FROM "+table.name+" WHERE "+table.key+" = 'page-before'").Scan(&stored); err != nil || stored != source {
			t.Errorf("%s source changed: %q, %v", table.name, stored, err)
		}
	}
}
