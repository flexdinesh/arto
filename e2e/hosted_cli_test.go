package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestHostedCLI(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	storage := fmt.Sprintf("[storage.data]\nbackend = \"sqlite\"\npath = %q\n[storage.files]\nbackend = \"filesystem\"\npath = %q\n",
		filepath.Join(dir, "data", "arto.db"), filepath.Join(dir, "files"))
	server := startWith(t, webBinary, storage, []string{}, `mode = "deployed"`)
	setupURL := server.waitLog(t, regexp.MustCompile(regexp.QuoteMeta(server.base)+`/setup\?token=[A-Za-z0-9_-]{43}`))
	admin := browser(t)
	post(t, admin, server.base+"/setup", url.Values{
		"email": {"admin@example.com"}, "display_name": {"Admin"}, "password": {"correct horse battery"}, "team_name": {"Default team"},
		"token": {strings.TrimPrefix(setupURL, server.base+"/setup?token=")},
	}).wantRedirect(t, "setup", "/admin")

	home := t.TempDir()
	cfg := filepath.Join(home, "config")
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	command := func(input string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, webBinary, append(args, "--url", server.base)...)
		cmd.Env = []string{"HOME=" + home, "XDG_CONFIG_HOME=" + cfg, "XDG_DATA_HOME=" + filepath.Join(home, "data")}
		cmd.Stdin = strings.NewReader(input)
		return cmd
	}
	cli := func(dst any, input string, args ...string) {
		t.Helper()
		cmd := command(input, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, &stderr)
		}
		if dst != nil {
			if err := json.Unmarshal(out, dst); err != nil {
				t.Fatalf("%v did not return JSON: %v", args, err)
			}
		}
	}
	wantLogin := func() {
		t.Helper()
		out, err := command("", "persona", "list").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "auth login --url "+server.base) {
			t.Fatalf("unauthenticated CLI returned %v: %s", err, out)
		}
	}
	wantLogin()
	approveHostedCLI(t, command("", "auth", "login"), server, admin)

	var guide struct{ Markdown string }
	cli(&guide, "", "guide", "--json")
	if guide.Markdown == "" {
		t.Fatal("empty hosted posting guide")
	}
	var personas struct{ Personas []struct{ Handle string } }
	cli(&personas, "", "persona", "list")
	if len(personas.Personas) != 1 || personas.Personas[0].Handle != "admin" {
		t.Fatalf("unexpected hosted personas: %+v", personas)
	}
	var uploaded struct{ Markdown string }
	cli(&uploaded, `<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"><circle cx="4" cy="4" r="4"/></svg>`,
		"image", "upload", "--file", "-", "--alt", "A circle")
	if !strings.Contains(uploaded.Markdown, "/media/") {
		t.Fatal("hosted image upload did not return a media reference")
	}
	const title = "Hosted CLI runbook"
	body := "# " + title + "\n\n" + uploaded.Markdown
	var checked struct {
		Valid      bool
		Title      string
		Validation validationReceipt
	}
	cli(&checked, body, "artifact", "check", "--format", "markdown", "--body-file", "-")
	if !checked.Valid || checked.Title != title || checked.Validation.TitleOrigin != "heading" || checked.Validation.ID != "" {
		t.Fatalf("unexpected hosted check result: %+v", checked)
	}
	var artifact agentArtifact
	cli(&artifact, body, "artifact", "create", "--format", "markdown", "--status", "draft", "--visibility", "private", "--persona", "admin", "--body-file", "-")
	adminURL := server.base + "/p/" + artifact.ID
	if artifact.ID == "" || artifact.URL != "" || artifact.AdminURL != adminURL ||
		artifact.Validation.ID != artifact.ID || artifact.Validation.Version != 1 || artifact.Validation.Title != title {
		t.Fatalf("unexpected hosted draft: %+v", artifact)
	}
	cli(&artifact, "", "artifact", "get", "--id", artifact.ID)
	if artifact.BodyMarkdown != body || artifact.Version != 1 {
		t.Fatalf("unexpected hosted artifact: %+v", artifact)
	}
	cli(&artifact, "", "artifact", "update", "--id", artifact.ID, "--expected-version", "1", "--summary", "Updated from the CLI")
	if artifact.Validation.SourceState != "metadata_only" || artifact.Validation.Version != 2 {
		t.Fatalf("unexpected hosted update receipt: %+v", artifact)
	}
	var library struct{ Items []agentArtifact }
	cli(&library, "", "artifact", "list", "--format", "slides")
	if len(library.Items) != 0 {
		t.Fatalf("format filter returned Markdown artifacts: %+v", library)
	}
	cli(&library, "", "artifact", "list", "--format", "markdown", "--status", "draft", "--visibility", "private")
	if len(library.Items) != 1 || library.Items[0].ID != artifact.ID || library.Items[0].Version != 2 {
		t.Fatalf("unexpected hosted library: %+v", library)
	}
	cli(&artifact, "", "artifact", "update", "--id", artifact.ID, "--expected-version", "2", "--status", "published")
	if artifact.URL != server.base+"/p/hosted-cli-runbook--"+artifact.ID || artifact.AdminURL != adminURL {
		t.Fatalf("unexpected published artifact links: %+v", artifact)
	}

	const txtCap = 25 << 20
	input := filepath.Join(home, "border.txt")
	f, err := os.Create(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(txtCap + 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	tooBig := command("", "artifact", "check", "--format", "txt", "--file", input)
	if out, err := tooBig.CombinedOutput(); err == nil || !bytes.Contains(out, []byte("26214400-byte TXT limit")) {
		t.Fatalf("one byte above the TXT cap: %v %s", err, out)
	}
	const partSize = 256 << 10
	prefix := "\ufeff" + strings.Repeat("x", partSize-4) + "\u00e9\r\n"
	const last = "final"
	repeated := txtCap - len(prefix) - len(last)
	txt := prefix + strings.Repeat("text\r", repeated/5) + strings.Repeat(" ", repeated%5) + last
	if err := os.WriteFile(input, []byte(txt), 0o600); err != nil {
		t.Fatal(err)
	}
	var savedTXT txtArtifact
	cli(&savedTXT, "", "artifact", "create", "--format", "txt", "--persona", "admin", "--visibility", "link", "--file", input)
	savedTXT.requireReceipt(t, txt)
	if savedTXT.ID == "" || savedTXT.Version != 1 || savedTXT.Title != "border.txt" {
		t.Fatalf("unexpected hosted TXT commit %+v", savedTXT)
	}
	download := filepath.Join(home, "result.txt")
	var downloaded txtArtifact
	cli(&downloaded, "", "artifact", "get", "--id", savedTXT.ID, "--output", download)
	if downloaded.File.Name != "border.txt" || downloaded.File.ByteCount != len(txt) {
		t.Fatalf("hosted download returned unexpected metadata %+v", downloaded)
	}
	requireTXTDownload(t, download, txt)

	// Expire the saved access token without waiting for the server clock.
	// Two processes racing through this refresh must both stay signed in.
	file, previous := expireHostedCLIState(t, cfg)
	first, second := command("", "persona", "list"), command("", "persona", "list")
	for _, cmd := range []*exec.Cmd{first, second} {
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
	}
	for _, cmd := range []*exec.Cmd{first, second} {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("CLI after parallel refresh: %v", err)
		}
	}
	_, rotated := hostedCLIToken(t, file)
	if rotated.Access == previous.Access || rotated.Refresh == previous.Refresh {
		t.Fatal("hosted credentials did not rotate")
	}
	cli(nil, "", "auth", "logout")
	wantLogin()
	req, err := http.NewRequest(http.MethodPost, server.base+"/mcp", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+rotated.Access)
	do(t, browser(t), req).wantStatus(t, "logged-out OAuth connection", http.StatusUnauthorized)
	if _, err := os.Stat(filepath.Join(home, "data")); !os.IsNotExist(err) {
		t.Fatalf("hosted CLI touched local service data: %v", err)
	}
}

