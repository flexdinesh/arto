package e2e

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/store/storetest"
)

// teamsV1Version is the last teams v1 schema (0009_team_audiences.sql).
const teamsV1Version = 9

type migrationFile struct {
	version   int
	name, sql string
}

// shippedMigrations reads ../internal/store/<dir>/NNNN_*.sql in order. Applying
// the original migrations through a version recreates that historical schema.
func shippedMigrations(t *testing.T, dir string) []migrationFile {
	t.Helper()
	root := filepath.Join("..", "internal", "store", dir)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var migs []migrationFile
	for _, e := range entries {
		prefix, _, ok := strings.Cut(e.Name(), "_")
		if e.IsDir() || !ok || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		v, err := strconv.Atoi(prefix)
		if err != nil {
			t.Fatalf("migration %s: %v", e.Name(), err)
		}
		b, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		migs = append(migs, migrationFile{version: v, name: e.Name(), sql: string(b)})
	}
	slices.SortFunc(migs, func(a, b migrationFile) int { return a.version - b.version })
	for i, m := range migs {
		if m.version != i+1 {
			t.Fatalf("%s migrations are not contiguous at %s", dir, m.name)
		}
	}
	return migs
}

func historicalMigrations(t *testing.T, dir string, version int) []migrationFile {
	t.Helper()
	migs := shippedMigrations(t, dir)
	if version < 1 || version >= len(migs) {
		t.Fatalf("%s has %d migrations, cannot exercise an upgrade from %d", dir, len(migs), version)
	}
	return migs[:version]
}

