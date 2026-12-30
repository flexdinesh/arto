package localinstall

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/releaseartifact"
)

const releaseURL = "https://github.com/flexdinesh/arto/releases"

var releaseHTTP = &http.Client{
	Timeout: 2 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return errors.New("invalid release redirect")
		}
		return nil
	},
}

func (i Installer) Update(ctx context.Context, opts Options) error {
	if err := i.locked(func(s *state) error {
		if err := i.recover(ctx, s); err != nil {
			return err
		}
		if s.Current == nil {
			return errors.New("use scripts/install.sh to install Arto before updating")
		}
		return nil
	}); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "arto-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	assets := opts.From
	if assets == "" {
		if i.Build.Identity != "arto" {
			return errors.New("updating Arto Dev requires --from with an Arto Dev release directory")
		}
		assets = filepath.Join(work, "assets")
		if err := os.Mkdir(assets, 0o700); err != nil {
			return err
		}
		if opts.Version == "" {
			opts.Version, err = latestVersion(ctx)
			if err != nil {
				return err
			}
		}
		archive, err := releaseartifact.StableArchiveName(opts.Version, "cli", runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return err
		}
		for _, name := range []string{releaseartifact.ManifestName, releaseartifact.ChecksumName} {
			if err := fetchAsset(ctx, assets, opts.Version, name, 64<<10); err != nil {
				return err
			}
		}
		if err := fetchAsset(ctx, assets, opts.Version, archive, releaseartifact.ArchiveLimit); err != nil {
			return err
		}
		opts.Download = true
	}
	m, err := releaseartifact.Load(assets)
	if err != nil {
		return fmt.Errorf("verify release: %w", err)
	}
	if m.Identity != i.Build.Identity || opts.Version != "" && m.Version != opts.Version {
		return errors.New("release identity or version does not match this update")
	}
	a, err := m.Select("cli", runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	bin := filepath.Join(work, "bootstrap")
	if err := os.Mkdir(bin, 0o700); err != nil {
		return err
	}
	if err := m.Stage(assets, a, bin); err != nil {
		return fmt.Errorf("verify update archive: %w", err)
	}
	args := []string{"install", "--from", assets, "--update"}
	if opts.Download {
		args = append(args, "--version", m.Version, "--download")
	}
	// The target release owns activation and uses its own migration set.
	// An interrupt of the caller must leave the target's journal recoverable.
	cmd := exec.CommandContext(ctx, filepath.Join(bin, filepath.FromSlash(a.CLI.Path)), args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = localservice.DefaultWait
	cmd.Stdout, cmd.Stderr = i.Out, i.Err
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("activate Arto %s: %w", m.Version, err)
	}
	return nil
}

func verifyBootstrap(a releaseartifact.Artifact) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	f, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != a.CLI.SHA256 {
		return errors.New("bootstrap CLI SHA-256 differs from the release manifest")
	}
	return nil
}

func latestVersion(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, releaseURL+"/latest", nil)
	if err != nil {
		return "", err
	}
	res, err := releaseHTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("find latest stable release: %w", err)
	}
	defer res.Body.Close()
	version, found := strings.CutPrefix(res.Request.URL.String(), releaseURL+"/tag/v")
	if res.StatusCode != http.StatusOK || !found || !releaseartifact.ValidStableVersion(version) {
		return "", fmt.Errorf("could not find a stable Arto release (%s)", res.Status)
	}
	return version, nil
}

func fetchAsset(ctx context.Context, dest, version, name string, limit int64) error {
	if !releaseartifact.ValidStableVersion(version) || filepath.Base(name) != name {
		return errors.New("invalid Arto release asset")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseURL+"/download/v"+version+"/"+name, nil)
	if err != nil {
		return err
	}
	res, err := releaseHTTP.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > limit {
		return fmt.Errorf("download %s: response %s or exceeds size limit", name, res.Status)
	}
	path := filepath.Join(dest, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(res.Body, limit+1))
	err = errors.Join(err, f.Close())
	if n > limit {
		err = errors.Join(err, errors.New("release file exceeds size limit"))
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
