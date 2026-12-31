package e2e

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/crypto/argon2"

	"github.com/flexdinesh/arto/internal/store/storetest"
)

const (
	ownerEmail    = "ada@example.com"
	ownerPassword = "correct horse battery"
	ownerSession  = "seeded-browser-session"
	legacyPAT     = "arto_pat_aaaqeayeaudaocajbifqydiob4ibceqtcqkrmfyydenbwha5dypq6g5ul6"
	ownerArtifact = "<!doctype html><html><head></head><body>Original dashboard</body></html>"
)

// An admin with a browser session and private artifact seeded before first
// start can use both web and OAuth across replicas and a schema upgrade.
func TestDeployedAccountsAcrossReplicas(t *testing.T) {
	t.Parallel()
	dbURL := storetest.URL(t)
	db := openSQL(t, dbURL)
	seedOwner(t, db)
	p := start(t, webBinary, dbURL)
	expectDeployedMode(t, db)

	anon := browser(t)
	get(t, anon, p.base+"/admin").wantRedirect(t, "anonymous admin", "/login?next=%2Fadmin")
	get(t, anon, p.base+"/_/artifacts/dashboard").wantStatus(t, "anonymous private artifact", http.StatusSeeOther)
	owner := browser(t)
	owner.Jar.SetCookies(&url.URL{Scheme: "http", Host: strings.TrimPrefix(p.base, "http://")},
		[]*http.Cookie{{Name: webCookie, Value: ownerSession, Path: "/"}})
	expect(t, owner, p.base+"/admin", http.StatusOK)
	if body := expect(t, owner, p.base+"/_/artifacts/dashboard", http.StatusOK); !strings.Contains(body, "Original dashboard") {
		t.Errorf("artifact lost its content: %s", body)
	}
	signIn(t, browser(t), p, ownerEmail, ownerPassword, webCookie)
	grant := issueDeployedOAuth(t, p, p, owner, ownerEmail)
	verifyOwnerOAuth(t, p, grant.Access)

	baseConfig := fmt.Sprintf("base_url = %q", p.base)
	replica := start(t, webBinary, dbURL, `mode = "deployed"`, baseConfig)
	verifyDeployedAccounts(t, p, replica, owner, grant.Access)
	replica.stop(t)
	p.stop(t)

	seedLegacyPAT(t, db)
	upgraded := start(t, webBinary, dbURL, `mode = "deployed"`, baseConfig)
	var hasTokens bool
	if err := db.QueryRowContext(t.Context(), `SELECT to_regclass('tokens') IS NOT NULL`).Scan(&hasTokens); err != nil || hasTokens {
		t.Fatalf("PAT table present after upgrade: %v, %v", hasTokens, err)
	}
	var member int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM team_members
		WHERE team_id = 'default' AND user_id = 'original-owner' AND role = 'admin'`).Scan(&member); err != nil || member != 1 {
		t.Fatalf("existing admin's default team admin rows after upgrade = %d, %v; want 1", member, err)
	}
	assertLegacyPATRejected(t, upgraded)
	verifyOwnerOAuth(t, upgraded, grant.Access)
	verifyOwnerOAuth(t, upgraded, grant.refreshOn(t, upgraded, p.base))
	var via string
	if err := db.QueryRowContext(t.Context(), `SELECT via FROM post_revisions WHERE post_id = 'dashboard' AND version = 1`).Scan(&via); err != nil || via != "pat:Original PAT" {
		t.Fatalf("original revision audit = %q, %v", via, err)
	}
	for path, data := range map[string]string{
		"/p/dashboard--dashboard?panel=revisions": "/details",
		"/p/dashboard/revisions/1":                "/revisions/1",
		"/p/dashboard/revisions/1/diff":           "/revisions/1/diff",
	} {
		doc := reactDocument(t, owner, upgraded.base+path)
		body := readAPI(t, owner, upgraded.base+api+"/artifacts/dashboard"+data, &struct{}{})
		if !strings.Contains(body, "Legacy agent") || strings.Contains(doc+body, "Original PAT") {
			t.Errorf("%s did not label the original revision as Legacy agent", path)
		}
	}
	if strings.Contains(p.logs.String(), setupLogged) {
		t.Error("startup with an account issued a first-admin setup link")
	}
}

func TestPostgresModeFailurePrecedesStartupWrites(t *testing.T) {
	t.Parallel()
	t.Run("local mode on Postgres", func(t *testing.T) {
		t.Parallel()
		dbURL := storetest.EmptyURL(t)
		db := openSQL(t, dbURL)
		expectStartupFailure(t, "requires the local Arto service", "mode = \"local\"\n"+postgresTOML, "ARTO_E2E_DATABASE_URL="+dbURL)
		var migrated bool
		if err := db.QueryRowContext(t.Context(), `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&migrated); err != nil {
			t.Fatal(err)
		}
		if migrated {
			t.Error("rejected startup migrated the database")
		}
	})
	t.Run("persisted mode missing", func(t *testing.T) {
		t.Parallel()
		dbURL := storetest.URL(t)
		db := openSQL(t, dbURL)
		if _, err := db.ExecContext(t.Context(), `DELETE FROM installation`); err != nil {
			t.Fatal(err)
		}
		expectStartupFailure(t, "read persisted instance mode", "mode = \"deployed\"\n"+postgresTOML, "ARTO_E2E_DATABASE_URL="+dbURL)
		expectNoStartupWrites(t, db)
	})
	t.Run("database claimed by local mode", func(t *testing.T) {
		t.Parallel()
		dbURL := storetest.URL(t)
		db := openSQL(t, dbURL)
		// What the local service's first boot records (store.BootstrapLocal).
		if _, err := db.ExecContext(t.Context(), `INSERT INTO users (id, display_name, role, created_at, updated_at)
			VALUES ('local-owner', 'Local owner', 'admin', now(), now());
			INSERT INTO teams (id, slug, name, created_at, updated_at) VALUES ('default', 'default', 'Default team', now(), now());
			INSERT INTO team_members (team_id, user_id, role, created_at, updated_at) VALUES ('default', 'local-owner', 'admin', now(), now());
			UPDATE installation SET mode = 'local', owner_id = 'local-owner', bootstrap_complete = true, team_id = 'default'`); err != nil {
			t.Fatal(err)
		}
		expectStartupFailure(t, "the database is in local mode and cannot serve deployed mode",
			"mode = \"deployed\"\n"+postgresTOML, "ARTO_E2E_DATABASE_URL="+dbURL)
		var setup, pushKeys, oauthKeys int
		if err := db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM setup_token),
			(SELECT count(*) FROM push_keys), (SELECT count(*) FROM oauth_keys)`).Scan(&setup, &pushKeys, &oauthKeys); err != nil {
			t.Fatal(err)
		}
		if setup+pushKeys+oauthKeys != 0 {
			t.Errorf("rejected startup wrote setup tokens=%d, push keys=%d, OAuth keys=%d", setup, pushKeys, oauthKeys)
		}
	})
}

func expectDeployedMode(t *testing.T, db *sql.DB) {
	t.Helper()
	var count int
	var mode string
	if err := db.QueryRowContext(t.Context(), `SELECT count(*), coalesce(max(mode), '') FROM installation WHERE bootstrap_complete`).Scan(&count, &mode); err != nil {
		t.Fatal(err)
	}
	if count != 1 || mode != "deployed" {
		t.Fatalf("mode row count = %d, mode = %q, want one deployed row", count, mode)
	}
}

func expectNoStartupWrites(t *testing.T, db *sql.DB) {
	t.Helper()
	var users, setup, pushKeys, oauthKeys int
	if err := db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM setup_token),
		(SELECT count(*) FROM push_keys), (SELECT count(*) FROM oauth_keys)`).Scan(&users, &setup, &pushKeys, &oauthKeys); err != nil {
		t.Fatal(err)
	}
	if users+setup+pushKeys+oauthKeys != 0 {
		t.Errorf("rejected startup wrote users=%d, setup tokens=%d, push keys=%d, OAuth keys=%d", users, setup, pushKeys, oauthKeys)
	}
}

