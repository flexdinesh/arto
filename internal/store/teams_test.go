package store_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/store/storetest"
)

// teamOwnershipVersion is the migration that makes teams own content.
const teamOwnershipVersion = 10

// oldEngine opens an empty database on schema version and returns a raw
// handle to it, the time argument its seeds use and a way to open it at the
// latest version (migrating it).
type oldEngine struct {
	name   string
	sqlite bool
	old    func(t *testing.T, version int) (raw *sql.DB, at any, open func(t *testing.T) *store.DB)
}

var oldEngines = []oldEngine{
	{"postgres", false, func(t *testing.T, version int) (*sql.DB, any, func(*testing.T) *store.DB) {
		url := storetest.EmptyURL(t)
		return store.OldPostgres(t, url, version), storeEpoch,
			func(t *testing.T) *store.DB { return storetest.OpenURL(t, url) }
	}},
	{"sqlite", true, func(t *testing.T, version int) (*sql.DB, any, func(*testing.T) *store.DB) {
		path := filepath.Join(t.TempDir(), "local", "arto.db")
		return store.OldSQLite(t, path, version), storeEpoch.UnixMicro(),
			func(t *testing.T) *store.DB {
				db, err := store.OpenSQLite(t.Context(), path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				return db
			}
	}},
}

func seed(t *testing.T, raw *sql.DB, stmts []string, args ...any) {
	t.Helper()
	for _, stmt := range stmts {
		stmtArgs := args
		if !strings.Contains(stmt, "$") {
			stmtArgs = nil
		}
		if _, err := raw.ExecContext(t.Context(), stmt, stmtArgs...); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}
}

// expect fails unless every query counts exactly one row.
func expect(t *testing.T, db *store.DB, queries map[string]string) {
	t.Helper()
	for name, q := range queries {
		if n := count(t, db, q); n != 1 {
			t.Errorf("%s: %d rows, want 1", name, n)
		}
	}
}

// Upgrading a deployed database creates the default team, moves every
// account into it (instance admins as its admins), keeps shared teams with a
// slug and admin roles, moves shared artifacts into their team, stores
// unlisted as link and gives media, OAuth grants, preferences and signup
// invites the default team. Personal teams are gone. Reopening changes
// nothing.
func TestTeamOwnershipUpgradeDeployed(t *testing.T) {
	t.Parallel()
	for _, e := range oldEngines {
		t.Run(e.name, func(t *testing.T) {
			t.Parallel()
			raw, at, open := e.old(t, teamOwnershipVersion-1)
			seed(t, raw, []string{
				`INSERT INTO users (id, email, email_normalized, display_name, role, created_at, updated_at, disabled_at) VALUES
					('admin', 'A@example.com', 'a@example.com', 'Admin', 'admin', $1, $1, NULL),
					('member', 'M@example.com', 'm@example.com', 'Member', 'member', $1, $1, NULL),
					('gone', 'G@example.com', 'g@example.com', 'Gone', 'member', $1, $1, $1)`,
				`INSERT INTO teams (id, kind, personal_owner_id, name, created_at, updated_at) VALUES
					('personal-admin', 'personal', 'admin', NULL, $1, $1),
					('crew', 'shared', NULL, 'Crew', $1, $1)`,
				`INSERT INTO team_members (team_id, user_id, role, created_at, updated_at) VALUES
					('crew', 'admin', 'owner', $1, $1), ('crew', 'member', 'member', $1, $1)`,
				`INSERT INTO personas (user_id, handle, name, created_at, updated_at) VALUES ('admin', 'writer', 'Writer', $1, $1)`,
				`INSERT INTO posts (id, user_id, persona_id, slug, body_markdown, body_html, body_text, render_version,
					status, visibility, created_at, updated_at, published_at, audience_team_id, audience_team_kind)
					SELECT v.id, 'admin', p.id, v.id, '', '', '', 1, v.status, v.visibility, $1, $1, $1, v.team, v.kind
					FROM personas p, (SELECT 'p-private' AS id, 'published' AS status, 'private' AS visibility, NULL AS team, NULL AS kind
						UNION ALL SELECT 'p-link', 'published', 'unlisted', NULL, NULL
						UNION ALL SELECT 'p-team', 'published', 'team', 'crew', 'shared'
						UNION ALL SELECT 'p-draft', 'draft', 'private', NULL, NULL) v`,
				`INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility, created_at,
					audience_team_id, audience_team_name) VALUES
					('p-link', 1, '', '', '', 'published', 'unlisted', $1, NULL, NULL),
					('p-team', 1, '', '', '', 'published', 'team', $1, 'crew', 'Crew')`,
				`INSERT INTO post_preferences (user_id, new_posts_unlisted, updated_at) VALUES ('admin', true, $1), ('member', false, $1)`,
				`INSERT INTO images (id, content_type, ext, width, height, size, storage_key, created_at)
					VALUES ('img', 'image/png', 'png', 1, 1, 4, 'media/img', $1)`,
				`INSERT INTO image_owners (image_id, user_id, alt, created_at) VALUES ('img', 'admin', 'Alt', $1)`,
				`INSERT INTO oauth_connections (id, user_id, client_id, client_name, resource, scopes, created_at, expires_at, absolute_expires_at)
					VALUES ('conn', 'admin', 'client', 'Agent', 'https://example.com/mcp', 'mcp', $1, $1, $1)`,
				`INSERT INTO oauth_consents (user_id, client_id, scopes, expires_at) VALUES ('admin', 'client', 'mcp', $1)`,
				`UPDATE installation SET mode = 'deployed', bootstrap_complete = true`,
			}, at)
			seed(t, raw, []string{
				`INSERT INTO team_invites (id, token_hash, team_id, role, email_normalized, created_by, created_at, expires_at)
					VALUES ('ti', $2, 'crew', 'owner', 'o@example.com', 'admin', $1, $1)`,
			}, at, []byte{1})
			seed(t, raw, []string{
				`INSERT INTO invites (id, token_hash, kind, email_normalized, user_id, created_by, created_at, expires_at) VALUES
					('signup', $2, 'signup', 'new@example.com', NULL, 'admin', $1, $1),
					('reset', $3, 'set_password', '', 'member', 'admin', $1, $1)`,
			}, at, []byte{2}, []byte{3})
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}

			for range 2 {
				db := open(t)
				if n := count(t, db, "SELECT count(*) FROM teams"); n != 2 {
					t.Errorf("teams = %d, want default and crew", n)
				}
				if n := count(t, db, "SELECT count(*) FROM team_members"); n != 5 {
					t.Errorf("memberships = %d, want 5", n)
				}
				if n := count(t, db, "SELECT count(*) FROM team_post_preferences"); n != 2 {
					t.Errorf("post preferences = %d, want 2", n)
				}
				if n := count(t, db, "SELECT count(*) FROM schema_migrations WHERE version = 10"); n != 1 {
					t.Errorf("team ownership migration recorded %d times", n)
				}
				expect(t, db, map[string]string{
					"default team": `SELECT count(*) FROM teams t JOIN installation i ON i.team_id = t.id
						WHERE t.id = 'default' AND t.slug = 'default' AND t.name = 'Default team'
						AND t.default_visibility = 'private' AND i.mode = 'deployed'`,
					"shared team":           `SELECT count(*) FROM teams WHERE id = 'crew' AND slug = 'team-crew' AND name = 'Crew' AND default_visibility = 'private'`,
					"admin in default":      `SELECT count(*) FROM team_members WHERE team_id = 'default' AND user_id = 'admin' AND role = 'admin'`,
					"member in default":     `SELECT count(*) FROM team_members WHERE team_id = 'default' AND user_id = 'member' AND role = 'member'`,
					"disabled in default":   `SELECT count(*) FROM team_members WHERE team_id = 'default' AND user_id = 'gone' AND role = 'member'`,
					"crew owner is admin":   `SELECT count(*) FROM team_members WHERE team_id = 'crew' AND user_id = 'admin' AND role = 'admin'`,
					"crew member":           `SELECT count(*) FROM team_members WHERE team_id = 'crew' AND user_id = 'member' AND role = 'member'`,
					"owner invite is admin": `SELECT count(*) FROM team_invites WHERE id = 'ti' AND team_id = 'crew' AND role = 'admin'`,
					"private post":          `SELECT count(*) FROM posts WHERE id = 'p-private' AND team_id = 'default' AND visibility = 'private'`,
					"unlisted is link":      `SELECT count(*) FROM posts WHERE id = 'p-link' AND team_id = 'default' AND visibility = 'link'`,
					"shared post in team":   `SELECT count(*) FROM posts WHERE id = 'p-team' AND team_id = 'crew' AND visibility = 'team'`,
					"draft":                 `SELECT count(*) FROM posts WHERE id = 'p-draft' AND team_id = 'default' AND visibility = 'private'`,
					"link revision":         `SELECT count(*) FROM post_revisions WHERE post_id = 'p-link' AND visibility = 'link'`,
					"team revision": `SELECT count(*) FROM post_revisions WHERE post_id = 'p-team' AND visibility = 'team'
						AND audience_team_id = 'crew' AND audience_team_name = 'Crew'`,
					"unlisted preference": `SELECT count(*) FROM team_post_preferences WHERE team_id = 'default' AND user_id = 'admin' AND default_visibility = 'link'`,
					"private preference":  `SELECT count(*) FROM team_post_preferences WHERE team_id = 'default' AND user_id = 'member' AND default_visibility = 'private'`,
					"image owner":         `SELECT count(*) FROM image_owners WHERE image_id = 'img' AND team_id = 'default' AND user_id = 'admin' AND alt = 'Alt'`,
					"oauth connection":    `SELECT count(*) FROM oauth_connections WHERE id = 'conn' AND team_id = 'default'`,
					"oauth consent":       `SELECT count(*) FROM oauth_consents WHERE user_id = 'admin' AND team_id = 'default' AND client_id = 'client'`,
					"signup invite":       `SELECT count(*) FROM team_invites WHERE id = 'signup' AND team_id = 'default' AND role = 'member'`,
					"set-password link":   `SELECT count(*) FROM invites WHERE id = 'reset' AND kind = 'set_password'`,
				})
				if e.sqlite {
					if n := count(t, db, "SELECT count(*) FROM pragma_foreign_key_check"); n != 0 {
						t.Errorf("foreign key violations = %d", n)
					}
				}
			}
		})
	}
}

