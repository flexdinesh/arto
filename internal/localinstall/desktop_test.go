package localinstall

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/localservice"
)

func TestStagedDesktopSelfCheck(t *testing.T) {
	t.Parallel()
	app, err := desktopAppFor("arto-dev")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	shell, cli := filepath.Join(dir, app.shell), filepath.Join(dir, "bin", app.scheme)
	build := localservice.Build{Identity: app.scheme, Version: "0.0.0-dev.g0123456789ab", Commit: "0123456789ab", Protocol: localservice.Protocol}
	want := map[string]any{
		"appId": app.id, "name": app.name, "scheme": app.scheme, "resources": dir, "cli": cli,
		"desktop": build, "cliBuild": build,
	}
	check := func(t *testing.T) error {
		t.Helper()
		data, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		writeDesktopFixture(t, shell, fmt.Sprintf(`#!/bin/sh
set -eu
[ "$#" = 1 ] && [ "$1" = "--self-check" ] || exit 2
[ -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}${DBUS_SESSION_BUS_ADDRESS:-}" ] || exit 3
cat <<'JSON'
%s
JSON
`, data), 0o755)
		return checkStagedDesktop(t.Context(), shell, dir, cli, app, build)
	}
	if err := check(t); err != nil {
		t.Fatal(err)
	}
	for key, wrong := range map[string]any{
		"appId": "io.github.flexdinesh.arto.desktop", "name": "Arto", "scheme": "arto",
		"resources": dir + "/old", "cli": cli + "-old",
		"desktop":  localservice.Build{Identity: app.scheme, Version: build.Version, Protocol: build.Protocol},
		"cliBuild": localservice.Build{Identity: app.scheme, Version: build.Version, Commit: build.Commit, Protocol: build.Protocol + 1},
	} {
		t.Run(key, func(t *testing.T) {
			original := want[key]
			want[key] = wrong
			defer func() { want[key] = original }()
			if err := check(t); err == nil {
				t.Fatalf("accepted mismatching %s", key)
			}
		})
	}
}

func TestMacBundleSignatureClassification(t *testing.T) {
	t.Parallel()
	cmdError := errors.New("codesign exited with status 1")
	unsigned := "/tmp/Arto.app: code object is not signed at all\n"
	linker := "CodeDirectory v=20400 flags=0x20002(adhoc,linker-signed)\nSignature=adhoc\n"
	adhoc := "CodeDirectory v=20400 flags=0x2(adhoc)\nSignature=adhoc\n"
	developer := "Authority=Developer ID Application: Arto\nTeamIdentifier=ABCD123456\n"
	for _, tc := range []struct {
		name, display                    string
		displayErr                       error
		sealed, outer, identified, fails bool
	}{
		{name: "unsigned executable", display: unsigned, displayErr: cmdError},
		{name: "linker-signed executable", display: linker},
		{name: "sealed linker signature", display: linker, sealed: true, outer: true},
		{name: "existing ad hoc signature", display: adhoc, outer: true},
		{name: "Developer ID", display: developer, sealed: true, outer: true, identified: true},
		{name: "Developer ID with missing seal", display: developer, outer: true, identified: true},
		{name: "malformed signature", display: developer, displayErr: cmdError, fails: true},
		{name: "invalid sealed bundle", display: unsigned, displayErr: cmdError, sealed: true, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outer, identified, err := macBundleSignature(tc.display, tc.displayErr, tc.sealed)
			if outer != tc.outer || identified != tc.identified || (err != nil) != tc.fails {
				t.Fatalf("outer %t, identified %t, error %v", outer, identified, err)
			}
		})
	}
}

func TestLinuxDesktopLauncherOwnership(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop entry")
	}
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", "relative-path-is-ignored")
	reg, err := newDesktopRegistration(home, "arto-dev", filepath.Join(home, "Arto Dev"))
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".local", "share", "applications", "io.github.flexdinesh.arto-dev.desktop")
	if reg.LauncherPath != want {
		t.Fatalf("launcher %q, want %q", reg.LauncherPath, want)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(reg.Check())
	must(reg.Install(t.Context()))
	must(reg.Check())
	must(reg.Install(t.Context()))
	must(reg.Remove(t.Context()))
	if _, err := os.Lstat(want); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("owned launcher still exists: %v", err)
	}

	edited := append(bytes.Clone(reg.launcher), []byte("Comment=My launcher\n")...)
	writeDesktopFixture(t, want, string(edited), 0o644)
	if err := reg.Check(); err == nil {
		t.Fatal("accepted edited launcher")
	}
	if err := reg.Install(t.Context()); err == nil {
		t.Fatal("replaced edited launcher")
	}
	must(reg.Remove(t.Context()))
	got, err := os.ReadFile(want)
	must(err)
	if !bytes.Equal(edited, got) {
		t.Fatalf("edited launcher changed: %s", got)
	}

	must(os.Remove(want))
	foreign := filepath.Join(home, "foreign.desktop")
	writeDesktopFixture(t, foreign, string(reg.launcher), 0o644)
	must(os.Symlink(foreign, want))
	if err := reg.Check(); err == nil {
		t.Fatal("accepted symlink to matching launcher")
	}
	must(reg.Remove(t.Context()))
	gotLink, err := os.Readlink(want)
	must(err)
	if gotLink != foreign {
		t.Fatalf("foreign launcher link is now %q", gotLink)
	}
}

