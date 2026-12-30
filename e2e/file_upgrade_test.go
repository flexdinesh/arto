package e2e

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Schema 13 shipped with all five body formats, before immutable file sources.
const preFileSchema = 13

type preFileArtifact struct {
	format, body, rendered, search, status, visibility string
}

var preFileArtifacts = []preFileArtifact{
	{"page", "Private tadpole draft.", "<p>Private tadpole draft.</p>", "tadpole", "draft", "link"},
	{"markdown", "Readable **cuttlefish** notes.", "<p>Readable <strong>cuttlefish</strong> notes.</p>", "cuttlefish", "published", "team"},
	{"slides", "## Pangolin", "<h2>Pangolin</h2>", "pangolin", "published", "link"},
	{"mermaid", "flowchart TD\n  A[Kingfisher] --> B[River]", `<svg xmlns="http://www.w3.org/2000/svg"><text>Kingfisher</text></svg>`, "kingfisher", "published", "team"},
	{"html", "A **sandpiper** dashboard.", "<p>A <strong>sandpiper</strong> dashboard.</p>", "sandpiper", "published", "link"},
}

const (
	preFileOwner   = "author@example.com"
	preFileHistory = "Archived markdown before the new notes."
	preFileHTML    = "<!doctype html><html><head><title>Sample dashboard</title></head><body>htmlpayloadmarker</body></html>"
)

func (a preFileArtifact) ref() artifactRef {
	id := "legacy" + a.format
	return artifactRef{ID: id, Slug: id}
}

func TestDeployedUpgradeFromPreFileArtifacts(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			testDeployedUpgradeFromPreFileArtifacts(t, engine)
		})
	}
}