// historicalPostgres creates a database at version as its app owner role.
func historicalPostgres(t *testing.T, version int) (string, *sql.DB) {
	t.Helper()
	dbURL := ownedBy(t, storetest.EmptyURL(t), "app_"+randomHex(t), randomHex(t))
	db := openSQL(t, dbURL)
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, `CREATE TABLE schema_migrations (
		version    integer PRIMARY KEY,
		name       text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		t.Fatal(err)
	}
	for _, m := range historicalMigrations(t, "migrations", version) {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		// No arguments: the simple protocol runs the whole file.
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.version, m.name); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	return dbURL, db
}

// historicalSQLite creates a private database file at version.
func historicalSQLite(t *testing.T, version int) (string, *sql.DB) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "arto.db")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(0)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY CHECK (version > 0),
		name TEXT NOT NULL,
		applied_at INTEGER NOT NULL
	) STRICT`); err != nil {
		t.Fatal(err)
	}
	for _, m := range historicalMigrations(t, "sqlite_migrations", version) {
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, applied_at) VALUES ($1, $2, $3)`,
			m.version, m.name, time.Now().UnixMicro()); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return path, db
}

// teamsV1Tokens are the pending invitations' tokens in the seeded database.
type teamsV1Tokens struct{ Cy, Dee string }

// seedTeamsV1 fills a teams v1 database (schema 9) as a deployed
// installation leaves it: admin Ada and member Ben with passwords and
// personal teams, the shared team Crew (Ada its owner, Ben a member), Ada's
// handbook shared with Crew, her unlisted plan and private draft, Ben's
// private notes, Ada's "new posts unlisted" preference, a pending Crew
// invitation for Cy and a pending signup invitation for Dee.
func seedTeamsV1(t *testing.T, db *sql.DB, engine string) teamsV1Tokens {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	at := func(tm time.Time) any {
		if engine == "sqlite" {
			return tm.UnixMicro()
		}
		return tm
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	tokens := teamsV1Tokens{Cy: newInviteToken(t), Dee: newInviteToken(t)}
	hash := func(token string) []byte {
		h := sha256.Sum256([]byte(token))
		return h[:]
	}

	exec(`UPDATE installation SET mode = 'deployed', bootstrap_complete = $1 WHERE id = 1`, true)
	for _, u := range []struct{ id, email, name, role string }{
		{"u-ada", "ada@example.com", "Ada", "admin"},
		{"u-ben", "ben@example.com", "Ben", "member"},
	} {
		exec(`INSERT INTO users (id, email, email_normalized, display_name, role, created_at, updated_at)
			VALUES ($1, $2, $2, $3, $4, $5, $5)`, u.id, u.email, u.name, u.role, at(now))
		exec(`INSERT INTO password_credentials (user_id, hash, updated_at) VALUES ($1, $2, $3)`, u.id, argon2Hash(upgradePassword), at(now))
		exec(`INSERT INTO teams (id, kind, personal_owner_id, created_at, updated_at) VALUES ($1, 'personal', $2, $3, $3)`,
			"personal-"+u.id, u.id, at(now))
	}
	exec(`INSERT INTO teams (id, kind, name, created_at, updated_at) VALUES ('crewcrewcrew', 'shared', 'Crew', $1, $1)`, at(now))
	exec(`INSERT INTO team_members (team_id, user_id, role, created_at, updated_at)
		VALUES ('crewcrewcrew', 'u-ada', 'owner', $1, $1), ('crewcrewcrew', 'u-ben', 'member', $1, $1)`, at(now))

	personas := map[string]int64{}
	for user, handle := range map[string]string{"u-ada": "ada", "u-ben": "ben"} {
		var id int64
		if err := db.QueryRowContext(ctx, `INSERT INTO personas (user_id, handle, name, created_at, updated_at)
			VALUES ($1, $2, $2, $3, $3) RETURNING id`, user, handle, at(now)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		personas[user] = id
	}
	for _, p := range []struct{ id, user, title, status, visibility, team string }{
		{"handbook", "u-ada", "Crew handbook", "published", "team", "crewcrewcrew"},
		{"plan", "u-ada", "Launch plan", "published", "unlisted", ""},
		{"adadraft", "u-ada", "Ada draft", "draft", "private", ""},
		{"bennotes", "u-ben", "Ben notes", "published", "private", ""},
	} {
		var published, team, kind, teamName any
		if p.status == "published" {
			published = at(now)
		}
		if p.team != "" {
			team, kind, teamName = p.team, "shared", "Crew"
		}
		body := p.title + " body."
		exec(`INSERT INTO posts (id, user_id, persona_id, slug, title, body_markdown, body_html, body_text, render_version,
				status, visibility, format, created_at, updated_at, published_at, audience_team_id, audience_team_kind)
			VALUES ($1, $2, $3, $1, $4, $5, $6, $5, 1, $7, $8, 'article', $9, $9, $10, $11, $12)`,
			p.id, p.user, personas[p.user], p.title, body, "<p>"+body+"</p>", p.status, p.visibility, at(now), published, team, kind)
		exec(`INSERT INTO post_revisions (post_id, version, title, summary, body_markdown, status, visibility, format, created_at,
				audience_team_id, audience_team_name)
			VALUES ($1, 1, $2, '', $3, $4, $5, 'article', $6, $7, $8)`,
			p.id, p.title, body, p.status, p.visibility, at(now), team, teamName)
	}
	exec(`INSERT INTO post_preferences (user_id, new_posts_unlisted, updated_at) VALUES ('u-ada', $1, $2)`, true, at(now))
	exec(`INSERT INTO team_invites (id, token_hash, team_id, role, email_normalized, created_by, created_at, expires_at)
		VALUES ('invite-cy', $1, 'crewcrewcrew', 'member', 'cy@example.com', 'u-ada', $2, $3)`,
		hash(tokens.Cy), at(now), at(now.Add(24*time.Hour)))
	exec(`INSERT INTO invites (id, token_hash, kind, email_normalized, created_by, created_at, expires_at)
		VALUES ('invite-dee', $1, 'signup', 'dee@example.com', 'u-ada', $2, $3)`,
		hash(tokens.Dee), at(now), at(now.Add(24*time.Hour)))
	return tokens
}

// upgradePassword is every seeded account's password.
const upgradePassword = "correct horse battery"

// newInviteToken is an invitation token as identity issues them.
func newInviteToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// TestDeployedUpgradeFromTeamsV1 starts teams v2, with teams on, on a teams
// v1 database (schema 9) of each engine: Postgres on two replicas, SQLite
// on one process with an upgrade snapshot. Every account lands in the
// default team with its library; Crew keeps its handbook as a team artifact
// for its members; the unlisted plan becomes a link artifact that the
// default team lists and anyone opens; private artifacts stay their
// author's. The pending Crew invitation admits Cy to Crew only, and the
// pending signup invitation, through its old /signup link, admits Dee to
// the default team only.
func TestDeployedUpgradeFromTeamsV1(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"postgres", "sqlite"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			testUpgradeFromTeamsV1(t, engine)
		})
	}
}

func testUpgradeFromTeamsV1(t *testing.T, engine string) {
	var storage, dbPath string
	var env []string
	var db *sql.DB
	replicas := 1
	switch engine {
	case "postgres":
		var dbURL string
		dbURL, db = historicalPostgres(t, teamsV1Version)
		storage, env, replicas = postgresTOML, []string{"ARTO_E2E_DATABASE_URL=" + dbURL}, 2
	case "sqlite":
		dbPath, db = historicalSQLite(t, teamsV1Version)
		storage, env = fmt.Sprintf("[storage.data]\nbackend = \"sqlite\"\npath = %q\n", dbPath), []string{}
	}
	tokens := seedTeamsV1(t, db, engine)
	if engine == "sqlite" {
		// The binary opens the file itself.
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	storage += fmt.Sprintf("[storage.files]\nbackend = \"filesystem\"\npath = %q\n", filepath.Join(t.TempDir(), "files")) + teamsOn

	var ps []*process
	for range replicas {
		extra := []string{`mode = "deployed"`}
		if len(ps) > 0 {
			extra = append(extra, fmt.Sprintf("base_url = %q", ps[0].base))
		}
		ps = append(ps, startWith(t, webBinary, storage, env, extra...))
	}
	// next alternates requests between the replicas.
	turn := 0
	next := func() *process {
		p := ps[turn%len(ps)]
		turn++
		return p
	}
	for _, p := range ps {
		if strings.Contains(p.logs.String(), setupLogged) {
			t.Errorf("upgraded installation offered setup:\n%s", p.logs.String())
		}
	}
	if engine == "postgres" {
		var version int
		if err := db.QueryRowContext(t.Context(), `SELECT max(version) FROM schema_migrations`).Scan(&version); err != nil {
			t.Fatal(err)
		}
		if want := len(shippedMigrations(t, "migrations")); version != want {
			t.Errorf("schema version after upgrade = %d, want %d", version, want)
		}
	}

	handbook := artifactRef{ID: "handbook", Slug: "handbook"}
	plan := artifactRef{ID: "plan", Slug: "plan"}
	adaDraft := artifactRef{ID: "adadraft", Slug: "adadraft"}
	benNotes := artifactRef{ID: "bennotes", Slug: "bennotes"}
	const crew = "team-crewcrewcrew"

	ada := browser(t)
	signIn(t, ada, next(), "ada@example.com", upgradePassword, webCookie)
	for _, a := range []artifactRef{plan, adaDraft} {
		if !teamLists(t, ada, next(), "default", a.path()) {
			t.Errorf("default team library does not list Ada's %s for Ada", a.ID)
		}
	}
	if !teamLists(t, ada, next(), crew, handbook.path()) {
		t.Error("Crew library does not list the handbook for Ada")
	}
	if teamLists(t, ada, next(), "default", benNotes.path()) {
		t.Error("default team library lists Ben's private notes for Ada")
	}
	expect(t, ada, next().base+benNotes.path(), http.StatusNotFound)
	expect(t, ada, next().base+"/admin", http.StatusOK)

	ben := browser(t)
	signIn(t, ben, next(), "ben@example.com", upgradePassword, webCookie)
	if !teamLists(t, ben, next(), crew, handbook.path()) {
		t.Error("Crew library does not list the handbook for Ben")
	}
	expect(t, ben, next().base+handbook.path(), http.StatusOK)
	expect(t, ben, next().base+plan.path(), http.StatusOK)
	if !teamLists(t, ben, next(), "default", plan.path()) {
		t.Error("default team library does not list Ada's link plan for Ben")
	}
	expect(t, ben, next().base+adaDraft.path(), http.StatusNotFound)

	anon := browser(t)
	expect(t, anon, next().base+plan.path(), http.StatusOK)
	get(t, anon, next().base+handbook.path()).wantStatus(t, "anonymous GET team handbook", http.StatusSeeOther)

	cy, slug := signUpAndJoin(t, next(), "/join/"+tokens.Cy, "cy@example.com", "Cy", upgradePassword)
	if slug != crew {
		t.Fatalf("Cy joined %q, want %s", slug, crew)
	}
	expect(t, cy, next().base+handbook.path(), http.StatusOK)
	expect(t, cy, next().base+"/t/default/", http.StatusNotFound)

	get(t, browser(t), next().base+"/signup?invite="+tokens.Dee).wantRedirect(t, "old signup link", "/join/"+tokens.Dee)
	dee, slug := signUpAndJoin(t, next(), "/join/"+tokens.Dee, "dee@example.com", "Dee", upgradePassword)
	if slug != "default" {
		t.Fatalf("Dee joined %q, want default", slug)
	}
	expect(t, dee, next().base+plan.path(), http.StatusOK)
	expect(t, dee, next().base+handbook.path(), http.StatusNotFound)

	for _, p := range ps {
		p.stop(t)
	}
	if engine == "sqlite" {
		snapshots, err := filepath.Glob(filepath.Join(filepath.Dir(dbPath), "backups", "arto-schema9-*.db"))
		if err != nil || len(snapshots) != 1 {
			t.Errorf("schema 9 snapshots = %v, %v; want one", snapshots, err)
		}
		db = openSQLite(t, dbPath)
		var version, count int
		if err := db.QueryRowContext(t.Context(), `SELECT max(version), count(*) FROM schema_migrations`).Scan(&version, &count); err != nil {
			t.Fatal(err)
		}
		if want := len(shippedMigrations(t, "sqlite_migrations")); version != want || count != want {
			t.Errorf("SQLite ledger after upgrade = version %d, %d rows; want %d", version, count, want)
		}
	}
	var pages int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM posts p
		JOIN post_revisions r ON r.post_id = p.id AND r.version = p.version
		WHERE p.format = 'page' AND r.format = 'page' AND p.version = 1
		  AND r.body_markdown = p.body_markdown AND p.body_markdown = p.title || ' body.'`).Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if pages != 4 {
		t.Errorf("upgraded %d of 4 pages with their original revisions", pages)
	}
	for _, p := range ps {
		for _, token := range []string{tokens.Cy, tokens.Dee} {
			if strings.Contains(p.logs.String(), token) {
				t.Errorf("%s logs contain an invitation token", p.name)
			}
		}
	}
}
