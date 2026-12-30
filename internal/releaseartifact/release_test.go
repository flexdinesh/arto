package releaseartifact

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func testManifest(channel, targets string) Manifest {
	m := Manifest{
		Schema: 1, Name: "arto", Version: "0.0.0", Commit: "0123456789abcdef0123456789abcdef01234567",
		Date: "2026-01-01T00:00:00Z", Channel: channel, Protocol: 2, Targets: targets,
	}
	if channel == "dev" {
		m.Version += "-dev.g" + m.Commit[:12]
	}
	m.Desktop = m.Platform()
	m.Identity = m.Desktop.Scheme
	return m
}

func TestInventoryRequiresEveryCrossTarget(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	m := testManifest("stable", "all")
	entries, err := m.Inventory()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 7 {
		t.Fatalf("got %d entries, want 7", len(entries))
	}
	for i, a := range entries {
		a.Size, a.SHA256 = 1, Hash([]byte(a.Name))
		a.CLI.SHA256 = a.SHA256
		if a.Shell != nil {
			a.Shell.SHA256 = a.SHA256
		}
		put(t, dir, a.Name, []byte("x"))
		entries[i] = a
	}
	m.Artifacts = entries
	writeInventory(t, dir, m)
	if _, err := verifyInventory(root, true); err != nil {
		t.Fatal(err)
	}

	// Delete a foreign target and regenerate both inventories. The remaining
	// directory is internally consistent but is not a complete stable release.
	if err := os.Remove(filepath.Join(dir, entries[0].Name)); err != nil {
		t.Fatal(err)
	}
	m.Artifacts = entries[1:]
	writeInventory(t, dir, m)
	if _, err := verifyInventory(root, false); err == nil || !strings.Contains(err.Error(), "inventory") {
		t.Fatalf("missing cross-target was accepted: %v", err)
	}
}

func TestLoadWithSelectedReleaseAssets(t *testing.T) {
	dir := t.TempDir()
	m := testManifest("stable", "all")
	entries, err := m.Inventory()
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range entries {
		a.Size, a.SHA256 = 1, Hash([]byte(a.Name))
		a.CLI.SHA256 = a.SHA256
		if a.Shell != nil {
			a.Shell.SHA256 = a.SHA256
		}
		entries[i] = a
	}
	m.Artifacts = entries
	writeInventory(t, dir, m)
	put(t, dir, "arto-0.0.0-linux-arm64.tar.gz", []byte("x"))
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind, goos, goarch, name string
	}{
		{"cli", "linux", "arm64", "arto-0.0.0-linux-arm64.tar.gz"},
		{"cli", "darwin", "amd64", "arto-0.0.0-darwin-amd64.tar.gz"},
		{"desktop", "darwin", "amd64", "arto-desktop-0.0.0-darwin-universal.tar.gz"},
		{"desktop", "darwin", "arm64", "arto-desktop-0.0.0-darwin-universal.tar.gz"},
	} {
		name, err := StableArchiveName(loaded.Version, tc.kind, tc.goos, tc.goarch)
		if err != nil || name != tc.name {
			t.Fatalf("archive name = %q, %v, want %q", name, err, tc.name)
		}
		a, err := loaded.Select(tc.kind, tc.goos, tc.goarch)
		if err != nil || a.Name != tc.name {
			t.Fatalf("selected archive = %q, %v, want %q", a.Name, err, tc.name)
		}
	}

	a, err := loaded.Select("desktop", "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if a.Shell == nil {
		t.Fatal("desktop artifact is missing its shell")
	}
	a.Shell.Path = "unlisted"
	if err := loaded.Stage(dir, a, t.TempDir()); err == nil || !strings.Contains(err.Error(), "does not match a manifest entry") {
		t.Fatalf("staging modified artifact: %v", err)
	}
	if _, err := loaded.Select("desktop", "darwin", "arm64"); err != nil {
		t.Fatalf("modifying selected artifact changed loaded manifest: %v", err)
	}

	if _, err := Verify(dir, true, nil); err == nil || !strings.Contains(err.Error(), "inventory") {
		t.Fatalf("full verification accepted an incomplete directory: %v", err)
	}
	var partial bytes.Buffer
	if err := WriteChecksums(&partial, entries[1:]); err != nil {
		t.Fatal(err)
	}
	put(t, dir, ChecksumName, partial.Bytes())
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "checksums.txt") {
		t.Fatalf("loading accepted incomplete checksums: %v", err)
	}
}