func testDeployedUpgradeFromPreFileArtifacts(t *testing.T, engine string) {
	t.Helper()
	var storage, path string
	var env []string
	var db *sql.DB
	migrations := "migrations"
	if engine == "sqlite" {
		path, db = historicalSQLite(t, preFileSchema)
		storage = fmt.Sprintf("[storage.data]\nbackend = \"sqlite\"\npath = %q\n", path)
		migrations = "sqlite_migrations"
	} else {
		var dbURL string
		dbURL, db = historicalPostgres(t, preFileSchema)
		storage, env = postgresTOML, []string{"ARTO_E2E_DATABASE_URL=" + dbURL}
	}
	seedPreFileArtifacts(t, db, engine)
	assertUpgradeLedger(t, db, preFileSchema)
	if engine == "sqlite" {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	files := filepath.Join(t.TempDir(), "files")
	storage += fmt.Sprintf("[storage.files]\nbackend = \"filesystem\"\npath = %q\n", files)
	app := startWith(t, webBinary, storage+teamsOn, env, `mode = "deployed"`)
	if engine == "sqlite" {
		db = openSQLite(t, path)
	}
	assertUpgradeLedger(t, db, len(shippedMigrations(t, migrations)))
	if strings.Contains(app.logs.String(), setupLogged) {
		t.Fatal("upgrade reissued setup for an initialized installation")
	}

	author, teammate, foreign, anonymous := browser(t), browser(t), browser(t), browser(t)
	signIn(t, author, app, preFileOwner, upgradePassword, webCookie)
	signIn(t, teammate, app, "reader@example.com", upgradePassword, webCookie)
	signIn(t, foreign, app, "foreign@example.com", upgradePassword, webCookie)
	rejected := browser(t)
	post(t, rejected, app.base+"/login", url.Values{
		"email": {"disabled@example.com"}, "password": {upgradePassword}, "next": {"/"},
	}).wantStatus(t, "disabled owner login after upgrade", http.StatusForbidden)
	if hasCookie(t, rejected, app.base, webCookie) {
		t.Fatal("disabled owner acquired a session after upgrade")
	}
	for _, a := range preFileArtifacts {
		ref := a.ref()
		expect(t, author, app.base+ref.path(), http.StatusOK)
		searcher := teammate
		private := a.status == "draft"
		if private {
			searcher = author
			expect(t, teammate, app.base+ref.path(), http.StatusNotFound)
			if teamSearch(t, teammate, app, "studio", a.search, ref.path()) {
				t.Errorf("teammate search found %s draft", a.format)
			}
		} else {
			expect(t, teammate, app.base+ref.path(), http.StatusOK)
		}
		if !teamSearch(t, searcher, app, "studio", a.search, ref.path()) {
			t.Errorf("upgraded search lost the %s body match", a.format)
		}
		if teamSearch(t, foreign, app, "research", a.search, ref.path()) {
			t.Errorf("foreign team search leaked %s", a.format)
		}
		public := a.visibility == "link" && !private && a.format != "html"
		if public {
			expect(t, anonymous, app.base+ref.path(), http.StatusOK)
			expect(t, foreign, app.base+ref.path(), http.StatusOK)
		} else {
			expect(t, anonymous, app.base+ref.path(), http.StatusSeeOther)
			expect(t, foreign, app.base+ref.path(), http.StatusNotFound)
		}
	}

	markdown := preFileArtifacts[1]
	revision := app.base + "/p/" + markdown.ref().ID + "/revisions/"
	reactDocument(t, author, revision+"1")
	reactDocument(t, author, revision+"2/diff")
	history := app.base + api + "/artifacts/" + markdown.ref().ID + "/revisions/"
	var snapshot struct{ Body string }
	if body := readAPI(t, author, history+"1", &snapshot); snapshot.Body != preFileHistory || !strings.Contains(body, "Historic Studio") {
		t.Error("author history lost the pre-upgrade Markdown source or historical team name")
	}
	if body := readAPI(t, author, history+"2/diff", &struct{}{}); !strings.Contains(body, preFileHistory) || !strings.Contains(body, markdown.search) {
		t.Error("legacy revision comparison lost one side of the diff")
	}
	expect(t, teammate, revision+"1", http.StatusNotFound)
	expect(t, teammate, history+"1", http.StatusNotFound)
	for path, want := range map[string]string{
		"/_/md/" + markdown.ref().ID:             markdown.body,
		"/_/mmd/" + preFileArtifacts[3].ref().ID: preFileArtifacts[3].body,
	} {
		if got := expect(t, teammate, app.base+path, http.StatusOK); got != want {
			t.Errorf("legacy attachment %s changed after upgrade", path)
		}
	}
	html := preFileArtifacts[4].ref()
	if body := expect(t, teammate, app.base+"/_/artifacts/"+html.ID, http.StatusOK); !strings.Contains(body, "htmlpayloadmarker") {
		t.Error("upgraded HTML lost its original document")
	}
	if teamSearch(t, teammate, app, "studio", "htmlpayloadmarker", html.path()) {
		t.Error("HTML document leaked into library search")
	}
	expect(t, anonymous, app.base+"/og/p/"+html.ID+".png", http.StatusNotFound)

	const source = "First file after upgrade.\r\n"
	grant := issueDeployedOAuth(t, app, app, author, preFileOwner)
	session := connectDeployedMCP(t, app, grant.Access)
	saved := createArtifact(t, session, map[string]any{
		"format": "txt", "persona": "author", "visibility": "link", "status": "published",
		"file": map[string]any{"name": "after-upgrade.txt", "text": source},
	})
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	app.stop(t)
	if engine == "sqlite" {
		assertPreFileSnapshot(t, path)
	}

	restarted := startWith(t, webBinary, storage, env, `mode = "deployed"`)
	expect(t, author, restarted.base+"/t/studio/", http.StatusNotFound)
	expect(t, teammate, restarted.base+markdown.ref().path(), http.StatusNotFound)
	expect(t, anonymous, restarted.base+preFileArtifacts[2].ref().path(), http.StatusOK)
	if got := expect(t, anonymous, restarted.base+"/_/files/"+saved.ID+"/1/original", http.StatusOK); got != source {
		t.Error("first post-upgrade file changed after restart")
	}
	restarted.stop(t)
	if engine == "sqlite" {
		assertPreFileSnapshot(t, path)
	}
}

func seedPreFileArtifacts(t *testing.T, db *sql.DB, engine string) {
	t.Helper()
	const historicalRenderVersion = 10
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var stamp any = created
	if engine == "sqlite" {
		stamp = created.UnixMicro()
	}
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("seed schema %d: %s: %v", preFileSchema, query, err)
		}
	}
	exec(`INSERT INTO teams (id, slug, name, created_at, updated_at)
		VALUES ('studio', 'studio', 'Studio', $1, $1), ('research', 'research', 'Research', $1, $1)`, stamp)
	exec(`UPDATE installation SET mode = 'deployed', bootstrap_complete = $1, team_id = 'studio' WHERE id = 1`, true)
	passwordHash := argon2Hash(upgradePassword)
	for _, account := range []struct {
		id, email, role, team, teamRole string
		disabled                        bool
	}{
		{"author", preFileOwner, "admin", "studio", "admin", false},
		{"reader", "reader@example.com", "member", "studio", "member", false},
		{"foreign", "foreign@example.com", "member", "research", "admin", false},
		{"disabled", "disabled@example.com", "member", "studio", "member", true},
	} {
		var disabledAt any
		if account.disabled {
			disabledAt = stamp
		}
		exec(`INSERT INTO users (id, email, email_normalized, display_name, role, disabled_at, created_at, updated_at)
			VALUES ($1, $2, $2, $1, $3, $4, $5, $5)`, account.id, account.email, account.role, disabledAt, stamp)
		exec(`INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, $2, $3)`, account.id, passwordHash, stamp)
		exec(`INSERT INTO team_members (team_id, user_id, role, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $4)`, account.team, account.id, account.teamRole, stamp)
		exec(`INSERT INTO personas (user_id, handle, name, created_at, updated_at)
			VALUES ($1, $1, $1, $2, $2)`, account.id, stamp)
	}
	for _, a := range preFileArtifacts {
		var published, teamID, teamName any
		owner, document, version := "author", "", 1
		if a.status == "published" {
			published = stamp
		}
		if a.visibility == "team" {
			teamID, teamName = "studio", "Historic Studio"
		}
		if a.format == "html" {
			owner, document = "disabled", preFileHTML
		}
		if a.format == "markdown" {
			version = 2
		}
		id := a.ref().ID
		title := "Legacy " + a.format
		exec(`INSERT INTO posts (id, slug, user_id, team_id, persona_id, title, body_markdown, body_html,
				body_text, render_version, status, visibility, created_at, updated_at, published_at, format, artifact_html, version)
			SELECT $1, $1, $2, 'studio', id, $3, $4, $5, $6, $7, $8, $9, $10, $10, $11, $12, $13, $14
			FROM personas WHERE user_id = $2`,
			id, owner, title, a.body, a.rendered, a.search, historicalRenderVersion, a.status, a.visibility, stamp, published, a.format, document, version)
		saveRevision := func(n int, body string) {
			exec(`INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status,
				visibility, created_at, format, artifact_html, audience_team_id, audience_team_name)
				VALUES ($1, $2, $3, '', $4, $5, $6, $7, $8, $9, $10, $11)`,
				id, n, title, body, a.status, a.visibility, stamp, a.format, document, teamID, teamName)
		}
		if version > 1 {
			saveRevision(1, preFileHistory)
		}
		saveRevision(version, a.body)
	}
	if engine == "postgres" {
		// SQLite populates its FTS rows with the triggers in the old schema.
		exec(`INSERT INTO post_search (post_seq, document)
			SELECT seq, setweight(to_tsvector('arto_search', body_text), 'D') FROM posts`)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func assertUpgradeLedger(t *testing.T, db *sql.DB, want int) {
	t.Helper()
	var version, count int
	if err := db.QueryRowContext(t.Context(), `SELECT max(version), count(*) FROM schema_migrations`).Scan(&version, &count); err != nil {
		t.Fatal(err)
	}
	if version != want || count != want {
		t.Fatalf("migration ledger has %d rows at version %d, want %d", count, version, want)
	}
}

func assertPreFileSnapshot(t *testing.T, path string) {
	t.Helper()
	snapshots, err := filepath.Glob(filepath.Join(filepath.Dir(path), "backups", "arto-schema*.db"))
	if err != nil || len(snapshots) != 1 || !strings.HasPrefix(filepath.Base(snapshots[0]), "arto-schema13-") {
		t.Fatalf("upgrade snapshot count = %d, want one schema 13 snapshot: %v", len(snapshots), err)
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(snapshots[0]), RawQuery: "mode=ro"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	assertUpgradeLedger(t, db, preFileSchema)
	var revisions, hits int
	err = db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM post_revisions WHERE post_id = 'legacymarkdown'),
		(SELECT count(*) FROM posts_fts WHERE posts_fts MATCH 'cuttlefish')`).Scan(&revisions, &hits)
	if err != nil || revisions != 2 || hits != 1 {
		t.Fatalf("snapshot has %d Markdown revisions, %d search hits, error %v", revisions, hits, err)
	}
}
