package localinstall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/localservice"
)

const (
	desktopToolTimeout     = 20 * time.Second
	macCodeSign            = "/usr/bin/codesign"
	macLaunchServices      = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	developerIDRequirement = "=anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists"
)

type desktopApp struct {
	name, id, scheme, shell string
}

// NotificationDesktop identifies the desktop from the installer journal.
// An unpacked binary or a headless installation has no notification target.
type NotificationDesktop struct {
	Name, AppID, Executable, Launcher string
}

func InstalledNotificationDesktop(build localservice.Build, paths localservice.Paths) (NotificationDesktop, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return NotificationDesktop{}, err
	}
	desktop, err := desktopAppFor(build.Identity)
	if err != nil {
		return NotificationDesktop{}, err
	}
	s, err := readState(localservice.InstallRoot(home, build.Identity))
	if err != nil {
		return NotificationDesktop{}, err
	}
	r := s.Current
	// An update starts the new service before finalizing the journal.
	if s.Pending != nil && s.Pending.Next != nil && s.Pending.Next.Build == build {
		r = s.Pending.Next
	}
	if r == nil || !r.Desktop || r.Build != build || r.Paths.DataDir != paths.DataDir || r.Paths.RuntimeDir != paths.RuntimeDir {
		return NotificationDesktop{}, nil
	}
	app := localservice.DesktopAppPath(home, build.Identity)
	executable := filepath.Join(app, desktop.shell)
	if runtime.GOOS == "darwin" {
		executable = filepath.Join(app, "Contents", "MacOS", desktop.shell)
	}
	if err := installDir(filepath.Dir(executable), false); err != nil {
		return NotificationDesktop{}, err
	}
	info, err := os.Lstat(executable)
	if err != nil {
		return NotificationDesktop{}, err
	}
	if !info.Mode().IsRegular() || fileOwner(info) != os.Geteuid() || info.Mode().Perm()&0o100 == 0 || info.Mode().Perm()&0o022 != 0 {
		return NotificationDesktop{}, fmt.Errorf("unsafe installed desktop executable %s", executable)
	}
	if runtime.GOOS == "linux" {
		reg, err := newDesktopRegistration(home, build.Identity, app)
		if err != nil {
			return NotificationDesktop{}, err
		}
		if !filepath.IsAbs(r.Launcher) || filepath.Clean(r.Launcher) != r.Launcher || filepath.Base(r.Launcher) != desktop.id {
			return NotificationDesktop{}, errors.New("invalid installed desktop launcher path")
		}
		reg.LauncherPath = r.Launcher
		if err := installDir(filepath.Dir(reg.LauncherPath), false); err != nil {
			return NotificationDesktop{}, err
		}
		if _, matches, err := reg.launcherState(); err != nil || !matches {
			return NotificationDesktop{}, errors.Join(errors.New("installed desktop launcher unavailable"), err)
		}
	}
	return NotificationDesktop{Name: desktop.name, AppID: desktop.id, Executable: executable, Launcher: r.Launcher}, nil
}

func desktopAppFor(identity string) (desktopApp, error) {
	var name string
	switch identity {
	case "arto":
		name = "Arto"
	case "arto-dev":
		name = "Arto Dev"
	default:
		return desktopApp{}, fmt.Errorf("unknown desktop identity %q", identity)
	}
	return desktopApp{name: name, id: "io.github.flexdinesh." + identity + ".desktop", scheme: identity, shell: identity + "-desktop"}, nil
}

func prepareDesktop(ctx context.Context, app string, build localservice.Build) error {
	desktop, err := desktopAppFor(build.Identity)
	if err != nil {
		return err
	}
	// MyGo resolves resource paths through the real executable location.
	app, err = filepath.EvalSymlinks(app)
	if err != nil {
		return err
	}
	resources, shell := app, filepath.Join(app, desktop.shell)
	switch runtime.GOOS {
	case "linux":
		if err := checkLinuxDesktopLibraries(ctx); err != nil {
			return err
		}
	case "darwin":
		resources = filepath.Join(app, "Contents", "Resources")
		shell = filepath.Join(app, "Contents", "MacOS", desktop.shell)
	default:
		return fmt.Errorf("desktop installation is unsupported on %s", runtime.GOOS)
	}
	cli := filepath.Join(resources, "bin", build.Identity)
	if runtime.GOOS == "darwin" {
		if err := checkMacBundle(ctx, app, desktop, cli); err != nil {
			return err
		}
	}

	// The check exits before starting MyGo or the service. Give it no
	// display/session variables, loader overrides or user credentials.
	return checkStagedDesktop(ctx, shell, resources, cli, desktop, build)
}

