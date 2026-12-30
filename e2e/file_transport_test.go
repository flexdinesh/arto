package e2e

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fileTransport struct {
	home, base, persona string
	browser             *http.Client
	connect             func() *mcp.ClientSession
	cli                 func(any, string, ...string) string
	failCLI             func(string, string, ...string)
}

func eachFileTransport(t *testing.T, test func(*testing.T, fileTransport)) {
	for _, mode := range []string{"local", "hosted"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			test(t, openFileTransport(t, mode == "local"))
		})
	}
}

func openFileTransport(t *testing.T, local bool) fileTransport {
	if local && (runtime.GOOS != "linux" || os.Geteuid() == 0) {
		t.Skip("isolated Unix service requires a regular Linux user")
	}
	home := t.TempDir()
	env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config")}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	t.Cleanup(cancel)
	var base, persona string
	var browserClient *http.Client
	var connect func() *mcp.ClientSession
	var urlFlag []string
	command := func(input string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, webBinary, append(args, urlFlag...)...)
		cmd.Env = env
		cmd.Stdin = strings.NewReader(input)
		return cmd
	}
	if local {
		runDir, err := os.MkdirTemp("", "arto-file-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(runDir) })
		env = append(env, "XDG_RUNTIME_DIR="+runDir)
		startLocalProcess(t, env)
		browserClient = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(runDir, "arto", "arto.sock"))
		}}, Timeout: 5 * time.Second}
		t.Cleanup(browserClient.CloseIdleConnections)
		waitLocalReady(t, browserClient)
		base, persona = localOrigin, "personal"
		connect = func() *mcp.ClientSession {
			client := mcp.NewClient(&mcp.Implementation{Name: "file-artifact-e2e", Version: "v0"}, nil)
			cmd := exec.CommandContext(ctx, webBinary, "mcp")
			cmd.Env = env
			session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
			if err != nil {
				t.Fatal(err)
			}
			return session
		}
	} else {
		storage := newDeployedStorage(t, "sqlite", "filesystem")
		server := startWith(t, webBinary, storage.TOML, storage.Env, `mode = "deployed"`)
		browserClient = setupInstallation(t, server, "admin@example.com", "Admin", "correct horse battery", "Studio", "studio")
		base, persona = server.base, "admin"
		urlFlag = []string{"--url", base}
		approveHostedCLI(t, command("", "auth", "login"), server, browserClient)
		connect = func() *mcp.ClientSession {
			grant := issueDeployedOAuth(t, server, server, browserClient, "admin@example.com")
			return connectDeployedMCP(t, server, grant.Access)
		}
	}
	cli := func(dst any, input string, args ...string) string {
		t.Helper()
		out, err := command(input, append([]string{"artifact"}, args...)...).CombinedOutput()
		if err != nil || json.Unmarshal(out, dst) != nil {
			t.Fatalf("artifact %v: %v %s", args, err, out)
		}
		return string(out)
	}
	failCLI := func(want, input string, extra ...string) {
		t.Helper()
		out, err := command(input, append([]string{"artifact"}, extra...)...).CombinedOutput()
		if err == nil || !strings.Contains(string(out), want) {
			t.Fatalf("artifact command: expected %q, got %v %s", want, err, out)
		}
	}

	return fileTransport{home: home, base: base, persona: persona, browser: browserClient,
		connect: connect, cli: cli, failCLI: failCLI}
}