// Upgrading a local database puts the owner and their content in the default
// team; unlisted (metadata locally) becomes private. The owner still boots.
func TestTeamOwnershipUpgradeLocal(t *testing.T) {
	t.Parallel()
	for _, e := range oldEngines {
		t.Run(e.name, func(t *testing.T) {
			t.Parallel()
			raw, at, open := e.old(t, teamOwnershipVersion-1)
			seed(t, raw, []string{
				`INSERT INTO users (id, display_name, role, created_at, updated_at) VALUES ('owner', 'Local owner', 'admin', $1, $1)`,
				`UPDATE installation SET mode = 'local', owner_id = 'owner', bootstrap_complete = true`,
				`INSERT INTO personas (user_id, handle, name, created_at, updated_at) VALUES ('owner', 'writer', 'Writer', $1, $1)`,
				`INSERT INTO posts (id, user_id, persona_id, slug, body_markdown, body_html, body_text, render_version,
					status, visibility, created_at, updated_at, published_at)
					SELECT 'note', 'owner', id, 'note', 'Teamword', '<p>Teamword</p>', 'Teamword', 1, 'published', 'unlisted', $1, $1, $1
					FROM personas`,
				`INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility, created_at)
					VALUES ('note', 1, '', '', '', 'published', 'unlisted', $1)`,
				`INSERT INTO post_preferences (user_id, new_posts_unlisted, updated_at) VALUES ('owner', true, $1)`,
			}, at)
			if e.sqlite {
				// FTS rowids are post sequence numbers: the rebuild keeps them
				// and the sequence high-water mark.
				seed(t, raw, []string{
					`INSERT INTO posts (seq, id, user_id, persona_id, slug, body_markdown, body_html, body_text, render_version,
						status, visibility, created_at, updated_at) VALUES (1000, 'deleted', 'owner', 1, 'deleted', '', '', '', 1, 'draft', 'private', $1, $1)`,
					`DELETE FROM posts WHERE id = 'deleted'`,
				}, at)
			}
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}

			for range 2 {
				db := open(t)
				expect(t, db, map[string]string{
					"local team":     `SELECT count(*) FROM installation i JOIN teams t ON t.id = i.team_id WHERE t.id = 'default' AND i.mode = 'local'`,
					"owner is admin": `SELECT count(*) FROM team_members WHERE team_id = 'default' AND user_id = 'owner' AND role = 'admin'`,
					"post":           `SELECT count(*) FROM posts WHERE id = 'note' AND team_id = 'default' AND visibility = 'private'`,
					"revision":       `SELECT count(*) FROM post_revisions WHERE post_id = 'note' AND visibility = 'private'`,
					"preference":     `SELECT count(*) FROM team_post_preferences WHERE team_id = 'default' AND user_id = 'owner' AND default_visibility = 'private'`,
				})
				owner, err := db.BootstrapLocal(t.Context(), seedCounter(new(int)))
				if err != nil || owner.ID != "owner" || owner.TeamID != store.DefaultTeamID {
					t.Fatalf("BootstrapLocal after upgrade = %+v, %v", owner, err)
				}
				if e.sqlite {
					expect(t, db, map[string]string{
						"indexed post": `SELECT count(*) FROM posts_fts f JOIN posts p ON p.seq = f.rowid
							WHERE posts_fts MATCH 'teamword' AND p.id = 'note'`,
					})
				}
			}
			if e.sqlite {
				db := open(t)
				if _, err := db.Write.ExecContext(t.Context(), `INSERT INTO posts (id, user_id, team_id, persona_id, slug,
					body_markdown, body_html, body_text, render_version, status, visibility, created_at, updated_at)
					VALUES ('fresh', 'owner', 'default', 1, 'fresh', 'Runbook', '<p>Runbook</p>', 'Runbook', 1, 'draft', 'private', 1, 1)`); err != nil {
					t.Fatal(err)
				}
				expect(t, db, map[string]string{
					"new post seq": `SELECT count(*) FROM posts_fts WHERE posts_fts MATCH 'runbook' AND rowid = 1001`,
				})
			}
		})
	}
}