func checkStagedDesktop(ctx context.Context, shell, resources, cli string, app desktopApp, build localservice.Build) error {
	ctx, cancel := context.WithTimeout(ctx, desktopToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "--self-check")
	cmd.WaitDelay = time.Second
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "HOME=" + resources}
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) != 0 {
			return fmt.Errorf("desktop self-check: %w: %s", err, bytes.TrimSpace(exit.Stderr))
		}
		return fmt.Errorf("desktop self-check: %w", err)
	}
	var got struct {
		AppID, Name, Scheme, Resources, CLI string
		Desktop, CLIBuild                   localservice.Build
	}
	if err := json.Unmarshal(out, &got); err != nil {
		return fmt.Errorf("decode desktop self-check: %w", err)
	}
	if got.AppID != app.id || got.Name != app.name || got.Scheme != app.scheme ||
		got.Resources != resources || got.CLI != cli || got.Desktop != build || got.CLIBuild != build {
		return errors.New("desktop self-check does not match the expected build or app layout")
	}
	return nil
}

func checkLinuxDesktopLibraries(ctx context.Context) error {
	for _, tool := range []string{"/sbin/ldconfig", "/usr/sbin/ldconfig", "/usr/bin/ldconfig"} {
		if _, err := os.Stat(tool); err != nil {
			continue
		}
		out, err := desktopTool(ctx, tool, "-p")
		if err != nil {
			return err
		}
		for _, lib := range []string{"libgtk-3.so.0", "libwebkit2gtk-4.1.so.0"} {
			if !nativeSharedLibrary(out, lib) {
				return fmt.Errorf("desktop on Linux requires GTK 3 and WebKitGTK 4.1, and %s is missing for %s", lib, runtime.GOARCH)
			}
		}
		return nil
	}
	return errors.New("desktop on Linux requires glibc, GTK 3 and WebKitGTK 4.1, and ldconfig is missing")
}

func nativeSharedLibrary(cache []byte, name string) bool {
	machine := elf.EM_X86_64
	if runtime.GOARCH == "arm64" {
		machine = elf.EM_AARCH64
	}
	for line := range strings.Lines(string(cache)) {
		soname, path, ok := strings.Cut(strings.TrimSpace(line), " => ")
		if !ok || !strings.HasPrefix(soname, name+" ") || !filepath.IsAbs(path) {
			continue
		}
		lib, err := elf.Open(path)
		if err != nil {
			continue
		}
		match := lib.Type == elf.ET_DYN && lib.Class == elf.ELFCLASS64 && lib.Machine == machine
		_ = lib.Close()
		if match {
			return true
		}
	}
	return false
}

func checkMacBundle(ctx context.Context, app string, desktop desktopApp, cli string) error {
	out, err := desktopTool(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", filepath.Join(app, "Contents", "Info.plist"))
	if err != nil {
		return err
	}
	var plist struct {
		CFBundleIdentifier, CFBundleExecutable string
		CFBundleURLTypes                       []struct{ CFBundleURLSchemes []string }
	}
	if err := json.Unmarshal(out, &plist); err != nil {
		return fmt.Errorf("decode macOS bundle metadata: %w", err)
	}
	if plist.CFBundleIdentifier != desktop.id || plist.CFBundleExecutable != desktop.shell ||
		len(plist.CFBundleURLTypes) != 1 || len(plist.CFBundleURLTypes[0].CFBundleURLSchemes) != 1 ||
		plist.CFBundleURLTypes[0].CFBundleURLSchemes[0] != desktop.scheme {
		return errors.New("macOS bundle identifier, executable or URL scheme does not match the expected desktop")
	}

	before, err := desktopFileDigest(cli)
	if err != nil {
		return err
	}
	if err := signMacBundle(ctx, app); err != nil {
		return err
	}
	after, err := desktopFileDigest(cli)
	if err != nil {
		return err
	}
	if before != after {
		return errors.New("macOS bundle signing changed the bundled CLI")
	}
	return nil
}

func desktopFileDigest(path string) ([sha256.Size]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return [sha256.Size]byte{}, err
	}
	var digest [sha256.Size]byte
	h.Sum(digest[:0])
	return digest, nil
}

func signMacBundle(ctx context.Context, app string) error {
	_, sealErr := os.Lstat(filepath.Join(app, "Contents", "_CodeSignature"))
	if sealErr != nil && !errors.Is(sealErr, fs.ErrNotExist) {
		return sealErr
	}
	sealed := sealErr == nil
	sign, developerID := !sealed, false
	// codesign displays only the host's slice by default. Signing changes
	// both slices, so inspect both before deciding whether to sign.
	for _, arch := range []string{"x86_64", "arm64"} {
		out, displayErr := desktopTool(ctx, macCodeSign, "--display", "--verbose=4", "--architecture", arch, app)
		outer, identified, err := macBundleSignature(string(out), displayErr, sealed)
		if err != nil {
			return err
		}
		sign = sign && !outer
		developerID = developerID || identified
	}
	if sign {
		if _, err := desktopTool(ctx, macCodeSign, "--force", "--sign", "-", app); err != nil {
			return err
		}
	}
	verify := []string{"--verify", "--verbose=2", "--strict", "--all-architectures"}
	if developerID {
		verify = append(verify, "-R", developerIDRequirement)
	}
	_, err := desktopTool(ctx, macCodeSign, append(verify, app)...)
	return err
}

