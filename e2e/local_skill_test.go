package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLocalSkillExamples(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		t.Skip("isolated foreground Unix service requires a regular Linux user")
	}
	home := t.TempDir()
	runDir, err := os.MkdirTemp("", "arto-skill-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(runDir) })
	env := []string{"HOME=" + home, "XDG_RUNTIME_DIR=" + runDir, "PATH=" + home}
	if err := os.Symlink(webBinary, filepath.Join(home, "arto")); err != nil {
		t.Fatal(err)
	}
	// The skill users install with the skills CLI (npx skills add).
	content, err := os.ReadFile(filepath.Join("..", "skills", "arto", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	skill := string(content)

	setup := exec.CommandContext(t.Context(), webBinary, "setup", "agents")
	setup.Env = env
	var stdout, stderr bytes.Buffer
	setup.Stdout, setup.Stderr = &stdout, &stderr
	if err := setup.Run(); err != nil || !strings.HasPrefix(stdout.String(), "## Arto\n\nUse the `arto` skill ") ||
		!strings.Contains(stdout.String(), "`arto guide`") || strings.Contains(stdout.String(), "npx ") ||
		!strings.Contains(stderr.String(), "npx skills add flexdinesh/arto --skill arto -g") {
		t.Fatalf("setup agents: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	for _, command := range []string{
		"claude mcp add --scope user --transport stdio arto-local -- arto mcp",
		"codex mcp add arto-local -- arto mcp",
	} {
		if !strings.Contains(skill, "\n"+command+"\n") || !strings.Contains(stderr.String(), command) || strings.Contains(stdout.String(), command) {
			t.Errorf("want %q in the skill and setup stderr only", command)
		}
	}
	for _, path := range []string{
		filepath.Join(home, ".claude"), filepath.Join(home, ".agents"), filepath.Join(home, ".claude.json"),
		filepath.Join(home, ".mcp.json"), filepath.Join(home, ".codex"), filepath.Join(home, ".config"),
		filepath.Join(home, ".local"), filepath.Join(runDir, "arto"),
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("setup agents touched %s: %v", path, err)
		}
	}

	startLocalProcess(t, env)
	client := &http.Client{
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(runDir, "arto", "arto.sock"))
		}},
		Timeout: 2 * time.Second,
	}
	t.Cleanup(client.CloseIdleConnections)
	waitLocalReady(t, client)
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var diagram bytes.Buffer
	if err := png.Encode(&diagram, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	write("diagram.png", diagram.String())
	write("runbook.md", "# Deploy runbook\n\n## Verify\n\nCheck all regions.")
	write("flow.mmd", "flowchart LR\n  A[Order] --> B[Ship]")
	write("slides.md", "## First\n\nHello\n\n---\n\n## Second\n\nGoodbye")
	write("readme.md", "Explanation of dashboard")
	write("dashboard.html", "<!doctype html><html><head><title>Dashboard</title></head><body><main>Hello</main></body></html>")
	write("design.html", `<!doctype html><html><head><title>Settings</title></head><body><main data-screen="Profile">Hello</main></body></html>`)
	write("notes-v2.md", "## Updated rollout")
	write("handover.txt", "Verify the backup.\r\n")
	const revised = "\uFEFFVerify the backup.\r\nRestore to a rehearsal directory.\r"
	write("revised.txt", revised)
	write("worker.log", "[09:10:11] [WARN] Retry scheduled\r\n")
	write("result.json", "{\"batch\":9007199254740993}\r\n")
	write("report.csv", "SKU,Count\r\n001,2\r\n")

	// Read the same pages the desktop opens directly through its service.
	fileExamples := map[string]string{
		"txt": "handover.txt", "log": "worker.log", "json": "result.json", "csv": "report.csv", "image": "diagram.png",
	}
	verifyReader := func(artifact agentArtifact, name string) {
		t.Helper()
		original := "/_/files/" + artifact.ID + "/" + strconv.Itoa(artifact.Version) + "/original"
		for _, suffix := range []string{"", "?focus=1"} {
			reactDocument(t, client, localOrigin+"/p/"+artifact.ID+suffix)
		}
		var page struct {
			DownloadURL string
			File        *struct{ Format, Name string }
			Image       *struct{ Name, Alt string }
		}
		readAPI(t, client, localOrigin+api+"/artifacts/"+artifact.ID, &page)
		reads := page.File != nil && page.File.Format == artifact.Format && page.File.Name == name
		if artifact.Format == "image" {
			reads = page.Image != nil && page.Image.Name == name && page.Image.Alt == "Service topology"
		}
		if !reads || page.DownloadURL != original {
			t.Fatalf("%s lacks its reader or original link", artifact.Format)
		}
		want, err := os.ReadFile(filepath.Join(home, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := expect(t, client, localOrigin+original, http.StatusOK); got != string(want) {
			t.Fatalf("%s download differs from the source", artifact.Format)
		}
	}

	run := func(line string) ([]byte, error) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-ec", line)
		cmd.Env, cmd.Dir = env, home
		return cmd.CombinedOutput()
	}
	decode := func(out []byte, dst any) {
		t.Helper()
		if err := json.Unmarshal(out, dst); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, out)
		}
	}
	var page, txt agentArtifact
	checkedTitles := make(map[string]string)
	var creates []string
	var update string
	var ran int
	for line := range strings.SplitSeq(skill, "\n") {
		if !strings.HasPrefix(line, "arto ") {
			continue
		}
		ran++
		out, err := run(line)
		if err != nil {
			t.Fatalf("skill example %q: %v\n%s", line, err, out)
		}
		switch {
		case line == "arto guide":
			if !strings.Contains(string(out), "this machine") {
				t.Fatalf("wrong guide: %s", out)
			}
		case strings.HasPrefix(line, "arto persona list "):
			var result struct{ Personas []struct{ Handle string } }
			decode(out, &result)
			if len(result.Personas) != 1 || result.Personas[0].Handle != "personal" {
				t.Fatalf("wrong personas: %s", out)
			}
		case strings.HasPrefix(line, "arto image upload "):
			var result struct{ Markdown string }
			decode(out, &result)
			if !strings.Contains(result.Markdown, "/media/") {
				t.Fatalf("wrong upload: %s", out)
			}
			write("notes.md", "## Release rollout\n\n"+result.Markdown)
		case strings.HasPrefix(line, "arto artifact check "):
			var result struct {
				Valid bool
				Title string
			}
			decode(out, &result)
			if !result.Valid {
				t.Fatalf("wrong check result: %s", out)
			}
			_, formatArgs, _ := strings.Cut(line, "--format ")
			format, _, _ := strings.Cut(formatArgs, " ")
			want := "Deploy runbook"
			if example, ok := fileExamples[format]; ok {
				want = example
			}
			if result.Title != want {
				t.Fatalf("%s check title = %q, want %q", format, result.Title, want)
			}
			checkedTitles[format] = result.Title
		case strings.HasPrefix(line, "arto artifact create "):
			var created agentArtifact
			decode(out, &created)
			if created.ID == "" || created.URL != "arto://artifact/"+created.ID || created.Status != "draft" {
				t.Fatalf("wrong artifact result: %s", out)
			}
			creates = append(creates, created.Format)
			if title, checked := checkedTitles[created.Format]; checked && created.Title != title {
				t.Fatalf("%s write differs from check: %s", created.Format, out)
			}
			if example, ok := fileExamples[created.Format]; ok {
				verifyReader(created, example)
			}
			if created.Format == "page" {
				page = created
				env = append(env, "artifact_id="+page.ID)
			}
			if created.Format == "txt" {
				txt = created
				env = append(env, "txt_id="+txt.ID, "txt_version="+strconv.Itoa(txt.Version))
			}
		case strings.HasPrefix(line, "arto artifact list "):
			var result struct{ Items []agentArtifact }
			decode(out, &result)
			if len(result.Items) != 1 || result.Items[0].ID != page.ID {
				t.Fatalf("wrong search result: %s", out)
			}
		case strings.HasPrefix(line, "arto artifact get "):
			var result agentArtifact
			decode(out, &result)
			if strings.Contains(line, "--output") {
				saved, err := os.ReadFile(filepath.Join(home, "saved-original.txt"))
				if err != nil || string(saved) != revised || result.ID != txt.ID ||
					result.Title != checkedTitles["txt"] || result.Version != txt.Version+1 || result.BodyMarkdown != "" {
					t.Fatalf("wrong TXT retrieval: %s, file error %v", out, err)
				}
				continue
			}
			if result.ID != page.ID || !strings.Contains(result.BodyMarkdown, "/media/") {
				t.Fatalf("wrong source: %s", out)
			}
			env = append(env, "version="+strconv.Itoa(result.Version))
		case strings.HasPrefix(line, "arto artifact update "):
			var result agentArtifact
			decode(out, &result)
			if strings.Contains(line, "--file ") {
				if result.ID != txt.ID || result.Version != txt.Version+1 || result.Title != checkedTitles["txt"] {
					t.Fatalf("wrong TXT replacement: %s", out)
				}
				continue
			}
			update = line
			if result.ID != page.ID || result.Version != page.Version+1 {
				t.Fatalf("wrong update result: %s", out)
			}
		case strings.HasPrefix(line, "arto artifact archive "), strings.HasPrefix(line, "arto artifact unarchive "):
			var result struct {
				agentArtifact
				ArchivedAt string `json:"archived_at"`
			}
			decode(out, &result)
			if result.ID != page.ID || (result.ArchivedAt != "") != strings.HasPrefix(line, "arto artifact archive ") {
				t.Fatalf("wrong archive result: %s", out)
			}
		default:
			t.Fatalf("unvalidated CLI example %q", line)
		}
	}
	if ran != 28 || !slices.Equal(creates, []string{"page", "markdown", "mermaid", "slides", "html", "design", "txt", "log", "json", "csv", "image"}) || update == "" {
		t.Fatalf("missing skill examples: %d commands, formats %v, update %q", ran, creates, update)
	}
	if out, err := run(update); err == nil || !strings.Contains(string(out), "version conflict") {
		t.Fatalf("stale version example should fail: %v\n%s", err, out)
	}
}
