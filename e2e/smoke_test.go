// Package e2e runs the built arto binary against a real Postgres and checks the deployment contract: give them a
// connection string and it migrates, serves and restarts. It uses no arto
// package but storetest.
package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/store/storetest"
)

// webBinary is the built web app.
var webBinary string

const (
	webCookie = "arto_session"
	// setupLogged is the log line that carries the setup URL.
	setupLogged = "open this URL to create the first admin"
	// passwordField marks a page that offers password sign-in.
	passwordField = `name="password"`
)

func TestMain(m *testing.M) {
	web, supplied, err := suppliedBinary()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if supplied {
		webBinary = web
		os.Exit(m.Run())
	}

	dir, err := os.MkdirTemp("", "arto-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	webBinary = filepath.Join(dir, "arto")
	build := exec.Command("go", "build", "-o", webBinary, "./cmd/arto")
	build.Dir = ".."
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build ./cmd/arto:", err)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// TestBinaryRunsFromConnectionString starts the web app on an empty
// database as a role that only owns it (the production prerequisite). Its
// logged setup URL creates the first admin, who lands in Admin, signs in
// again with the password and publishes a post over MCP. A restart with the
// Go UI keeps the data and offers no setup. An invite from
// Admin signs a second user up; promoted they open Admin with the session
// they have, demoted they lose Admin but keep the app, and a set-password
// link from Admin gives them a new password.
func TestBinaryRunsFromConnectionString(t *testing.T) {
	t.Parallel()
	const (
		adminEmail, adminPassword   = "admin@example.com", "correct horse battery"
		editorEmail, editorPassword = "editor@example.com", "staple paper clip"
	)
	password := randomHex(t)
	appURL := ownedBy(t, storetest.EmptyURL(t), "app_"+randomHex(t), password)

	web1 := start(t, webBinary, appURL)
	setupURL := web1.waitLog(t, regexp.MustCompile(regexp.QuoteMeta(web1.base)+`/setup\?token=[A-Za-z0-9_-]{43}`))
	setupToken := strings.TrimPrefix(setupURL, web1.base+"/setup?token=")
	if !strings.Contains(web1.logs.String(), setupLogged) {
		t.Errorf("setup URL logged without %q:\n%s", setupLogged, web1.logs.String())
	}

	// Setup needs its token; Admin sends anyone signed out to log in.
	anon := browser(t)
	if body := expect(t, anon, web1.base+"/login", http.StatusOK); !strings.Contains(body, passwordField) {
		t.Error("web login page has no password form")
	}
	get(t, anon, web1.base+"/setup").wantStatus(t, "GET /setup without a token", http.StatusNotFound)
	get(t, anon, web1.base+"/setup?token=wrong").wantStatus(t, "GET /setup with a wrong token", http.StatusNotFound)
	get(t, anon, web1.base+"/admin").wantRedirect(t, "anonymous GET /admin", "/login?next=%2Fadmin")

	// First admin through the logged URL: signed in and on to Admin.
	adminWeb := browser(t)
	if body := expect(t, adminWeb, setupURL, http.StatusOK); !strings.Contains(body, "Create admin account") {
		t.Error("setup page has no setup form")
	}
	post(t, adminWeb, web1.base+"/setup", url.Values{
		"email": {adminEmail}, "display_name": {"Admin"}, "password": {adminPassword}, "team_name": {"Smoke team"}, "token": {setupToken},
	}).wantRedirect(t, "setup", "/admin")
	requireCookie(t, adminWeb, web1.base, webCookie)
	if body := reactDocument(t, adminWeb, web1.base+"/admin"); !strings.Contains(body, "Your admin account and team are ready.") {
		t.Error("Admin does not greet the new admin")
	}
	reactDocument(t, adminWeb, web1.base+"/settings")
	var session struct{ Admin, Local bool }
	readAPI(t, adminWeb, web1.base+api+"/session", &session)
	if !session.Admin || session.Local {
		t.Error("initial session lacks deployed admin access")
	}
	// Setup works once.
	get(t, anon, setupURL).wantStatus(t, "GET setup URL after setup", http.StatusNotFound)
	post(t, anon, web1.base+"/setup", url.Values{
		"email": {"intruder@example.com"}, "display_name": {"Intruder"}, "password": {"intruder password"}, "team_name": {"Intruders"}, "token": {setupToken},
	}).wantStatus(t, "POST /setup after setup", http.StatusNotFound)
	// The password signs in a fresh browser too.
	signIn(t, browser(t), web1, adminEmail, adminPassword, webCookie)

	grant := issueDeployedOAuth(t, web1, web1, adminWeb, adminEmail)
	cs := connectDeployedMCP(t, web1, grant.Access)
	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "create_artifact", Arguments: map[string]any{
		"persona": "admin", "title": "Café zebrafish", "summary": "Smoke test.", "visibility": "link",
		"body_markdown": "Running allocators in production.",
	}})
	if err != nil || res.IsError {
		t.Fatalf("create_artifact: %v %+v", err, res)
	}
	_ = cs.Close()
	raw, _ := json.Marshal(res.StructuredContent)
	var created struct{ ID, URL string }
	if err := json.Unmarshal(raw, &created); err != nil || !strings.HasPrefix(created.URL, web1.base+"/p/") {
		t.Fatalf("create result %s: %v", raw, err)
	}
	postPath := strings.TrimPrefix(created.URL, web1.base)
	// The ID-only link preserves the requested view through canonicalization.
	short := web1.base + "/p/" + created.ID + "?view=source"
	redirect := get(t, adminWeb, short)
	if redirect.status != http.StatusMovedPermanently || redirect.location != postPath+"?view=source" {
		t.Fatalf("source redirect = %d to %q", redirect.status, redirect.location)
	}
	reactDocument(t, adminWeb, web1.base+redirect.location)
	var source struct{ Lines []struct{ HTML string } }
	endpoint := web1.base + api + "/artifacts/" + created.ID + "/source"
	readAPI(t, adminWeb, endpoint, &source)
	if len(source.Lines) == 0 || !strings.Contains(source.Lines[0].HTML, "allocators") {
		t.Fatal("source deep link lost the published Markdown")
	}
	expect(t, anon, endpoint, http.StatusUnauthorized)
	if body := expect(t, anon, web1.base+postPath, http.StatusOK); reactModule.MatchString(body) || !strings.Contains(body, "Running allocators in production.") {
		t.Fatal("anonymous link did not render the published post in Go")
	}

	// Stemming, accent folding and prefixes all reach the post.
	for _, q := range []string{"cafe", "zebra", "allocator", "run"} {
		if !reactLibrary(t, adminWeb, web1.base, q).contains(postPath) {
			t.Errorf("search %q misses the post", q)
		}
	}
	web1.stop(t)

	// Restart on the same installation, session and URLs. The configuration
	// still has the setting of the removed Go interface: it changes nothing.
	web2 := startWith(t, webBinary, postgresTOML+retiredUI, []string{"ARTO_E2E_DATABASE_URL=" + appURL})
	if !strings.Contains(web2.logs.String(), "ui.react has no effect") {
		t.Error("the retired ui.react setting was ignored without a warning")
	}
	if !reactLibrary(t, adminWeb, web2.base, "zebra").contains(postPath) {
		t.Error("library lost the result after restart")
	}
	reactDocument(t, adminWeb, web2.base+postPath)
	if body := expect(t, anon, web2.base+postPath, http.StatusOK); !strings.Contains(body, "Café zebrafish") {
		t.Error("public post missing after restart")
	}
	offersAdmin := func(c *http.Client) bool {
		t.Helper()
		reactDocument(t, c, web2.base+"/settings")
		var session struct{ Admin bool }
		readAPI(t, c, web2.base+api+"/session", &session)
		return session.Admin
	}
	if !offersAdmin(adminWeb) {
		t.Error("the admin's session does not offer Admin")
	}
	get(t, anon, web2.base+"/setup?token="+setupToken).wantStatus(t, "setup after restart", http.StatusNotFound)

	// An invitation from Admin signs a second user up with a password, as a
	// member of the installation team.
	invite := post(t, adminWeb, web2.base+"/admin/invites", url.Values{"email": {editorEmail}})
	invite.wantStatus(t, "admin invite", http.StatusOK)
	link := regexp.MustCompile(regexp.QuoteMeta(web2.base) + `/join/[A-Za-z0-9_%-]+`).FindString(html.UnescapeString(invite.body))
	if link == "" {
		t.Fatalf("invite page without a %s/join link:\n%s", web2.base, invite.body)
	}
	editorWeb := browser(t)
	expect(t, editorWeb, link, http.StatusOK)
	if body := expect(t, editorWeb, link+"/signup", http.StatusOK); !strings.Contains(body, passwordField) {
		t.Error("invitation signup page has no password form")
	}
	post(t, editorWeb, link+"/signup", url.Values{
		"email": {editorEmail}, "display_name": {"Editor"}, "password": {editorPassword},
	}).wantRedirect(t, "web signup", "/")
	requireCookie(t, editorWeb, web2.base, webCookie)
	if offersAdmin(editorWeb) {
		t.Error("a member's session offers Admin")
	}
	get(t, editorWeb, web2.base+"/admin").wantStatus(t, "member GET /admin", http.StatusNotFound)

	// Promoted, the member opens Admin with the session they already have.
	editorID := accountID(t, adminWeb, web2, editorEmail)
	post(t, adminWeb, web2.base+"/admin/users/"+editorID+"/make-admin", nil).wantRedirect(t, "make-admin", "/admin/users")
	expect(t, editorWeb, web2.base+"/admin", http.StatusOK)

	// Demoted, they lose Admin but keep the app.
	post(t, adminWeb, web2.base+"/admin/users/"+editorID+"/remove-admin", nil).wantRedirect(t, "remove-admin", "/admin/users")
	get(t, editorWeb, web2.base+"/admin").wantStatus(t, "demoted GET /admin", http.StatusNotFound)
	expect(t, editorWeb, web2.base+"/settings", http.StatusOK)

	// A set-password link from Admin sets a new password and ends the
	// user's other sessions.
	reset := post(t, adminWeb, web2.base+"/admin/users/"+editorID+"/password-link", nil)
	reset.wantStatus(t, "password link", http.StatusOK)
	resetLink := regexp.MustCompile(regexp.QuoteMeta(web2.base) + `/set-password\?token=[A-Za-z0-9_-]+`).FindString(html.UnescapeString(reset.body))
	if resetLink == "" {
		t.Fatalf("password link page without a %s/set-password link:\n%s", web2.base, reset.body)
	}
	resetWeb := browser(t)
	expect(t, resetWeb, resetLink, http.StatusOK)
	const newPassword = "a fresh long passphrase"
	post(t, resetWeb, web2.base+"/set-password", url.Values{
		"token": {strings.TrimPrefix(resetLink, web2.base+"/set-password?token=")}, "password": {newPassword},
	}).wantRedirect(t, "set password", "/")
	requireCookie(t, resetWeb, web2.base, webCookie)
	get(t, editorWeb, web2.base+"/settings").wantRedirect(t, "old session after reset", "/login?next=%2Fsettings")
	post(t, browser(t), web2.base+"/login", url.Values{
		"email": {editorEmail}, "password": {editorPassword}, "next": {"/"},
	}).wantStatus(t, "login with the old password", http.StatusUnauthorized)
	signIn(t, browser(t), web2, editorEmail, newPassword, webCookie)
	get(t, anon, resetLink).wantStatus(t, "used set-password link", http.StatusGone)

	web2.stop(t)
	if strings.Contains(web2.logs.String(), "/setup?token=") {
		t.Errorf("restarted app offered setup:\n%s", web2.logs.String())
	}
	for _, p := range []*process{web1, web2} {
		if strings.Contains(p.logs.String(), password) {
			t.Fatalf("%s logs contain the database password", p.name)
		}
	}
}