func macBundleSignature(display string, displayErr error, sealed bool) (outer, identified bool, err error) {
	if displayErr != nil {
		if !sealed && strings.HasSuffix(strings.TrimSpace(display), ": code object is not signed at all") {
			return false, false, nil
		}
		return false, false, displayErr
	}
	// On Apple Silicon the Go linker may sign the main executable even
	// though the outer bundle has no signature. Sign only the bundle.
	adhoc := strings.Contains("\n"+display+"\n", "\nSignature=adhoc\n")
	if !sealed && adhoc {
		for line := range strings.Lines(display) {
			if strings.HasPrefix(line, "CodeDirectory ") && strings.Contains(line, "linker-signed") {
				return false, false, nil
			}
		}
	}
	return true, !adhoc, nil
}

type desktopRegistration struct {
	// LauncherPath may be restored from the install record on a subsequent run.
	LauncherPath string
	app          string
	launcher     []byte
	legacy       []byte
}

func newDesktopRegistration(home, identity, app string) (desktopRegistration, error) {
	d, err := desktopAppFor(identity)
	if err != nil {
		return desktopRegistration{}, err
	}
	if !filepath.IsAbs(home) || !filepath.IsAbs(app) {
		return desktopRegistration{}, errors.New("desktop registration requires absolute home and app paths")
	}
	reg := desktopRegistration{app: app}
	switch runtime.GOOS {
	case "darwin":
		return reg, nil
	case "linux":
		dataHome := os.Getenv("XDG_DATA_HOME")
		if !filepath.IsAbs(dataHome) {
			dataHome = filepath.Join(home, ".local", "share")
		}
		// The release's app ID already includes the .desktop suffix.
		reg.LauncherPath = filepath.Join(dataHome, "applications", d.id)
		path := filepath.Join(app, d.shell)
		if !utf8.ValidString(path) || strings.ContainsRune(path, '=') ||
			strings.ContainsFunc(path, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) {
			return desktopRegistration{}, fmt.Errorf("path %q cannot be used in a desktop entry", path)
		}
		execLine := quoteDesktopExec(path)
		if strings.Contains(path, "%") {
			// GLib validates the first word as an executable before
			// expanding literal percent escapes.
			execLine = "/usr/bin/env -- " + execLine
		}
		// The icon ships beside the shell (releaseartifact IconPath). The
		// shell's window class is its executable name, so StartupWMClass
		// lets docks match its windows to this entry and icon.
		icon := filepath.Join(app, strings.TrimSuffix(d.id, ".desktop")+".png")
		reg.launcher = fmt.Appendf(nil, "[Desktop Entry]\nType=Application\nName=%s\nExec=%s %%u\nIcon=%s\nStartupWMClass=%s\nTerminal=false\nCategories=Office;\nMimeType=x-scheme-handler/%s;\n",
			d.name, execLine, desktopString(icon), d.shell, d.scheme)
		// Releases before desktop icons wrote this entry; it is still ours.
		reg.legacy = fmt.Appendf(nil, "[Desktop Entry]\nType=Application\nName=%s\nExec=%s %%u\nTerminal=false\nCategories=Office;\nMimeType=x-scheme-handler/%s;\n", d.name, execLine, d.scheme)
		return reg, nil
	default:
		return desktopRegistration{}, fmt.Errorf("desktop registration is unsupported on %s", runtime.GOOS)
	}
}

// desktopString applies the desktop entry string escapes to a validated
// absolute path (no newlines; it never starts with a space).
func desktopString(path string) string {
	return strings.NewReplacer(`\`, `\\`, "\t", `\t`).Replace(path)
}

func quoteDesktopExec(path string) string {
	path = strings.ReplaceAll(path, "%", "%%")
	if !strings.ContainsAny(path, " \t\"'\\><~|&;$*?#()`") {
		return path
	}
	// Apply both Exec quoting and the desktop entry string escape layer.
	replacer := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "$", `\\$`, "`", "\\\\`", "\t", `\t`)
	return `"` + replacer.Replace(path) + `"`
}

func (r desktopRegistration) Check() error {
	if r.LauncherPath == "" {
		return nil
	}
	if err := installDir(filepath.Dir(r.LauncherPath), false); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	info, matches, err := r.launcherState()
	if err == nil && info != nil && !matches {
		return r.launcherCollision()
	}
	return err
}