func approveHostedCLI(t *testing.T, login *exec.Cmd, server *process, admin *http.Client) {
	t.Helper()
	pipe, err := login.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := login.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if login.ProcessState == nil {
			_ = login.Process.Kill()
			_ = login.Wait()
		}
	})
	lines := bufio.NewScanner(pipe)
	var authURL string
	for lines.Scan() {
		if strings.HasPrefix(lines.Text(), server.base+"/oauth/authorize?") {
			authURL = lines.Text()
			break
		}
	}
	if authURL == "" {
		t.Fatalf("CLI did not print an OAuth URL: %s (%v)", lines.Text(), lines.Err())
	}
	consent := expect(t, admin, authURL, http.StatusOK)
	form := url.Values{"decision": {"allow"}}
	for _, name := range []string{"request", "nonce", "team"} {
		match := regexp.MustCompile(`name="` + name + `" value="([^"]+)"`).FindStringSubmatch(consent)
		if match == nil {
			t.Fatalf("missing %s in OAuth consent", name)
		}
		form.Set(name, html.UnescapeString(match[1]))
	}
	redirect := post(t, admin, server.base+"/oauth/authorize", form)
	if redirect.status != http.StatusSeeOther && redirect.status != http.StatusFound {
		t.Fatalf("CLI OAuth consent: HTTP %d", redirect.status)
	}
	callback, err := url.Parse(redirect.location)
	if err != nil {
		t.Fatal(err)
	}
	invalid := *callback
	q := invalid.Query()
	q.Set("state", "wrong")
	invalid.RawQuery = q.Encode()
	expect(t, admin, invalid.String(), http.StatusBadRequest)
	expect(t, admin, callback.String(), http.StatusOK)
	var stderr bytes.Buffer
	for lines.Scan() {
		fmt.Fprintln(&stderr, lines.Text())
	}
	if err := login.Wait(); err != nil {
		t.Fatalf("hosted CLI login: %v %s", err, &stderr)
	}
}

type hostedCLICredentials struct {
	Access  string    `json:"access_token"`
	Refresh string    `json:"refresh_token"`
	Expiry  time.Time `json:"expiry"`
}

func hostedCLIToken(t *testing.T, file string) (map[string]json.RawMessage, hostedCLICredentials) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]json.RawMessage
	var token hostedCLICredentials
	if json.Unmarshal(data, &record) != nil || json.Unmarshal(record["token"], &token) != nil || token.Access == "" || token.Refresh == "" {
		t.Fatal("could not read hosted CLI credentials")
	}
	return record, token
}

func expireHostedCLIState(t *testing.T, cfg string) (string, hostedCLICredentials) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(cfg, "arto", "hosted", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one hosted session file: %v %v", files, err)
	}
	file := files[0]
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("hosted session file must be private: %v", err)
	}
	record, previous := hostedCLIToken(t, file)
	var token map[string]json.RawMessage
	if err := json.Unmarshal(record["token"], &token); err != nil {
		t.Fatal("could not read token expiry")
	}
	token["expiry"] = json.RawMessage(`"2000-01-01T00:00:00Z"`)
	record["token"], err = json.Marshal(token)
	if err != nil {
		t.Fatal("could not expire token")
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal("could not encode expired credentials")
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return file, previous
}