// accountID returns the id Admin lists for the account with email.
func accountID(t *testing.T, admin *http.Client, p *process, email string) string {
	t.Helper()
	reactDocument(t, admin, p.base+"/admin/users")
	var list struct{ Users []struct{ ID, Email string } }
	readAPI(t, admin, p.base+api+"/admin/users", &list)
	for _, u := range list.Users {
		if u.Email == email {
			return u.ID
		}
	}
	t.Fatalf("account %s missing from Users", email)
	return ""
}

// Accounts are by invitation only. With password signup turned off in
// Admin, a restarted web app offers invited newcomers no password form, yet
// still signs in anyone with a password.
func TestSignupSettingsOff(t *testing.T) {
	t.Parallel()
	const email, password = "admin@example.com", "correct horse battery"
	dbURL := storetest.EmptyURL(t)
	web := start(t, webBinary, dbURL)
	setupURL := web.waitLog(t, regexp.MustCompile(regexp.QuoteMeta(web.base)+`/setup\?token=[A-Za-z0-9_-]{43}`))
	admin := browser(t)
	post(t, admin, web.base+"/setup", url.Values{
		"email": {email}, "display_name": {"Admin"}, "password": {password}, "team_name": {"Default team"},
		"token": {strings.TrimPrefix(setupURL, web.base+"/setup?token=")},
	}).wantRedirect(t, "setup", "/admin")

	// Password signup defaults on, but only through an invitation.
	anon := browser(t)
	if signup := get(t, anon, web.base+"/signup"); signup.status != http.StatusForbidden || strings.Contains(signup.body, passwordField) {
		t.Errorf("GET /signup without an invitation = %d, offers a form or is not refused:\n%s", signup.status, signup.body)
	}
	invite := post(t, admin, web.base+"/admin/invites", url.Values{"email": {"new@example.com"}})
	invite.wantStatus(t, "admin invite", http.StatusOK)
	link := regexp.MustCompile(regexp.QuoteMeta(web.base) + `/join/[A-Za-z0-9_%-]+`).FindString(html.UnescapeString(invite.body))
	if link == "" {
		t.Fatalf("invite page without a %s/join link:\n%s", web.base, invite.body)
	}
	link += "/signup"
	if body := expect(t, anon, link, http.StatusOK); !strings.Contains(body, passwordField) {
		t.Error("invitation signup page has no password form with default settings")
	}
	post(t, admin, web.base+"/admin/settings", url.Values{}).wantRedirect(t, "admin settings off", "/admin/settings")

	// A restart loads the new settings at once (a running app picks them
	// up within its refresh interval).
	oldBase := web.base
	web.stop(t)
	web = start(t, webBinary, dbURL)
	anon = browser(t)
	if body := expect(t, anon, web.base+"/login", http.StatusOK); !strings.Contains(body, passwordField) {
		t.Error("web login page has no password form with password signup off")
	}
	// The restarted app listens on a new port; the invitation is the same.
	if body := expect(t, anon, web.base+strings.TrimPrefix(link, oldBase), http.StatusOK); strings.Contains(body, passwordField) {
		t.Error("invite signup page offers a password form with password signup off")
	}

	// Existing passwords and sessions keep working.
	signIn(t, browser(t), web, email, password, webCookie)
	expect(t, admin, web.base+"/admin", http.StatusOK)
}