func TestLinuxDesktopLauncherIcon(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop entry")
	}
	for identity, want := range map[string][]string{
		"arto":     {"Icon=%s/io.github.flexdinesh.arto.png\n", "StartupWMClass=arto-desktop\n"},
		"arto-dev": {"Icon=%s/io.github.flexdinesh.arto-dev.png\n", "StartupWMClass=arto-dev-desktop\n"},
	} {
		home := t.TempDir()
		t.Setenv("XDG_DATA_HOME", "")
		app := filepath.Join(home, `My \ apps`, identity)
		reg, err := newDesktopRegistration(home, identity, app)
		if err != nil {
			t.Fatal(err)
		}
		entry := string(reg.launcher)
		if icon := fmt.Sprintf(want[0], strings.ReplaceAll(app, `\`, `\\`)); !strings.Contains(entry, icon) {
			t.Errorf("%s launcher lacks %q:\n%s", identity, icon, entry)
		}
		if !strings.Contains(entry, want[1]) {
			t.Errorf("%s launcher lacks %q:\n%s", identity, want[1], entry)
		}
	}
}

// An update from a release before desktop icons replaces that release's
// launcher; an edited old launcher is still left alone.
func TestLinuxDesktopLauncherUpgradesPreviousFormat(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop entry")
	}
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", "")
	app := filepath.Join(home, "Arto Dev")
	reg, err := newDesktopRegistration(home, "arto-dev", app)
	if err != nil {
		t.Fatal(err)
	}
	legacy := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Arto Dev\nExec=%s %%u\nTerminal=false\nCategories=Office;\nMimeType=x-scheme-handler/arto-dev;\n",
		quoteDesktopExec(filepath.Join(app, "arto-dev-desktop")))
	writeDesktopFixture(t, reg.LauncherPath, legacy, 0o644)
	if err := reg.Check(); err != nil {
		t.Fatalf("previous-format launcher rejected: %v", err)
	}
	if err := reg.Install(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(reg.LauncherPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, reg.launcher) {
		t.Fatalf("launcher not upgraded:\n%s", got)
	}

	writeDesktopFixture(t, reg.LauncherPath, legacy, 0o644)
	if err := reg.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(reg.LauncherPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("previous-format launcher not removed: %v", err)
	}

	edited := legacy + "Comment=Mine\n"
	writeDesktopFixture(t, reg.LauncherPath, edited, 0o644)
	if err := reg.Install(t.Context()); err == nil {
		t.Fatal("replaced an edited previous-format launcher")
	}
	got, err = os.ReadFile(reg.LauncherPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != edited {
		t.Fatalf("edited launcher changed:\n%s", got)
	}
}

func TestLinuxDesktopSchemeRegistration(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux MIME association")
	}
	for _, tool := range []string{"xdg-mime", "gio", "desktop-file-validate", "update-desktop-database"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is unavailable", tool)
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_DIRS", filepath.Join(home, "system-data"))
	t.Setenv("XDG_CONFIG_DIRS", filepath.Join(home, "system-config"))
	t.Setenv("XDG_CURRENT_DESKTOP", "")
	t.Setenv("DE", "generic")
	const scheme = "x-scheme-handler/arto"
	app := filepath.Join(home, "Arto \"x\" \\ $ 50% `")
	reg, err := newDesktopRegistration(home, "arto", app)
	if err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(home, "received")
	t.Setenv("ARTO_DESKTOP_TEST_RECEIVED", outPath)
	writeDesktopFixture(t, filepath.Join(app, "arto-desktop"), "#!/bin/sh\nprintf '%s' \"$1\" > \"$ARTO_DESKTOP_TEST_RECEIVED\"\n", 0o755)
	if err := reg.Install(t.Context()); err != nil {
		t.Fatal(err)
	}
	desktopFixtureTool(t, "desktop-file-validate", reg.LauncherPath)
	if got := desktopFixtureTool(t, "xdg-mime", "query", "default", scheme); got != filepath.Base(reg.LauncherPath) {
		t.Fatalf("xdg-mime resolved %q, want %q", got, filepath.Base(reg.LauncherPath))
	}
	const url = "arto://artifact/fixture"
	desktopFixtureTool(t, "gio", "open", url)
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := os.ReadFile(outPath)
		if err == nil && string(got) == url {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("desktop received %q, error %v", got, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := reg.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := desktopFixtureTool(t, "xdg-mime", "query", "default", scheme); got != "" {
		t.Fatalf("xdg-mime resolved %q after removing its sole handler", got)
	}

	other := filepath.Join(filepath.Dir(reg.LauncherPath), "foreign.desktop")
	writeDesktopFixture(t, other, "[Desktop Entry]\nType=Application\nName=Other app\nExec=/usr/bin/true %u\nMimeType="+scheme+";\n", 0o644)
	prefs := filepath.Join(home, "config", "mimeapps.list")
	contents := "[Default Applications]\n" + scheme + "=foreign.desktop;\n"
	writeDesktopFixture(t, prefs, contents, 0o644)
	if err := reg.Install(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := desktopFixtureTool(t, "xdg-mime", "query", "default", scheme); got != "foreign.desktop" {
		t.Fatalf("xdg-mime resolved %q, want foreign.desktop", got)
	}
	if err := reg.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := desktopFixtureTool(t, "xdg-mime", "query", "default", scheme); got != "foreign.desktop" {
		t.Fatalf("xdg-mime resolved %q after removal", got)
	}
	if got, err := os.ReadFile(prefs); err != nil || string(got) != contents {
		t.Fatalf("foreign defaults changed to %q: %v", got, err)
	}
}

func writeDesktopFixture(t *testing.T, path, contents string, mode fs.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
}

func desktopFixtureTool(t *testing.T, tool string, args ...string) string {
	t.Helper()
	out, err := desktopTool(t.Context(), tool, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}