// A fresh database has no team until the first account.
func TestTeamOwnershipFresh(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		if n := count(t, db, "SELECT count(*) FROM teams") + count(t, db, "SELECT count(*) FROM installation WHERE team_id IS NOT NULL"); n != 0 {
			t.Errorf("fresh database has %d team rows", n)
		}
	})
}

// Both engines enforce the same team, membership and post rules.
func TestTeamConstraints(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := t.Context()
		at := db.TimeArg(storeEpoch)
		storetest.InsertOwner(t, db, "a", "A", storeEpoch)
		storetest.InsertOwner(t, db, "b", "B", storeEpoch)
		for _, stmt := range []string{
			`INSERT INTO teams (id, slug, name, created_at, updated_at) VALUES ('s1', 'design', 'Design', $1, $1)`,
			`INSERT INTO team_members (team_id, user_id, role, created_at, updated_at) VALUES ('s1', 'a', 'admin', $1, $1)`,
			`INSERT INTO personas (user_id, handle, name, created_at, updated_at) VALUES ('a', 'writer', 'Writer', $1, $1)`,
		} {
			if _, err := db.Write.ExecContext(ctx, stmt, at); err != nil {
				t.Fatalf("valid rows: %v", err)
			}
		}
		post := func(team, visibility string) string {
			return `INSERT INTO posts (id, user_id, team_id, persona_id, slug, body_markdown, body_html, body_text,
				render_version, status, visibility, created_at, updated_at)
				SELECT 'p', 'a', ` + team + `, id, 'p', '', '', '', 1, 'draft', '` + visibility + `', $1, $1 FROM personas`
		}
		for name, stmt := range map[string]string{
			"duplicate slug":         `INSERT INTO teams (id, slug, name, created_at, updated_at) VALUES ('s2', 'design', 'S', $1, $1)`,
			"short slug":             `INSERT INTO teams (id, slug, name, created_at, updated_at) VALUES ('s2', 'x', 'S', $1, $1)`,
			"empty name":             `INSERT INTO teams (id, slug, name, created_at, updated_at) VALUES ('s2', 'ops', '', $1, $1)`,
			"link team default":      `INSERT INTO teams (id, slug, name, default_visibility, created_at, updated_at) VALUES ('s2', 'ops', 'S', 'link', $1, $1)`,
			"owner role":             `INSERT INTO team_members (team_id, user_id, role, created_at, updated_at) VALUES ('s1', 'b', 'owner', $1, $1)`,
			"duplicate membership":   `INSERT INTO team_members (team_id, user_id, role, created_at, updated_at) VALUES ('s1', 'a', 'member', $1, $1)`,
			"membership of nobody":   `INSERT INTO team_members (team_id, user_id, role, created_at, updated_at) VALUES ('s1', 'nobody', 'member', $1, $1)`,
			"membership of no team":  `INSERT INTO team_members (team_id, user_id, role, created_at, updated_at) VALUES ('s9', 'b', 'member', $1, $1)`,
			"post without team":      post("NULL", "private"),
			"post of a missing team": post("'s9'", "private"),
			"unlisted post":          post("'s1'", "unlisted"),
		} {
			if _, err := db.Write.ExecContext(ctx, stmt, at); err == nil {
				t.Errorf("accepted %s", name)
			}
		}
		if _, err := db.Write.ExecContext(ctx, post("'s1'", "link"), at); err != nil {
			t.Errorf("link post: %v", err)
		}
		if _, err := db.Write.ExecContext(ctx, `DELETE FROM users WHERE id = 'b'`); err != nil {
			t.Fatal(err)
		}
		if n := count(t, db, "SELECT count(*) FROM team_members WHERE user_id = 'b'"); n != 0 {
			t.Errorf("deleted account left %d memberships", n)
		}
	})
}