func TestMacArchiveSignatureResource(t *testing.T) {
	m := testManifest("stable", "all")
	a := m.asset("desktop", Target{"darwin", "universal"})
	const signature = "Arto.app/Contents/_CodeSignature/CodeResources"
	for _, tc := range []struct {
		name, extra string
		ok          bool
	}{
		{"unsigned", "", true},
		{"signed layout", signature, true},
		{"unknown signature file", "Arto.app/Contents/_CodeSignature/Other", false},
		{"detached signature file", "Arto.app/Contents/CodeResources", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			payload := make(map[string]PayloadFile)
			for name, mode := range a.layout(m) {
				payload[name] = PayloadFile{[]byte("sample"), mode}
			}
			if tc.extra != "" {
				payload[tc.extra] = PayloadFile{[]byte("sample signature"), 0o644}
			}
			archive := filepath.Join(dir, a.Name)
			if err := WriteArchive(archive, payload); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(archive)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			files, err := readArchive(f, a.layout(m), a.signaturePath())
			if !tc.ok {
				if err == nil || !strings.Contains(err.Error(), "unexpected archive member") {
					t.Fatalf("read archive with unexpected signature member: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			dest, err := os.MkdirTemp(t.TempDir(), "stage-")
			if err != nil {
				t.Fatal(err)
			}
			if err := unpack(dest, files); err != nil {
				t.Fatal(err)
			}
			for name, file := range payload {
				data, err := os.ReadFile(filepath.Join(dest, name))
				if err != nil || !bytes.Equal(data, file.Data) {
					t.Fatalf("staged %q = %q, %v", name, data, err)
				}
			}
		})
	}
}

func TestDevRegistrationUsesSeparateIdentity(t *testing.T) {
	m := testManifest("dev", "all")
	if m.Desktop.SystemdUnit != "arto-dev.service" || m.Desktop.LaunchdLabel != "io.github.flexdinesh.arto-dev" {
		t.Fatalf("invalid dev service names: %+v", m.Desktop)
	}
	linux := m.asset("desktop", Target{"linux", "arm64"})
	name, entry := linux.Metadata(m)
	for _, field := range []string{"Name=Arto Dev\n", "Exec=arto-dev-desktop %u\n", "Icon=io.github.flexdinesh.arto-dev\n",
		"StartupWMClass=arto-dev-desktop\n", "MimeType=x-scheme-handler/arto-dev;\n"} {
		if !strings.Contains(entry, field) {
			t.Fatalf("dev desktop entry lacks %s", field)
		}
	}
	if filepath.Base(name) != "io.github.flexdinesh.arto-dev.desktop" || !strings.HasSuffix(linux.CLI.Path, "/bin/arto-dev") {
		t.Fatalf("incorrect dev Linux layout: %s, %s", name, linux.CLI.Path)
	}
	mac := m.asset("desktop", Target{"darwin", "universal"})
	_, plist := mac.Metadata(m)
	if mac.CLI.Path != "Arto Dev.app/Contents/Resources/bin/arto-dev" ||
		!strings.Contains(plist, "<key>CFBundleIdentifier</key><string>io.github.flexdinesh.arto-dev.desktop</string>") ||
		!strings.Contains(plist, "<key>CFBundleURLSchemes</key><array><string>arto-dev</string></array>") ||
		!strings.Contains(plist, "<key>CFBundleIconFile</key><string>AppIcon</string>") ||
		!strings.Contains(plist, "<key>ArtoVersion</key><string>"+m.Version+"</string>") {
		t.Fatalf("incorrect dev macOS registration or layout: %s\n%s", mac.CLI.Path, plist)
	}
	if got := linux.IconPath(m); got != path.Dir(linux.Shell.Path)+"/io.github.flexdinesh.arto-dev.png" {
		t.Fatalf("dev Linux icon at %s", got)
	}
	if got := mac.IconPath(m); got != "Arto Dev.app/Contents/Resources/AppIcon.icns" {
		t.Fatalf("dev macOS icon at %s", got)
	}
	if got := m.asset("cli", Target{"linux", "arm64"}).IconPath(m); got != "" {
		t.Fatalf("headless archive has an icon at %s", got)
	}
}

// Stable and Dev desktop archives carry different icons, each required by
// verification for its own identity.
func TestDesktopIconFollowsIdentity(t *testing.T) {
	t.Parallel()
	extended(t)
	for _, target := range []Target{{"linux", "amd64"}, {"darwin", "universal"}} {
		stable, dev := testManifest("stable", "all"), testManifest("dev", "all")
		sa, da := stable.asset("desktop", target), dev.asset("desktop", target)
		sName, sData, err := sa.Icon(stable)
		if err != nil {
			t.Fatal(err)
		}
		dName, dData, err := da.Icon(dev)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(sData, dData) || len(sData) == 0 {
			t.Fatalf("%s: stable and dev icons are identical or empty", target)
		}
		if err := verifyIcon(map[string]PayloadFile{sName: {Data: sData}}, sa, stable); err != nil {
			t.Fatalf("%s: stable icon rejected: %v", target, err)
		}
		if err := verifyIcon(map[string]PayloadFile{dName: {Data: sData}}, da, dev); err == nil {
			t.Fatalf("%s: dev archive with the stable icon verified", target)
		}
		if err := verifyIcon(map[string]PayloadFile{}, da, dev); err == nil {
			t.Fatalf("%s: dev archive without an icon verified", target)
		}
	}
}

func TestArchiveValidation(t *testing.T) {
	m := testManifest("dev", "linux-amd64")
	a := m.asset("cli", Target{"linux", "amd64"})
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	archive := filepath.Join(dir, a.Name)
	payload := map[string]PayloadFile{
		a.CLI.Path:      {[]byte("cli"), 0o755},
		a.NoticesPath(): {[]byte("notices"), 0o644},
	}
	if err := WriteArchive(archive, payload); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	a.Size, a.SHA256, a.CLI.SHA256 = int64(len(original)), Hash(original), Hash(payload[a.CLI.Path].Data)
	if _, err := verifyArchive(root, a, m); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		Data       []byte
		rehash     bool
	}{
		{"modified bytes", "SHA-256", append(bytes.Clone(original), 0), false},
		{"trailing gzip", "trailing data", append(bytes.Clone(original), original...), true},
		{"path traversal", "archive member", testExtraMember(t, "../arto.db", tar.TypeReg), true},
		{"symlink", "archive member", testExtraMember(t, a.CLI.Path, tar.TypeSymlink), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			put(t, dir, a.Name, tc.Data)
			changed := a
			if tc.rehash {
				changed.Size, changed.SHA256 = int64(len(tc.Data)), Hash(tc.Data)
			}
			if _, err := verifyArchive(root, changed, m); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
	// A repacked archive with an updated outer digest still needs to match
	// the digest of the executable named in the manifest.
	payload[a.CLI.Path] = PayloadFile{[]byte("different CLI"), 0o755}
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	if err := WriteArchive(archive, payload); err != nil {
		t.Fatal(err)
	}
	original, err = os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	a.Size, a.SHA256 = int64(len(original)), Hash(original)
	files, err := verifyArchive(root, a, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPayload(files, a, m, nil, nil); err == nil || !strings.Contains(err.Error(), a.CLI.Path+" SHA-256") {
		t.Fatalf("repacked executable accepted: %v", err)
	}
}

func testExtraMember(t *testing.T, name string, kind byte) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: kind, Linkname: "other", Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func writeInventory(t *testing.T, dir string, m Manifest) {
	t.Helper()
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir, ManifestName, append(raw, '\n'))
	var checksums bytes.Buffer
	if err := WriteChecksums(&checksums, m.Artifacts); err != nil {
		t.Fatal(err)
	}
	put(t, dir, ChecksumName, checksums.Bytes())
}

func put(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// extended skips t unless ARTO_EXTENDED=1, as mise run check:extended sets:
// slow rendering checks stay out of required validation (ADR 0032).
func extended(t *testing.T) {
	t.Helper()
	if os.Getenv("ARTO_EXTENDED") != "1" {
		t.Skip("slow rendering check: runs in mise run check:extended (ARTO_EXTENDED=1)")
	}
}