func (r desktopRegistration) Install(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.LauncherPath == "" {
		_, err := desktopTool(ctx, macLaunchServices, "-f", r.app)
		return err
	}
	dir := filepath.Dir(r.LauncherPath)
	if err := installDir(dir, true); err != nil {
		return err
	}
	info, match, err := r.launcherMatch()
	if err != nil {
		return err
	}
	if info != nil {
		switch match {
		case launcherForeign:
			return r.launcherCollision()
		case launcherLegacy:
			return r.upgradeLauncher(ctx, dir, info)
		}
		return refreshDesktopMIME(ctx, dir)
	}
	f, err := os.CreateTemp(dir, ".arto-launcher-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(r.launcher)
	err = errors.Join(writeErr, f.Chmod(0o644), f.Sync(), f.Close())
	if err != nil {
		return err
	}
	// Link publishes the complete launcher without replacing a concurrent
	// writer. A byte-for-byte match is already installed.
	if err := os.Link(f.Name(), r.LauncherPath); errors.Is(err, fs.ErrExist) {
		_, matches, err := r.launcherState()
		if err != nil {
			return err
		}
		if !matches {
			return r.launcherCollision()
		}
	} else if err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	return refreshDesktopMIME(ctx, dir)
}

// upgradeLauncher atomically replaces our previous-format launcher (info)
// with the current one, unless something else replaced it meanwhile.
func (r desktopRegistration) upgradeLauncher(ctx context.Context, dir string, info fs.FileInfo) error {
	f, err := os.CreateTemp(dir, ".arto-launcher-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(r.launcher)
	if err := errors.Join(writeErr, f.Chmod(0o644), f.Sync(), f.Close()); err != nil {
		return err
	}
	current, err := os.Lstat(r.LauncherPath)
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) {
		return r.launcherCollision()
	}
	if err := os.Rename(f.Name(), r.LauncherPath); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	return refreshDesktopMIME(ctx, dir)
}

func (r desktopRegistration) Remove(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.LauncherPath == "" {
		if _, err := os.Lstat(r.app); errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		_, err := desktopTool(ctx, macLaunchServices, "-u", r.app)
		return err
	}
	dir := filepath.Dir(r.LauncherPath)
	if err := installDir(dir, false); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	info, matches, err := r.launcherState()
	if err != nil || info != nil && !matches {
		return err
	}
	if matches {
		current, err := os.Lstat(r.LauncherPath)
		if err != nil {
			return err
		}
		if !os.SameFile(info, current) {
			return fmt.Errorf("desktop launcher %q was replaced", r.LauncherPath)
		}
		if err := os.Remove(r.LauncherPath); err != nil {
			return err
		}
		if err := syncDir(dir); err != nil {
			return err
		}
	}
	return refreshDesktopMIME(ctx, dir)
}

func (r desktopRegistration) launcherCollision() error {
	return fmt.Errorf("desktop launcher %q already exists with different contents or ownership", r.LauncherPath)
}

// launcherState reports whether the launcher exists and is ours: the
// current entry or the previous release's (before Icon and StartupWMClass).
func (r desktopRegistration) launcherState() (fs.FileInfo, bool, error) {
	info, m, err := r.launcherMatch()
	return info, m != launcherForeign, err
}

type launcherMatch int

const (
	launcherForeign launcherMatch = iota
	launcherLegacy
	launcherCurrent
)

func (r desktopRegistration) launcherMatch() (fs.FileInfo, launcherMatch, error) {
	info, err := os.Lstat(r.LauncherPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, launcherForeign, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return info, launcherForeign, err
	}
	f, err := os.OpenFile(r.LauncherPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, launcherForeign, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, launcherForeign, err
	}
	stat, ok := opened.Sys().(*syscall.Stat_t)
	limit := max(len(r.launcher), len(r.legacy))
	if !os.SameFile(info, opened) || !ok || int(stat.Uid) != os.Geteuid() || opened.Size() > int64(limit) {
		return info, launcherForeign, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	switch {
	case err != nil:
		return info, launcherForeign, err
	case bytes.Equal(data, r.launcher):
		return info, launcherCurrent, nil
	case r.legacy != nil && bytes.Equal(data, r.legacy):
		return info, launcherLegacy, nil
	}
	return info, launcherForeign, nil
}

func refreshDesktopMIME(ctx context.Context, dir string) error {
	// MimeType in the entry advertises the association. Refresh the derived
	// cache when the tool is present, leaving user defaults untouched.
	tool, err := exec.LookPath("update-desktop-database")
	if errors.Is(err, exec.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = desktopTool(ctx, tool, dir)
	return err
}

func desktopTool(ctx context.Context, tool string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, desktopToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s %v: %w: %s", filepath.Base(tool), args, err, bytes.TrimSpace(out))
	}
	return out, nil
}
