package e2e

import (
	"database/sql"
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// teamsOn is the storage-file suffix that turns team collaboration on.
const teamsOn = "[teams]\nenabled = true\n"

// teamsLogged matches the startup line that reports the teams setting.
var teamsLogged = regexp.MustCompile(`teams configuration\W+enabled\W+(true|false)`)

// TestTeams is teams v2 with the built binary on every storage
// combination. Setup creates Ada's team Studio; Ada creates Research for
// Lee, who signs up through the admin invitation, and invites Mia to Studio.
// Mia's agent, connected to her one team, uploads an image and publishes
// team artifacts that Studio reads, lists and searches and Research never
// reaches. Ada joins Research too and picks it at consent: that token reads
// and writes only in Research. Mia makes one artifact a link that anyone
// opens. Removing Ada from Research ends her Research token and reads at
// once while the content stays in the team. On the filesystem combinations
// an orderly restart with teams off leaves only the installation team
// (Studio) working, with Research dormant and Lee teamless, and a restart
// with teams on restores both. No token is logged.
func TestTeams(t *testing.T) {
	t.Parallel()
	for _, data := range []string{"sqlite", "postgres"} {
		for _, files := range []string{"filesystem", "s3"} {
			t.Run(data+"/"+files, func(t *testing.T) {
				t.Parallel()
				testTeams(t, data, files)
			})
		}
	}
}

func testTeams(t *testing.T, data, files string) {
	const password = "correct horse battery"
	storage := newDeployedStorage(t, data, files)
	secrets := storage.Secrets
	var procs []*process
	var baseURL string
	// run starts the one instance on the same data, teams on or off; every
	// start after the first keeps the first base URL (OAuth audience, links).
	run := func(teams bool) *process {
		t.Helper()
		extra := []string{`mode = "deployed"`}
		if baseURL != "" {
			extra = append(extra, fmt.Sprintf("base_url = %q", baseURL))
		}
		src := storage.TOML
		if teams {
			src += teamsOn
		}
		p := startWith(t, webBinary, src, storage.Env, extra...)
		if baseURL == "" {
			baseURL = p.base
		}
		if m := teamsLogged.FindStringSubmatch(p.logs.String()); m == nil || m[1] != fmt.Sprint(teams) {
			t.Fatalf("startup did not log teams enabled=%t:\n%s", teams, p.logs.String())
		}
		procs = append(procs, p)
		return p
	}
	anon := browser(t)

	// Setup creates the instance admin and the installation team.
	web := run(true)
	ada := setupInstallation(t, web, "ada@example.com", "Ada", password, "Studio", "studio")
	get(t, ada, web.base+"/").wantRedirect(t, "GET / with teams on", "/t/studio/")
	reactDocument(t, ada, web.base+"/t/studio/")
	reactDocument(t, ada, web.base+"/admin")

	// A second team whose admin has no account yet, and a member invitation.
	leeInvite := createTeam(t, ada, web, "Research", "research", "lee@example.com")
	lee, slug := signUpAndJoin(t, web, leeInvite, "lee@example.com", "Lee", password)
	if slug != "research" {
		t.Fatalf("Lee joined %q, want research", slug)
	}
	miaInvite := inviteMember(t, ada, web, "studio", "mia@example.com")
	mia, slug := signUpAndJoin(t, web, miaInvite, "mia@example.com", "Mia", password)
	if slug != "studio" {
		t.Fatalf("Mia joined %q, want studio", slug)
	}

	// Mia's agent works in her one team.
	mg := issueDeployedOAuth(t, web, web, mia, "mia@example.com")
	miaMCP := connectDeployedMCP(t, web, mg.Access)
	pngBytes := testPNG(t)
	var image struct{ Path, Markdown string }
	callTool(t, miaMCP, "upload_image", map[string]any{
		"data_base64": base64.StdEncoding.EncodeToString(pngBytes), "alt": "A red square",
	}, &image)
	roadmap := createArtifact(t, miaMCP, map[string]any{
		"persona": personaHandle(t, miaMCP), "title": "Team roadmap", "visibility": "team",
		"body_markdown": "# Team roadmap\n\nQuarterly milestones for the studio.\n\n" + image.Markdown,
	})
	notes := createArtifact(t, miaMCP, map[string]any{
		"persona": personaHandle(t, miaMCP), "title": "Team notes", "visibility": "team", "body_markdown": "Standup notes.",
	})
	_ = miaMCP.Close()
	expect(t, ada, web.base+roadmap.path(), http.StatusOK)
	expectMedia(t, ada, web.base+image.Path, pngBytes)
	if !teamLists(t, ada, web, "studio", roadmap.path()) {
		t.Error("Studio library does not list Mia's team artifact for Ada")
	}
	if !teamSearch(t, ada, web, "studio", "milestones", roadmap.path()) {
		t.Error("Studio search does not find Mia's team artifact for Ada")
	}
	// Ada's agent, connected while Ada has one team.
	ag := issueDeployedOAuth(t, web, web, ada, "ada@example.com")
	adaMCP := connectDeployedMCP(t, web, ag.Access)
	var read struct {
		Author string
		Mine   bool
	}
	callTool(t, adaMCP, "get_artifact", map[string]any{"id": roadmap.ID}, &read)
	if read.Author != "Mia" || read.Mine {
		t.Errorf("Ada's agent reads the roadmap by %q, mine %t; want Mia's, not mine", read.Author, read.Mine)
	}
	expect(t, lee, web.base+roadmap.path(), http.StatusNotFound)
	expect(t, lee, web.base+"/t/studio/", http.StatusNotFound)
	expect(t, lee, web.base+"/t/studio"+api+"/library", http.StatusNotFound)
	expect(t, lee, web.base+api+"/artifacts/"+roadmap.ID, http.StatusNotFound)
	if teamSearch(t, lee, web, "research", "milestones", roadmap.path()) {
		t.Error("Research search finds a Studio artifact")
	}
	get(t, anon, web.base+roadmap.path()).wantStatus(t, "anonymous GET team artifact", http.StatusSeeOther)
	if got := storage.Blobs(); len(got) != 1 {
		t.Fatalf("%s blobs after one team upload = %v, want one", files, got)
	}

	// An existing account joins a second team and picks it at consent.
	adaJoin := inviteMember(t, lee, web, "research", "ada@example.com")
	if slug := acceptInvite(t, ada, web, adaJoin); slug != "research" {
		t.Fatalf("Ada joined %q, want research", slug)
	}
	rg := issueTeamOAuth(t, web, web, ada, "ada@example.com", "Research")
	researchMCP := connectDeployedMCP(t, web, rg.Access)
	findings := createArtifact(t, researchMCP, map[string]any{
		"persona": personaHandle(t, researchMCP), "title": "Research findings", "visibility": "team", "body_markdown": "What we found.",
	})
	_ = researchMCP.Close()
	expect(t, lee, web.base+findings.path(), http.StatusOK)
	if !teamLists(t, lee, web, "research", findings.path()) {
		t.Error("Research library does not list Ada's team artifact for Lee")
	}
	expect(t, mia, web.base+findings.path(), http.StatusNotFound)
	// The Studio token stays in Studio, even for the author.
	expectMCPPostNotFound(t, adaMCP, findings.ID)
	_ = adaMCP.Close()

	// A link artifact opens for anyone with the link.
	if r := post(t, mia, web.base+"/p/"+roadmap.ID+"/visibility", url.Values{"visibility": {"link"}}); r.status != http.StatusSeeOther {
		t.Fatalf("make the roadmap a link = %d:\n%s", r.status, r.body)
	}
	expect(t, anon, web.base+roadmap.path(), http.StatusOK)
	expect(t, anon, web.base+"/og/p/"+roadmap.ID+".png", http.StatusOK)
	expect(t, lee, web.base+roadmap.path(), http.StatusOK)

	// Removal is immediate: the Research token and reads end; the content
	// stays in the team.
	removeMember(t, lee, web, "research", "ada@example.com", false)
	expectBearerRejected(t, web, rg.Access)
	expect(t, ada, web.base+"/t/research/", http.StatusNotFound)
	expect(t, ada, web.base+findings.path(), http.StatusNotFound)
	expect(t, ada, web.base+"/t/research"+api+"/library", http.StatusNotFound)
	expect(t, ada, web.base+api+"/artifacts/"+findings.ID, http.StatusNotFound)
	expect(t, lee, web.base+findings.path(), http.StatusOK)

	// The off/on cycle depends on the data engine, not the files backend.
	if files == "filesystem" {
		web.stop(t)
		web = run(false)
		for _, path := range []string{"/t/studio/", "/admin/teams"} {
			expect(t, ada, web.base+path, http.StatusNotFound)
		}
		expect(t, ada, web.base+"/admin/invites", http.StatusOK)
		// A team artifact in the installation team reads as private.
		expect(t, ada, web.base+notes.path(), http.StatusNotFound)
		expect(t, mia, web.base+notes.path(), http.StatusOK)
		expect(t, anon, web.base+roadmap.path(), http.StatusOK)
		if got := reactLibrary(t, ada, web.base, ""); got.Total != 0 {
			t.Errorf("Ada's library with teams off = %v, want only her own artifacts (none here)", got.Items)
		}
		// Lee belongs only to the dormant Research team.
		post(t, browser(t), web.base+"/login", url.Values{"email": {"lee@example.com"}, "password": {password}, "next": {"/"}}).
			wantStatus(t, "teamless password login", http.StatusForbidden)
		get(t, lee, web.base+"/settings").wantRedirect(t, "teamless GET /settings", "/login?next=%2Fsettings")
		// The teamless session no longer signs Lee in.
		get(t, lee, web.base+findings.path()).wantRedirect(t, "teamless GET dormant team artifact",
			"/login?next="+url.QueryEscape(findings.path()))
		// Studio is the installation team, so Mia's agent keeps working.
		miaMCP = connectDeployedMCP(t, web, mg.Access)
		callTool(t, miaMCP, "get_artifact", map[string]any{"id": notes.ID}, &read)
		_ = miaMCP.Close()
		web.stop(t)

		web = run(true)
		lee = browser(t)
		signIn(t, lee, web, "lee@example.com", password, webCookie)
		expect(t, lee, web.base+findings.path(), http.StatusOK)
		expect(t, ada, web.base+notes.path(), http.StatusOK)
		reactDocument(t, ada, web.base+"/t/studio/")
	}
	web.stop(t)

	for what, s := range map[string]string{
		"Mia's access token": mg.Access, "Mia's refresh token": mg.Refresh,
		"Ada's access token": ag.Access, "Ada's refresh token": ag.Refresh,
		"Ada's Research access token": rg.Access, "Ada's Research refresh token": rg.Refresh,
		"Lee's invitation": joinToken(t, leeInvite), "Mia's invitation": joinToken(t, miaInvite),
		"Ada's invitation": joinToken(t, adaJoin),
	} {
		secrets[what] = s
	}
	for _, p := range procs {
		for what, s := range secrets {
			if strings.Contains(p.logs.String(), s) {
				t.Errorf("%s logs contain %s", p.name, what)
			}
		}
	}
}

// setupInstallation creates the instance admin and the installation team
// through the logged setup URL and returns the signed-in browser.
func setupInstallation(t *testing.T, p *process, email, name, password, teamName, teamSlug string) *http.Client {
	t.Helper()
	setupURL := p.waitLog(t, regexp.MustCompile(regexp.QuoteMeta(p.base)+`/setup\?token=[A-Za-z0-9_-]{43}`))
	c := browser(t)
	post(t, c, p.base+"/setup", url.Values{
		"email": {email}, "display_name": {name}, "password": {password}, "team_name": {teamName}, "team_slug": {teamSlug},
		"token": {strings.TrimPrefix(setupURL, p.base+"/setup?token=")},
	}).wantRedirect(t, "setup", "/admin")
	return c
}

// personaHandle is the first persona the connection lists.
func personaHandle(t *testing.T, cs *mcp.ClientSession) string {
	t.Helper()
	var res struct{ Personas []struct{ Handle string } }
	callTool(t, cs, "list_personas", map[string]any{}, &res)
	if len(res.Personas) == 0 {
		t.Fatal("list_personas returned none")
	}
	return res.Personas[0].Handle
}

// teamLists reports whether the team library at /t/{slug}/ links to
// postPath for c.
func teamLists(t *testing.T, c *http.Client, p *process, slug, postPath string) bool {
	t.Helper()
	return reactLibrary(t, c, p.base+"/t/"+slug, "").contains(postPath)
}

// teamSearch reports whether searching the team library for q finds
// postPath for c.
func teamSearch(t *testing.T, c *http.Client, p *process, slug, q, postPath string) bool {
	t.Helper()
	return reactLibrary(t, c, p.base+"/t/"+slug, q).contains(postPath)
}

// expectBearerRejected requires /mcp to refuse token.
func expectBearerRejected(t *testing.T, p *process, token string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, p.base+"/mcp", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	do(t, browser(t), req).wantStatus(t, "MCP with an ended token", http.StatusUnauthorized)
}

// joinToken is the token of an invitation path /join/{token}.
func joinToken(t *testing.T, path string) string {
	t.Helper()
	token, ok := strings.CutPrefix(path, "/join/")
	if !ok || token == "" {
		t.Fatalf("invitation path %q", path)
	}
	return token
}

// artifactRef names an artifact by id and slug.
type artifactRef struct{ ID, Slug string }

func (a artifactRef) path() string { return "/p/" + a.Slug + "--" + a.ID }

func createArtifact(t *testing.T, cs *mcp.ClientSession, args map[string]any) artifactRef {
	t.Helper()
	var a artifactRef
	callTool(t, cs, "create_artifact", args, &a)
	if a.ID == "" || a.Slug == "" {
		t.Fatalf("create_artifact %v returned %+v", args["title"], a)
	}
	return a
}

// signUp creates a password account through an installation-team
// invitation from admin (teams off).
func signUp(t *testing.T, p *process, admin *http.Client, email, name, password string) *http.Client {
	t.Helper()
	c, team := signUpAndJoin(t, p, joinPath(t, post(t, admin, p.base+"/admin/invites", url.Values{"email": {email}})), email, name, password)
	if team != "" {
		t.Fatalf("installation invitation landed in team %q, want / with teams off", team)
	}
	return c
}

// joinPath finds the one invitation link a page shows and returns its path:
// the issuer copies it and delivers it privately.
func joinPath(t *testing.T, r reply) string {
	t.Helper()
	r.wantStatus(t, "issue invitation", http.StatusOK)
	links := regexp.MustCompile(`https?://[^/"'\s<>]+(/join/[A-Za-z0-9_%-]+)`).FindAllStringSubmatch(html.UnescapeString(r.body), -1)
	if len(links) == 0 {
		t.Fatalf("no invitation link on the page:\n%s", r.body)
	}
	return links[0][1]
}

// createTeam creates a team whose first admin has no account yet and
// returns the admin invitation's path.
func createTeam(t *testing.T, admin *http.Client, p *process, name, slug, adminEmail string) string {
	t.Helper()
	return joinPath(t, post(t, admin, p.base+"/admin/teams", url.Values{"name": {name}, "slug": {slug}, "email": {adminEmail}}))
}

func inviteMember(t *testing.T, owner *http.Client, p *process, slug, email string) string {
	t.Helper()
	return joinPath(t, post(t, owner, p.base+"/t/"+slug+"/settings/invites", url.Values{"email": {email}}))
}

// joinedSlug is the team slug of a join's landing, the team library; ""
// for the library at / (the installation team with teams off).
func joinedSlug(t *testing.T, what string, r reply) string {
	t.Helper()
	if r.status == http.StatusSeeOther && r.location == "/" {
		return ""
	}
	slug, ok := strings.CutPrefix(r.location, "/t/")
	slug, slash := strings.CutSuffix(slug, "/")
	if r.status != http.StatusSeeOther || !ok || !slash || slug == "" || strings.Contains(slug, "/") {
		t.Fatalf("%s = %d to %q:\n%s", what, r.status, r.location, r.body)
	}
	return slug
}

// acceptInvite confirms an invitation for the signed-in account and
// returns the team's slug.
func acceptInvite(t *testing.T, c *http.Client, p *process, invite string) string {
	t.Helper()
	expect(t, c, p.base+invite, http.StatusOK)
	r := post(t, c, p.base+invite, nil)
	slug := joinedSlug(t, "join", r)
	expect(t, c, p.base+r.location, http.StatusOK)
	return slug
}

// signUpAndJoin creates a password account through an invitation, which
// joins its team in the same step, and returns the team's slug.
func signUpAndJoin(t *testing.T, p *process, invite, email, name, password string) (*http.Client, string) {
	t.Helper()
	c := browser(t)
	expect(t, c, p.base+invite+"/signup", http.StatusOK)
	r := post(t, c, p.base+invite+"/signup", url.Values{"email": {email}, "display_name": {name}, "password": {password}})
	slug := joinedSlug(t, "invitation signup "+email, r)
	expect(t, c, p.base+r.location, http.StatusOK)
	return c, slug
}

// removeMember checks the roster and review before posting the Go form.
func removeMember(t *testing.T, owner *http.Client, p *process, slug, email string, deletePrivate bool) {
	t.Helper()
	team := "/t/" + slug
	settings := team + "/settings"
	rosterAPI := p.base + team + api + "/settings"
	reactDocument(t, owner, p.base+settings)
	var roster struct {
		Members []struct {
			ID, Email string
			CanRemove bool
		}
	}
	readAPI(t, owner, rosterAPI, &roster)
	for _, member := range roster.Members {
		if member.Email != email || !member.CanRemove || member.ID == "" {
			continue
		}
		remove := "/members/" + member.ID + "/remove"
		path := settings + remove
		reactDocument(t, owner, p.base+path)
		var review struct{ ID, Email string }
		readAPI(t, owner, rosterAPI+remove, &review)
		if review.ID != member.ID || review.Email != email {
			t.Fatal("removal review returned a different member")
		}
		form, notice := url.Values{}, "team-member-removed"
		if deletePrivate {
			form.Set("delete_private", "yes")
			notice += "-private"
		}
		post(t, owner, p.base+path, form).wantRedirect(t, "remove "+email, settings+"?notice="+notice)
		return
	}
	t.Fatalf("team settings did not offer removal of %s", email)
}

// expectDefaultTeam requires accounts users, each a member of the
// installation's default team, instance admins as its admins.
func expectDefaultTeam(t *testing.T, db *sql.DB, users int) {
	t.Helper()
	var accounts, members, admins int
	if err := db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM users),
		(SELECT count(*) FROM users u JOIN installation i ON i.team_id = 'default'
			JOIN team_members m ON m.team_id = i.team_id AND m.user_id = u.id),
		(SELECT count(*) FROM users u JOIN team_members m ON m.team_id = 'default' AND m.user_id = u.id
			WHERE (u.role = 'admin') = (m.role = 'admin'))`).Scan(&accounts, &members, &admins); err != nil {
		t.Fatal(err)
	}
	if accounts != users || members != users || admins != users {
		t.Fatalf("accounts = %d, default team members = %d, with matching roles = %d; want %d each", accounts, members, admins, users)
	}
}

// openSQLite opens an app's SQLite file with the driver storetest's store
// registers.
func openSQLite(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
