package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const localOrigin = "http://arto.local"

func TestLocalBinaryFromCleanHome(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		t.Skip("isolated foreground Unix service requires a regular Linux user")
	}
	home := t.TempDir()
	runDir, err := os.MkdirTemp("", "arto-local-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(runDir) })
	env := []string{"HOME=" + home, "XDG_RUNTIME_DIR=" + runDir}
	socket := filepath.Join(runDir, "arto", "arto.sock")
	db := filepath.Join(home, ".local", "share", "arto", "arto.db")

	// A local configuration this build cannot run fails before the
	// database or socket exists, and is never replaced.
	config := filepath.Join(filepath.Dir(db), "config.toml")
	if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]string{
		`mode = "deployed"`:          "conflicts with the local Arto service",
		"[server]\naddr = \":8080\"": "applies only to deployed mode",
		teamsOn:                      "teams.enabled = true applies only to deployed mode; local Arto is single-owner and has no teams",
	} {
		if err := os.WriteFile(config, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"service", "run"}, {"service", "start"}, {"config", "check"}} {
			cmd := exec.CommandContext(t.Context(), webBinary, args...)
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), want) {
				t.Fatalf("%v with %q = %v, %s", args, src, err, out)
			}
		}
		for _, path := range []string{socket, db} {
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("%s exists after a rejected configuration: %v", path, err)
			}
		}
		if got, err := os.ReadFile(config); err != nil || string(got) != src {
			t.Fatalf("rejected configuration replaced: %q, %v", got, err)
		}
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}

	first, second := startLocalProcess(t, env), startLocalProcess(t, env)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Jar: jar,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			},
		},
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	t.Cleanup(client.CloseIdleConnections)
	waitLocalReady(t, client)
	winner, loser := first, second
	select {
	case <-first.done:
		winner, loser = second, first
	case <-second.done:
	case <-time.After(10 * time.Second):
		t.Fatal("both local processes still running after claiming one installation")
	}
	if loser.err == nil || !strings.Contains(loser.logs.String(), "already in use") {
		t.Fatalf("losing service = %v, %s", loser.err, loser.logs.String())
	}
	// The credential-free owner is the admin of the one default team.
	sqlDB := openSQLite(t, db)
	expectLocalTeams := func() {
		t.Helper()
		expectDefaultTeam(t, sqlDB, 1)
		var others, members int
		if err := sqlDB.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM teams WHERE id <> 'default'),
			(SELECT count(*) FROM team_members WHERE team_id <> 'default')`).Scan(&others, &members); err != nil || others+members != 0 {
			t.Fatalf("local other teams = %d, memberships = %d, %v", others, members, err)
		}
	}
	expectLocalTeams()
	// First boot wrote the default configuration: SQLite and image files
	// in the data directory.
	firstBoot, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`mode = "local"`, "[storage.data]\nbackend = \"sqlite\"\npath = \"arto.db\"",
		"[storage.files]\nbackend = \"filesystem\"\npath = \"files\""} {
		if !strings.Contains(string(firstBoot), want) {
			t.Fatalf("first boot configuration lacks %q:\n%s", want, firstBoot)
		}
	}
	files := filepath.Join(filepath.Dir(db), "files")
	check := exec.CommandContext(t.Context(), webBinary, "config", "check")
	check.Env = env
	resolved, err := check.CombinedOutput()
	if err != nil {
		t.Fatalf("config check: %v\n%s", err, resolved)
	}
	for _, want := range []string{`backend = "sqlite"`, fmt.Sprintf("path = %q", db), `backend = "filesystem"`, fmt.Sprintf("path = %q", files)} {
		if !strings.Contains(string(resolved), want) {
			t.Errorf("config check lacks %q:\n%s", want, resolved)
		}
	}
	// An uploaded image lands in files/ and is served from there.
	imagePath := filepath.Join(t.TempDir(), "square.png")
	pngBytes := testPNG(t)
	if err := os.WriteFile(imagePath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	upload := exec.CommandContext(t.Context(), webBinary, "image", "upload", "--file", imagePath, "--alt", "A red square", "--json")
	upload.Env = env
	out, err := upload.Output()
	if err != nil {
		t.Fatalf("image upload: %v", err)
	}
	var uploaded struct{ Path string }
	if err := json.Unmarshal(out, &uploaded); err != nil || !strings.HasPrefix(uploaded.Path, "/media/") {
		t.Fatalf("image upload = %s, %v", out, err)
	}
	if got := blobFiles(t, files); len(got) != 1 {
		t.Fatalf("blob files after one upload = %v, want one", got)
	}
	if got := blobFiles(t, filepath.Dir(db)); len(got) != 1 {
		t.Fatalf("blob files in the data directory = %v, want only the one in files/", got)
	}
	expectMedia(t, client, localOrigin+uploaded.Path, pngBytes)
	for path, perm := range map[string]os.FileMode{db: 0o600, config: 0o600, files: 0o700, socket: 0o600, filepath.Dir(socket): 0o700} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != perm {
			t.Errorf("%s mode %o, wanted %o", path, fi.Mode().Perm(), perm)
		}
	}

	// First boot must serve the app directly over the private socket.
	listing := reactLibrary(t, client, localOrigin, "terminal")
	if len(listing.Items) != 1 || listing.Items[0].Title != "Welcome to Arto" {
		t.Fatal("local search lost the welcome artifact")
	}
	seed := listing.Items[0]
	if seed.ID == "" || seed.Path != "/p/welcome-to-arto--"+seed.ID {
		t.Fatal("local library returned an invalid welcome path")
	}
	doc := reactDocument(t, client, localOrigin+seed.Path+"?focus=1")
	checkReactEntry(t, client, localOrigin, doc)
	if strings.Contains(doc, "/manifest.webmanifest") || !strings.Contains(doc, "data-focus") {
		t.Fatal("local focus deep link lost focus or loaded the deployed manifest")
	}
	var artifact struct{ CopyURL, BodyHTML string }
	readAPI(t, client, localOrigin+api+"/artifacts/"+seed.ID, &artifact)
	if artifact.CopyURL != "arto://artifact/"+seed.ID || !strings.Contains(artifact.BodyHTML, "Check the local service") {
		t.Fatal("welcome artifact lost its desktop link or body")
	}
	reactDocument(t, client, localOrigin+"/settings")
	var session struct{ Local, Admin bool }
	readAPI(t, client, localOrigin+api+"/session", &session)
	if !session.Local || session.Admin {
		t.Fatal("expected local owner without deployed admin privileges")
	}
	reactDocument(t, client, localOrigin+"/settings/notifications")
	var notices struct {
		Mode      string
		Available *bool
	}
	readAPI(t, client, localOrigin+api+"/settings/notifications", &notices)
	if notices.Mode != "local" || notices.Available == nil || *notices.Available {
		t.Fatal("headless service reported the wrong notification capability")
	}

	examples := regexp.MustCompile(`\barto (?:service (?:status|start)|version) --json`).FindAllString(artifact.BodyHTML, -1)
	if len(examples) != 3 {
		t.Fatalf("wanted three documented CLI examples, found %v", examples)
	}
	t.Run("concurrent clients", func(t *testing.T) {
		for _, example := range examples {
			t.Run(example, func(t *testing.T) {
				t.Parallel()
				cmd := exec.CommandContext(t.Context(), webBinary, strings.Fields(example)[1:]...)
				cmd.Env = env
				out, err := cmd.Output()
				if err != nil {
					var exit *exec.ExitError
					if errors.As(err, &exit) {
						t.Log(string(exit.Stderr))
					}
					t.Fatal(err)
				}
				var res struct {
					Identity string
					State    string
					Instance struct{ PID int }
				}
				if err := json.Unmarshal(out, &res); err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(example, "arto service ") {
					if res.State != "ready" || res.Instance.PID != winner.cmd.Process.Pid {
						t.Fatalf("example did not reach the foreground service: %s", out)
					}
				} else if res.Identity != "arto" {
					t.Fatalf("version example did not report the installation: %s", out)
				}
				reactDocument(t, client, localOrigin+seed.Path)
			})
		}
	})

	for _, path := range []string{"/admin", "/admin/users", "/setup", "/login", "/signup",
		"/auth/google", "/auth/google/callback", "/set-password", "/settings/tokens",
		"/settings/connections", "/oauth/authorize", "/mcp", "/sw.js", "/manifest.webmanifest",
		"/manage", "/privacy", "/terms", "/robots.txt",
		"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp", "/u/local", "/og/site.png", "/_/agent/list",
		"/t/default/", "/t/default/_/api/v1/search", "/t/default/media", "/t/default/settings",
		"/admin/teams", "/join/x", "/join/done", api + "/admin", api + "/settings/connections"} {
		get(t, client, localOrigin+path).wantStatus(t, path, http.StatusNotFound)
	}
	for _, path := range []string{"/mcp", "/oauth/token", "/oauth/register", "/settings/tokens", "/logout",
		"/settings/profile", "/settings/posts", "/settings/password", "/p/" + seed.ID + "/visibility",
		"/join/x", "/admin/teams", "/t/default/settings/invites", "/t/default/settings/leave",
		"/settings/notifications/subscription", "/_/agent/list"} {
		post(t, client, localOrigin+path, nil).wantStatus(t, path, http.StatusNotFound)
	}

	personas := readAPI(t, client, localOrigin+api+"/settings/personas", &struct{}{})
	personal := regexp.MustCompile(`"handle":"([^"]+)","name":"Personal"`).FindStringSubmatch(personas)
	if personal == nil {
		t.Fatal("local settings did not show the seeded persona")
	}
	form := url.Values{"handle": {"personal-notes"}, "name": {"Personal Notes"}, "brief": {"Write clear notes."}}
	const saved = "/settings/personas/personal-notes?notice=persona-saved"
	post(t, client, localOrigin+"/settings/personas/"+personal[1], form).wantRedirect(t, "edit local persona", saved)
	reactDocument(t, client, localOrigin+"/settings/agents")

	deletePath := localOrigin + "/p/" + seed.ID + "/delete"
	crossSite, err := http.NewRequestWithContext(t.Context(), http.MethodPost, deletePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	crossSite.Header.Set("Origin", "https://external.invalid")
	do(t, client, crossSite).wantStatus(t, "cross-site deletion", http.StatusForbidden)
	post(t, client, deletePath, nil).wantRedirect(t, "delete welcome", "/")
	const deleted = "Deleted “Welcome to Arto”"
	if !strings.Contains(reactDocument(t, client, localOrigin+"/"), deleted) {
		t.Error("library lost the delete notice")
	}
	if strings.Contains(reactDocument(t, client, localOrigin+"/"), deleted) {
		t.Error("delete notice survived its first view")
	}
	winner.stop(t)
	client.CloseIdleConnections()

	// Restart with the owner's comment and a setting that has since been
	// retired. Neither changes the app, and the file stays as they left it.
	editedConfig := append([]byte("# edited by the owner\n"), firstBoot...)
	editedConfig = append(editedConfig, retiredUI...)
	if err := os.WriteFile(config, editedConfig, 0o600); err != nil {
		t.Fatal(err)
	}
	restarted := startLocalProcess(t, env)
	waitLocalReady(t, client)
	get(t, client, localOrigin+seed.Path).wantStatus(t, "deleted welcome after restart", http.StatusNotFound)
	if listing := reactLibrary(t, client, localOrigin, ""); listing.Total != 0 {
		t.Error("deleted welcome returned to the library after restart")
	}
	expect(t, client, localOrigin+api+"/artifacts/"+seed.ID, http.StatusNotFound)
	reactDocument(t, client, localOrigin+saved)
	var persona struct {
		Brief, Notice string
		Persona       struct{ Handle string }
	}
	readAPI(t, client, localOrigin+api+saved, &persona)
	if persona.Persona.Handle != "personal-notes" || persona.Brief != "Write clear notes." || persona.Notice != "Persona saved." {
		t.Fatal("persona change did not survive the restart")
	}
	expectLocalTeams()
	restarted.stop(t)
	if got, err := os.ReadFile(config); err != nil || string(got) != string(editedConfig) {
		t.Errorf("restart rewrote the configuration: %q, %v", got, err)
	}
	for _, p := range []*localProcess{first, second, restarted} {
		if log := p.logs.String(); strings.Contains(log, setupLogged) || strings.Contains(log, "/setup?") {
			t.Fatalf("local service issued a setup link: %s", log)
		}
	}
}

type localProcess struct {
	cmd  *exec.Cmd
	logs lockedBuffer
	done chan struct{}
	err  error
}

func startLocalProcess(t *testing.T, env []string) *localProcess {
	t.Helper()
	p := &localProcess{cmd: exec.CommandContext(t.Context(), webBinary, "service", "run"), done: make(chan struct{})}
	p.cmd.Env = env
	p.cmd.Stderr = &p.logs
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		p.err = p.cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-p.done
	})
	return p
}

func (p *localProcess) stop(t *testing.T) {
	t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.done:
		if p.err != nil {
			t.Fatalf("local service exited with %v: %s", p.err, p.logs.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("local service did not stop")
	}
}

func waitLocalReady(t *testing.T, client *http.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, localOrigin+"/__arto/ready", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
			err = fmt.Errorf("readiness returned %d", resp.StatusCode)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("local Unix service did not become ready: %v", err)
		case <-tick.C:
		}
	}
}