// seedOwner adds an admin with a password, browser session and private HTML
// artifact before the app first claims deployed mode.
func seedOwner(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users (id, email, email_normalized, display_name, role, created_at, updated_at)
		VALUES ('original-owner', 'ada@example.com', 'ada@example.com', 'Ada', 'admin', now(), now())`); err != nil {
		t.Fatal(err)
	}
	seedDefaultMember(t, db, "original-owner", "admin")
	seedDashboard(t, db, "original-owner")
	for _, row := range []struct{ query, value string }{
		{`INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ('original-owner', $1, now())`, argon2Hash(ownerPassword)},
		{`INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at)
			VALUES (sha256(convert_to($1, 'UTF8')), 'original-owner', now(), now(), now() + interval '1 day')`, ownerSession},
	} {
		if _, err := db.ExecContext(ctx, row.query, row.value); err != nil {
			t.Fatal(err)
		}
	}
}

// argon2Hash is the stored form of password with the app's parameters.
func argon2Hash(password string) string {
	salt := []byte("arto-test-salt01")
	key := argon2.IDKey([]byte(password), salt, 2, 19456, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=19456,t=2,p=1$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func seedDashboard(t *testing.T, db *sql.DB, ownerID string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), `
		WITH persona AS (
			INSERT INTO personas (user_id, handle, name, created_at, updated_at)
			VALUES ($2, 'ada', 'Ada', now(), now())
			RETURNING id, user_id
		), added AS (
			INSERT INTO posts (id, user_id, team_id, persona_id, slug, title, body_markdown, body_html, body_text, render_version,
				status, visibility, format, artifact_html, created_at, updated_at, published_at)
			SELECT 'dashboard', user_id, 'default', id, 'dashboard', 'Dashboard', 'Original explanation', '<p>Original explanation</p>',
				'Original explanation', 1, 'published', 'private', 'html', $1, now(), now(), now()
			FROM persona
			RETURNING id, version, title, summary, body_markdown, status, visibility, format, artifact_html, created_at)
		INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility, format, artifact_html, created_at, via)
		SELECT added.*, 'pat:Original PAT' FROM added`, ownerArtifact, ownerID); err != nil {
		t.Fatal(err)
	}
}

func verifyOwnerOAuth(t *testing.T, p *process, access string) {
	t.Helper()
	session := connectDeployedMCP(t, p, access)
	defer session.Close()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_artifact", Arguments: map[string]string{"id": "dashboard"}})
	if err != nil || res.IsError {
		t.Fatalf("get original post with OAuth: %v %+v", err, res)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ArtifactHTML string `json:"artifact_html"`
	}
	if err := json.Unmarshal(raw, &got); err != nil || got.ArtifactHTML != ownerArtifact {
		t.Fatalf("original artifact source = %q, error = %v", got.ArtifactHTML, err)
	}
}

// Recreate the version 5 schema (personal access tokens, no teams) around real
// OAuth grants created by this binary so the next start applies the later
// migrations to an existing database.
func seedLegacyPAT(t *testing.T, db *sql.DB) {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(t.Context(), `
		DROP TABLE artifact_group_items, artifact_groups;
		DROP INDEX posts_team_id_key;
		ALTER TABLE posts DROP COLUMN file_source_id;
		ALTER TABLE post_revisions DROP COLUMN file_source_id;
		ALTER TABLE post_revisions DROP COLUMN slug, DROP COLUMN cover_image_url, DROP COLUMN canonical_url;
		ALTER TABLE posts DROP COLUMN alt_text, DROP COLUMN screen_count, DROP COLUMN archived_at;
		ALTER TABLE post_revisions DROP COLUMN alt_text;
		ALTER TABLE image_owners DROP COLUMN filename;
		DROP TABLE post_file_image_assets, post_file_log_blocks, post_file_sources, post_file_puts;
		DROP FUNCTION reject_post_file_source_update();
		CREATE TABLE tokens (
		  id text PRIMARY KEY,
		  user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		  kind text NOT NULL CHECK (kind IN ('pat')),
		  name text NOT NULL,
		  token_hash bytea NOT NULL UNIQUE,
		  scopes text NOT NULL,
		  created_at timestamptz NOT NULL,
		  expires_at timestamptz,
		  last_used_at timestamptz,
		  revoked_at timestamptz
		);
		CREATE INDEX tokens_user_idx ON tokens (user_id, created_at DESC);
		DELETE FROM schema_migrations WHERE version >= 6`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(t.Context(), `DROP TABLE artifact_upload_parts, artifact_uploads`); err != nil {
		t.Fatal(err)
	}
	rewindTeams(t, tx)
	if _, err := tx.ExecContext(t.Context(), `
		INSERT INTO tokens (id, user_id, kind, name, token_hash, scopes, created_at)
		VALUES ('original-pat', 'original-owner', 'pat', 'Original PAT', sha256(convert_to($1, 'UTF8')), 'mcp', now())`, legacyPAT); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// rewindTeams undoes the Postgres team migrations (0007 to 0011) in tx:
// the schema before teams, without touching schema_migrations. Only default
// team content is expected.
func rewindTeams(t *testing.T, tx *sql.Tx) {
	t.Helper()
	if _, err := tx.ExecContext(t.Context(), `
		ALTER TABLE posts
		  DROP COLUMN team_id,
		  DROP CONSTRAINT posts_visibility_check;
		UPDATE posts SET visibility = 'unlisted' WHERE visibility = 'link';
		ALTER TABLE posts ADD CONSTRAINT posts_visibility_check CHECK (visibility IN ('private', 'unlisted'));
		ALTER TABLE post_revisions
		  DROP COLUMN audience_team_id, DROP COLUMN audience_team_name,
		  DROP CONSTRAINT post_revisions_visibility_check;
		UPDATE post_revisions SET visibility = 'unlisted' WHERE visibility = 'link';
		ALTER TABLE post_revisions ADD CONSTRAINT post_revisions_visibility_check CHECK (visibility IN ('private', 'unlisted'));
		CREATE TABLE post_preferences (
		  user_id            text PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
		  new_posts_unlisted boolean NOT NULL,
		  updated_at         timestamptz NOT NULL
		);
		INSERT INTO post_preferences (user_id, new_posts_unlisted, updated_at)
		SELECT user_id, default_visibility = 'link', updated_at FROM team_post_preferences WHERE team_id = 'default';
		ALTER TABLE image_owners DROP COLUMN team_id, ADD PRIMARY KEY (image_id, user_id);
		ALTER TABLE oauth_connections DROP COLUMN team_id;
		ALTER TABLE oauth_consents DROP COLUMN team_id, ADD PRIMARY KEY (user_id, client_id, scopes);
		ALTER TABLE invites DROP CONSTRAINT invites_kind_check,
		  ADD CONSTRAINT invites_kind_check CHECK (kind IN ('signup', 'set_password'));
		ALTER TABLE instance_settings ADD COLUMN signup_open boolean NOT NULL DEFAULT true;
		ALTER TABLE installation DROP COLUMN team_id;
		DROP TABLE team_post_preferences, team_notification_preferences, team_invites, team_members, teams`); err != nil {
		t.Fatal(err)
	}
}

// seedDefaultMember adds the user, inserted before first start, to the
// default team with role, creating the team as the first account would.
func seedDefaultMember(t *testing.T, db *sql.DB, userID, role string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO teams (id, slug, name, created_at, updated_at)
		VALUES ('default', 'default', 'Default team', now(), now()) ON CONFLICT (id) DO NOTHING;
		UPDATE installation SET team_id = 'default'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO team_members (team_id, user_id, role, created_at, updated_at)
		VALUES ('default', $1, $2, now(), now())`, userID, role); err != nil {
		t.Fatal(err)
	}
}

func assertLegacyPATRejected(t *testing.T, p *process) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, p.base+"/mcp", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+legacyPAT)
	do(t, browser(t), req).wantStatus(t, "legacy PAT", http.StatusUnauthorized)
}