// Servers started together on an empty database apply each migration once
// (dropping the old sessions.app column) and agree on one setup link: one
// of them logs it, the rest say another server did, and it works on any of
// them.
func TestConcurrentStartsMigrateOnce(t *testing.T) {
	t.Parallel()
	dbURL := storetest.EmptyURL(t)
	var wg sync.WaitGroup
	procs := make([]*process, 4)
	errs := make([]error, len(procs))
	for i := range procs {
		// The mode defaults to deployed for arto -config.
		var extra []string
		if i%2 == 0 {
			extra = append(extra, `mode = "deployed"`)
		}
		wg.Go(func() { procs[i], errs[i] = launch(t, webBinary, dbURL, extra...) })
	}
	wg.Wait()
	for i := range procs {
		if errs[i] != nil {
			t.Fatalf("instance %d: %v", i, errs[i])
		}
	}
	tokenRe := regexp.MustCompile(`/setup\?token=([A-Za-z0-9_-]{43})`)
	var tokens []string
	logger := -1
	setupLine := regexp.MustCompile(tokenRe.String() + `|another server just logged the setup link`)
	for i, p := range procs {
		if m := tokenRe.FindStringSubmatch(p.waitLog(t, setupLine)); m != nil {
			tokens = append(tokens, m[1])
			logger = i
		}
	}
	if len(tokens) != 1 {
		t.Fatalf("%d servers logged a setup URL, want 1: %v", len(tokens), tokens)
	}
	other := procs[(logger+1)%len(procs)]
	expect(t, browser(t), other.base+"/setup?token="+tokens[0], http.StatusOK)
	for _, p := range procs {
		p.stop(t)
	}

	db := openSQL(t, dbURL)
	expectDeployedMode(t, db)
	var versions, distinct int
	if err := db.QueryRow(`SELECT count(*), count(DISTINCT version) FROM schema_migrations`).Scan(&versions, &distinct); err != nil {
		t.Fatal(err)
	}
	if versions == 0 || versions != distinct {
		t.Fatalf("schema_migrations has %d rows for %d versions", versions, distinct)
	}
	var appColumns int
	if err := db.QueryRow(`SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'sessions' AND column_name = 'app'`).Scan(&appColumns); err != nil {
		t.Fatal(err)
	}
	if appColumns != 0 {
		t.Error("sessions.app survived the migrations")
	}
}

