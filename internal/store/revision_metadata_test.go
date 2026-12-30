package store_test

import "testing"

func TestRevisionMetadataUpgrade(t *testing.T) {
	t.Parallel()
	for _, engine := range oldEngines {
		t.Run(engine.name, func(t *testing.T) {
			t.Parallel()
			raw, at, open := engine.old(t, 13)
			seed(t, raw, []string{
				`INSERT INTO users (id, email, email_normalized, display_name, role, created_at, updated_at)
					VALUES ('author', 'owner@example.com', 'owner@example.com', 'Owner', 'admin', $1, $1)`,
				`INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('crew', 'Crew', 'crew', $1, $1)`,
				`INSERT INTO team_members (team_id, user_id, role, created_at, updated_at)
					VALUES ('crew', 'author', 'admin', $1, $1)`,
				`INSERT INTO personas (user_id, handle, name, created_at, updated_at)
					VALUES ('author', 'writer', 'Writer', $1, $1)`,
				`INSERT INTO posts (id, user_id, persona_id, slug, title, body_markdown, body_html, body_text,
					render_version, status, visibility, created_at, updated_at, published_at, team_id, version,
					cover_image_url, canonical_url)
					SELECT 'legacy', 'author', id, 'known-slug', 'Current title', 'Exact current source', '', '', 1,
						'published', 'private', $1, $1, $1, 'crew', 2, '/media/current.png', 'https://example.com/'
					FROM personas WHERE handle = 'writer'`,
				`INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility, created_at)
					VALUES ('legacy', 1, 'Historical title', '', 'Exact historical source', 'published', 'private', $1),
						('legacy', 2, 'Current title', '', 'Exact current source', 'published', 'private', $1)`,
			}, at)
			db := open(t)
			expect(t, db, map[string]string{
				"historical values stay unknown": `SELECT count(*) FROM post_revisions
					WHERE post_id = 'legacy' AND version = 1 AND title = 'Historical title'
						AND body_markdown = 'Exact historical source' AND slug IS NULL
						AND cover_image_url IS NULL AND canonical_url IS NULL`,
				"current values are recovered": `SELECT count(*) FROM post_revisions
					WHERE post_id = 'legacy' AND version = 2 AND title = 'Current title'
						AND body_markdown = 'Exact current source' AND slug = 'known-slug'
						AND cover_image_url = '/media/current.png' AND canonical_url = 'https://example.com/'`,
			})
		})
	}
}
