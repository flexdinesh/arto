package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/releaseartifact"
)

var stylesheet = regexp.MustCompile(`/static/css/app\.css\?v=[0-9a-f]{12}`)

func smokeDir() (string, error) {
	base := "/tmp"
	if runtime.GOOS == "darwin" {
		base = "/private/tmp"
	}
	return os.MkdirTemp(base, "arto-smoke-")
}

func smokeCommand(ctx context.Context, home, executable string, args ...string) (*exec.Cmd, error) {
	program := executable
	if runtime.GOOS == "linux" {
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		program, args = self, append([]string{"offline-exec", executable}, args...)
	}
	cmd := exec.CommandContext(ctx, program, args...)
	// Use a credential-free profile and no display, proxies, session bus or
	// operator overrides. All service paths are controlled by the caller.
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LANG=C",
		"XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_RUNTIME_DIR=" + filepath.Join(home, "runtime")}
	return cmd, nil
}

func runSmoke(scratch string, a releaseartifact.Artifact, m releaseartifact.Manifest) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	home := filepath.Join(scratch, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	root := filepath.Join(scratch, a.Kind)
	cli := filepath.Join(root, a.CLI.Path)
	expected := localservice.Build{Identity: m.Identity, Version: m.Version, Commit: m.Commit, Protocol: m.Protocol}
	if a.Shell != nil {
		var result struct {
			AppID, Name, Scheme, Resources, CLI string
			Desktop, CLIBuild                   localservice.Build
		}
		shell := filepath.Join(root, a.Shell.Path)
		if err := smokeJSON(ctx, home, &result, shell, "--self-check"); err != nil {
			return err
		}
		resources := filepath.Dir(filepath.Dir(cli))
		if result.AppID != m.Desktop.AppID || result.Name != m.Desktop.Name || result.Scheme != m.Identity ||
			result.Resources != resources || result.CLI != cli || result.Desktop != expected || result.CLIBuild != expected {
			return fmt.Errorf("shell self-check does not match the manifest or bundle layout")
		}
		fmt.Printf("self-check %s passed without a display\n", a.Name)
		return nil
	}
	var version localservice.Build
	if err := smokeJSON(ctx, home, &version, cli, "version", "--json"); err != nil {
		return err
	}
	if version != expected {
		return fmt.Errorf("headless version does not match manifest: %+v", version)
	}
	if err := smokeService(ctx, scratch, home, cli, expected); err != nil {
		return err
	}
	isolation := "no display; IP networking not restricted by this verifier"
	if runtime.GOOS == "linux" {
		isolation = "no display; kernel denies non-Unix sockets"
	}
	fmt.Printf("headless SQLite, readiness, library and embedded CSS passed (%s)\n", isolation)
	return nil
}

func smokeJSON(ctx context.Context, home string, dst any, executable string, args ...string) error {
	cmd, err := smokeCommand(ctx, home, executable, args...)
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%s %v: %w\n%s", filepath.Base(executable), args, err, stderr.String())
	}
	return json.Unmarshal(data, dst)
}

func smokeService(ctx context.Context, scratch, home, cli string, want localservice.Build) (err error) {
	paths := localservice.Paths{DataDir: filepath.Join(scratch, "data"), RuntimeDir: filepath.Join(scratch, "run")}
	serviceCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd, err := smokeCommand(serviceCtx, home, cli, "service", "run", "--managed", "--data-dir", paths.DataDir, "--runtime-dir", paths.RuntimeDir)
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		cancel()
		if done != nil {
			if waitErr := <-done; err == nil && waitErr != nil && !errors.Is(waitErr, context.Canceled) {
				err = waitErr
			}
		}
		if err != nil {
			err = fmt.Errorf("%w\n%s", err, stderr.String())
		}
	}()

	client := localservice.HTTPClient(paths)
	defer client.CloseIdleConnections()
	client.Timeout = time.Second
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		body, _, probeErr := smokeGET(ctx, client, "/__arto/ready")
		if probeErr == nil {
			var ready localservice.Instance
			if err := json.Unmarshal(body, &ready); err != nil || ready.Build != want ||
				ready.DataDir != paths.DataDir || !ready.Managed || ready.PID != cmd.Process.Pid || ready.ID == "" {
				return fmt.Errorf("private service readiness does not match the unpacked build")
			}
			break
		}
		select {
		case serviceErr := <-done:
			done = nil
			return fmt.Errorf("private service exited before readiness: %v", serviceErr)
		case <-ctx.Done():
			return fmt.Errorf("private service did not become ready: %w", probeErr)
		case <-ticker.C:
		}
	}
	if db, err := os.Stat(filepath.Join(paths.DataDir, "arto.db")); err != nil || !db.Mode().IsRegular() || db.Size() == 0 {
		return fmt.Errorf("private service did not create its SQLite database")
	}
	html, contentType, err := smokeGET(ctx, client, "/")
	if err != nil {
		return err
	}
	cssPath := stylesheet.Find(html)
	if !strings.HasPrefix(contentType, "text/html") || !bytes.Contains(html, []byte("app-shell")) || cssPath == nil {
		return fmt.Errorf("library HTML did not include the embedded UI")
	}
	css, contentType, err := smokeGET(ctx, client, string(cssPath))
	if err != nil {
		return err
	}
	if !strings.HasPrefix(contentType, "text/css") || !bytes.Contains(css, []byte(".app-shell")) {
		return fmt.Errorf("fingerprinted stylesheet did not serve compiled CSS")
	}
	return nil
}

func smokeGET(ctx context.Context, client *http.Client, route string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, localservice.Origin+route, nil)
	if err != nil {
		return nil, "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s returned %s", route, res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	return body, res.Header.Get("Content-Type"), err
}