func TestStartupFailsWithoutUsableDatabase(t *testing.T) {
	t.Parallel()
	password := randomHex(t)
	unreachable := "ARTO_E2E_DATABASE_URL=postgres://arto:" + password + "@127.0.0.1:1/arto?connect_timeout=2"
	for _, tc := range []struct {
		name, want, config string
		env                []string
	}{
		{name: "no config", want: "-config PATH is required"},
		{name: "missing file", want: "no such file", config: "-"},
		{name: "local reserved", want: "requires the local Arto service", config: "mode = \"local\"\n" + postgresTOML, env: []string{unreachable}},
		{name: "invalid mode", want: "must be local or deployed", config: `mode = "hosted"`},
		{name: "unknown key", want: "unknown key database_url", config: `database_url = "postgres://x"`},
		{name: "unset variable", want: "storage.data.url references environment variable ARTO_E2E_DATABASE_URL, which is not set", config: postgresTOML},
		{name: "unreachable", want: "open store", config: postgresTOML, env: []string{unreachable}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if out := expectStartupFailure(t, tc.want, tc.config, tc.env...); strings.Contains(out, password) {
				t.Fatalf("output leaks the password:\n%s", out)
			}
		})
	}
}

// postgresTOML reads the database URL from ARTO_E2E_DATABASE_URL.
const postgresTOML = `[storage.data]
backend = "postgres"
url = "${ARTO_E2E_DATABASE_URL}"
`