// JoinDefaultTeam creates the default team with the first account, records it
// on the installation, and commits and rolls back with the account; a second
// membership for the same account is a unique violation.
func TestJoinDefaultTeam(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		insertUser := func(tx *store.WriteTx, id string) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO users (id, display_name, created_at, updated_at)
				VALUES ($1, $1, $2, $2)`, id, db.TimeArg(storeEpoch))
			return err
		}
		join := func(id, role string) error {
			return db.Tx(ctx, func(tx *store.WriteTx) error {
				if err := insertUser(tx, id); err != nil {
					return err
				}
				return store.JoinDefaultTeam(ctx, tx, id, role)
			})
		}
		errBoom := errors.New("boom")
		err := db.Tx(ctx, func(tx *store.WriteTx) error {
			if err := insertUser(tx, "rolled"); err != nil {
				return err
			}
			if err := store.JoinDefaultTeam(ctx, tx, "rolled", store.TeamRoleAdmin); err != nil {
				return err
			}
			return errBoom
		})
		if !errors.Is(err, errBoom) {
			t.Fatalf("Tx = %v, want boom", err)
		}
		if n := count(t, db, "SELECT count(*) FROM teams") + count(t, db, "SELECT count(*) FROM installation WHERE team_id IS NOT NULL"); n != 0 {
			t.Fatalf("rolled back account left %d team rows", n)
		}
		if err := db.Tx(ctx, func(tx *store.WriteTx) error {
			return store.JoinDefaultTeam(ctx, tx, "nobody", store.TeamRoleMember)
		}); err == nil {
			t.Error("joined a missing user")
		}
		if err := join("first", store.TeamRoleAdmin); err != nil {
			t.Fatal(err)
		}
		if err := join("second", store.TeamRoleMember); err != nil {
			t.Fatal(err)
		}
		err = db.Tx(ctx, func(tx *store.WriteTx) error {
			return store.JoinDefaultTeam(ctx, tx, "second", store.TeamRoleMember)
		})
		if !store.IsUniqueViolation(err) {
			t.Errorf("second membership = %v, want unique violation", err)
		}
		expect(t, db, map[string]string{
			"default team": `SELECT count(*) FROM teams t JOIN installation i ON i.team_id = t.id
				WHERE t.id = 'default' AND t.slug = 'default' AND t.default_visibility = 'private'`,
			"admin":  `SELECT count(*) FROM team_members WHERE team_id = 'default' AND user_id = 'first' AND role = 'admin'`,
			"member": `SELECT count(*) FROM team_members WHERE team_id = 'default' AND user_id = 'second' AND role = 'member'`,
		})
	})
}

// CreateInstallationTeam names the installation team at setup, records it
// on the installation and makes the first account its admin.
func TestCreateInstallationTeam(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := t.Context()
		if err := db.Tx(ctx, func(tx *store.WriteTx) error {
			if _, err := tx.ExecContext(ctx, `INSERT INTO users (id, display_name, role, created_at, updated_at)
				VALUES ('first', 'First', 'admin', $1, $1)`, db.TimeArg(storeEpoch)); err != nil {
				return err
			}
			return store.CreateInstallationTeam(ctx, tx, "first", "Acme", "acme")
		}); err != nil {
			t.Fatal(err)
		}
		expect(t, db, map[string]string{
			"team": `SELECT count(*) FROM teams t JOIN installation i ON i.team_id = t.id
				WHERE t.id = 'default' AND t.slug = 'acme' AND t.name = 'Acme' AND t.default_visibility = 'private'`,
			"admin": `SELECT count(*) FROM team_members WHERE team_id = 'default' AND user_id = 'first' AND role = 'admin'`,
		})
	})
}

// The local owner gets the default team, as its admin, with the bootstrap; a
// failed bootstrap leaves neither.
func TestLocalBootstrapTeam(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := t.Context()
		errSeed := errors.New("seed failed")
		_, err := db.BootstrapLocal(ctx, func(*store.WriteTx, store.LocalOwner) error { return errSeed })
		if !errors.Is(err, errSeed) {
			t.Fatalf("failing bootstrap = %v", err)
		}
		if n := count(t, db, "SELECT count(*) FROM teams"); n != 0 {
			t.Fatalf("failed bootstrap left %d teams", n)
		}
		owner, err := db.BootstrapLocal(ctx, seedCounter(new(int)))
		if err != nil || owner.TeamID != store.DefaultTeamID {
			t.Fatalf("first bootstrap = %+v, %v; want team %q", owner, err, store.DefaultTeamID)
		}
		for range 2 {
			// The persisted read returns the same owner and team.
			again, err := db.BootstrapLocal(ctx, seedCounter(new(int)))
			if err != nil || again != owner || again.TeamID != store.DefaultTeamID {
				t.Fatalf("restart = %+v, %v", again, err)
			}
		}
		expect(t, db, map[string]string{
			"owner is the team admin": `SELECT count(*) FROM installation i
				JOIN team_members m ON m.team_id = i.team_id AND m.user_id = i.owner_id
				WHERE i.team_id = 'default' AND m.role = 'admin'`,
		})
		if n := count(t, db, "SELECT count(*) FROM teams"); n != 1 {
			t.Errorf("teams = %d, want 1", n)
		}
	})
}

// Upgrading to invite-only accounts turns the newest pending signup invite
// per email into a team invitation with the same token hash and drops every
// signup invite, open signup and the invites team columns; set-password
// links stay.
func TestSignupInvitesFold(t *testing.T) {
	t.Parallel()
	for _, e := range oldEngines {
		t.Run(e.name, func(t *testing.T) {
			t.Parallel()
			raw, at, open := e.old(t, teamOwnershipVersion)
			seed(t, raw, []string{
				`INSERT INTO users (id, email, email_normalized, display_name, role, created_at, updated_at) VALUES
					('admin', 'A@example.com', 'a@example.com', 'Admin', 'admin', $1, $1),
					('member', 'M@example.com', 'm@example.com', 'Member', 'member', $1, $1)`,
				`INSERT INTO teams (id, slug, name, default_visibility, created_at, updated_at) VALUES ('default', 'default', 'Default team', 'private', $1, $1)`,
				`UPDATE installation SET mode = 'deployed', bootstrap_complete = true, team_id = 'default'`,
			}, at)
			seed(t, raw, []string{
				`INSERT INTO invites (id, token_hash, kind, email_normalized, user_id, created_by, created_at, expires_at, used_at, revoked_at, team_id, role) VALUES
					('new-2', $2, 'signup', 'new@example.com', NULL, 'admin', $1, $1, NULL, NULL, 'default', 'member'),
					('new-1', $3, 'signup', 'new@example.com', NULL, 'admin', $1, $1, NULL, NULL, 'default', 'member'),
					('used', $4, 'signup', 'used@example.com', NULL, 'admin', $1, $1, $1, NULL, 'default', 'member'),
					('revoked', $5, 'signup', 'revoked@example.com', NULL, 'admin', $1, $1, NULL, $1, 'default', 'member'),
					('legacy', $6, 'signup', '', NULL, 'admin', $1, $1, NULL, NULL, 'default', 'member'),
					('reset', $7, 'set_password', '', 'member', 'admin', $1, $1, NULL, NULL, NULL, NULL)`,
			}, at, []byte{1}, []byte{2}, []byte{3}, []byte{4}, []byte{5}, []byte{6})
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				db := open(t)
				expect(t, db, map[string]string{
					"folded invite": `SELECT count(*) FROM team_invites WHERE id = 'new-2' AND team_id = 'default'
						AND role = 'member' AND email_normalized = 'new@example.com' AND used_at IS NULL AND revoked_at IS NULL`,
					"set-password link": `SELECT count(*) FROM invites WHERE id = 'reset' AND kind = 'set_password'`,
					"settings row":      `SELECT count(*) FROM instance_settings WHERE password_signup`,
				})
				if n := count(t, db, "SELECT count(*) FROM team_invites"); n != 1 {
					t.Errorf("team invites = %d, want only the newest live invite", n)
				}
				if n := count(t, db, "SELECT count(*) FROM invites"); n != 1 {
					t.Errorf("invites = %d, want only the set-password link", n)
				}
				var hash []byte
				if err := db.Read.QueryRowContext(t.Context(), `SELECT token_hash FROM team_invites WHERE id = 'new-2'`).Scan(&hash); err != nil || len(hash) != 1 || hash[0] != 1 {
					t.Errorf("folded token hash = %v, %v", hash, err)
				}
				if _, err := db.Write.ExecContext(t.Context(), `INSERT INTO invites (id, token_hash, kind, email_normalized, created_by, created_at, expires_at)
					VALUES ('s', $1, 'signup', 'x@example.com', 'admin', $2, $2)`, []byte{9}, db.TimeArg(storeEpoch)); err == nil {
					t.Error("accepted a signup invite")
				}
				for _, q := range []string{"SELECT signup_open FROM instance_settings", "SELECT team_id FROM invites"} {
					if _, err := db.Read.ExecContext(t.Context(), q); err == nil {
						t.Errorf("%s: column still exists", q)
					}
				}
				if e.sqlite {
					if n := count(t, db, "SELECT count(*) FROM pragma_foreign_key_check"); n != 0 {
						t.Errorf("foreign key violations = %d", n)
					}
				}
			}
		})
	}
}