// writeConfig writes a configuration file for one process.
func writeConfig(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// expectStartupFailure runs the server from config ("" runs it without
// -config; "-" names a missing file) with env and requires it to fail
// before startup with want. config sets no address: a failed startup never
// listens.
func expectStartupFailure(t *testing.T, want, config string, env ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var args []string
	switch config {
	case "":
	case "-":
		args = []string{"-config", filepath.Join(t.TempDir(), "missing.toml")}
	default:
		args = []string{"-config", writeConfig(t, config)}
	}
	cmd := exec.CommandContext(ctx, webBinary, args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if root := os.Getenv("ARTO_TEST_ARTIFACT_DIR"); root != "" {
		if !filepath.IsAbs(root) {
			t.Fatal("ARTO_TEST_ARTIFACT_DIR must be absolute")
		}
		f, err := os.CreateTemp(root, "e2e-startup-*.log")
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := f.Write(out)
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			t.Fatalf("write startup log: %v, close: %v", writeErr, closeErr)
		}
	}
	if err == nil || ctx.Err() != nil || !strings.Contains(string(out), want) {
		t.Fatalf("startup error = %v, want %q before startup:\n%s", err, want, out)
	}
	for _, msg := range []string{"listening", setupLogged} {
		if strings.Contains(string(out), msg) {
			t.Errorf("failed startup logged %q:\n%s", msg, out)
		}
	}
	return string(out)
}

type process struct {
	name string
	base string
	cmd  *exec.Cmd
	logs *lockedBuffer
	done chan error
}

// start runs binary from a configuration on the Postgres database at
// dbURL (passed through ${ARTO_E2E_DATABASE_URL}), a free address and its
// base URL, plus extra top-level TOML lines, and waits until it is ready.
func start(t *testing.T, binary, dbURL string, extra ...string) *process {
	t.Helper()
	p, err := launch(t, binary, dbURL, extra...)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// launch is start for any goroutine: it reports instead of failing t.
func launch(t *testing.T, binary, dbURL string, extra ...string) (*process, error) {
	return launchWith(t, binary, postgresTOML, []string{"ARTO_E2E_DATABASE_URL=" + dbURL}, extra...)
}

// startWith is start on the storage tables in storageTOML, with env as the
// process environment.
func startWith(t *testing.T, binary, storageTOML string, env []string, extra ...string) *process {
	t.Helper()
	p, err := launchWith(t, binary, storageTOML, env, extra...)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// launchWith is startWith for any goroutine: it reports instead of failing t.
func launchWith(t *testing.T, binary, storageTOML string, env []string, extra ...string) (*process, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	p := &process{name: filepath.Base(binary), base: "http://" + addr, logs: &lockedBuffer{}, done: make(chan error, 1)}
	src := strings.Join(extra, "\n") + "\n"
	if !strings.Contains(src, "base_url =") {
		src += fmt.Sprintf("base_url = %q\n", p.base)
	}
	src += fmt.Sprintf("[server]\naddr = %q\n", addr) + storageTOML
	file := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		return nil, err
	}
	p.cmd = exec.Command(binary, "-config", file)
	p.cmd.Env = env
	p.cmd.Stdout, p.cmd.Stderr = p.logs, p.logs
	if dir := os.Getenv("ARTO_TEST_ARTIFACT_DIR"); dir != "" {
		if !filepath.IsAbs(dir) {
			return nil, fmt.Errorf("ARTO_TEST_ARTIFACT_DIR must be absolute")
		}
		f, err := os.CreateTemp(dir, "e2e-"+p.name+"-*.log")
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { _ = f.Close() })
		p.cmd.Stdout, p.cmd.Stderr = io.MultiWriter(p.logs, f), io.MultiWriter(p.logs, f)
	}
	if err := p.cmd.Start(); err != nil {
		return nil, err
	}
	go func() { p.done <- p.cmd.Wait() }()
	t.Cleanup(func() {
		if p.cmd.ProcessState == nil {
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	})
	deadline := time.Now().Add(60 * time.Second)
	for {
		select {
		case err := <-p.done:
			p.done <- err
			return nil, fmt.Errorf("%s exited before ready: %v\n%s", p.name, err, p.logs.String())
		default:
		}
		if resp, err := http.Get(p.base + "/readyz"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return p, nil
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%s not ready:\n%s", p.name, p.logs.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// stop sends SIGTERM and requires a clean exit.
func (p *process) stop(t *testing.T) {
	t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-p.done:
		if err != nil {
			t.Fatalf("%s exited with %v:\n%s", p.name, err, p.logs.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("%s did not stop", p.name)
	}
}

func (p *process) waitLog(t *testing.T, re *regexp.Regexp) string {
	t.Helper()
	for range 50 {
		if m := re.FindString(p.logs.String()); m != "" {
			return m
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s log never matched %s:\n%s", p.name, re, p.logs.String())
	return ""
}

// browser is a client with its own cookie jar that does not follow
// redirects, so each 303 and its Location stay visible. Jars ignore ports,
// so a browser's session carries across restarts on a new port.
func browser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type reply struct {
	header   http.Header
	status   int
	location string
	body     string
}

func get(t *testing.T, c *http.Client, target string) reply {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	return do(t, c, req)
}

// post submits form as a browser would from a page of the target's origin.
func post(t *testing.T, c *http.Client, target string, form url.Values) reply {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", req.URL.Scheme+"://"+req.URL.Host)
	return do(t, c, req)
}

func do(t *testing.T, c *http.Client, req *http.Request) reply {
	t.Helper()
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return reply{header: resp.Header, status: resp.StatusCode, location: resp.Header.Get("Location"), body: string(body)}
}

func (r reply) wantStatus(t *testing.T, what string, status int) {
	t.Helper()
	if r.status != status {
		t.Fatalf("%s = %d, want %d:\n%s", what, r.status, status, r.body)
	}
}

func (r reply) wantRedirect(t *testing.T, what, location string) {
	t.Helper()
	if r.status != http.StatusSeeOther || r.location != location {
		t.Fatalf("%s = %d to %q, want 303 to %q:\n%s", what, r.status, r.location, location, r.body)
	}
}

func expect(t *testing.T, c *http.Client, target string, status int) string {
	t.Helper()
	r := get(t, c, target)
	r.wantStatus(t, "GET "+target, status)
	return r.body
}

// signIn posts the password form and requires a session cookie named
// cookie.
func signIn(t *testing.T, c *http.Client, p *process, email, password, cookie string) {
	t.Helper()
	r := post(t, c, p.base+"/login", url.Values{"email": {email}, "password": {password}, "next": {"/"}})
	r.wantStatus(t, p.name+" password login", http.StatusSeeOther)
	requireCookie(t, c, p.base, cookie)
}

func requireCookie(t *testing.T, c *http.Client, base, name string) {
	t.Helper()
	if !hasCookie(t, c, base, name) {
		t.Fatalf("no %s cookie for %s", name, base)
	}
}

func hasCookie(t *testing.T, c *http.Client, base, name string) bool {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == name {
			return true
		}
	}
	return false
}

// ownedBy creates a login role that owns the database at dbURL and returns
// the URL that connects as it.
func ownedBy(t *testing.T, dbURL, role, password string) string {
	t.Helper()
	u, err := url.Parse(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	db := openSQL(t, dbURL)
	// Identifiers and the password literal are generated hex.
	for _, stmt := range []string{
		"CREATE ROLE " + role + " LOGIN PASSWORD '" + password + "'",
		"ALTER DATABASE " + strings.TrimPrefix(u.Path, "/") + " OWNER TO " + role,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	u.User = url.UserPassword(role, password)
	return u.String()
}

// openSQL uses the driver storetest registers.
func openSQL(t *testing.T, dbURL string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func randomHex(t *testing.T) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// suppliedBinary returns the prebuilt binary in ARTO_E2E_WEB_BINARY, if set.
func suppliedBinary() (string, bool, error) {
	web, ok := os.LookupEnv("ARTO_E2E_WEB_BINARY")
	if !ok {
		return "", false, nil
	}
	info, err := os.Stat(web)
	if !filepath.IsAbs(web) || err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return "", true, fmt.Errorf("E2E binary must be an absolute executable regular file: %q", web)
	}
	return web, true, nil
}
