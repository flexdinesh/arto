package releaseartifact

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"reflect"
	"strings"
)

// Load reads the canonical schema 1 manifest and its complete checksum list.
// Archives are verified when selected for staging or during a full Verify.
func Load(dir string) (Manifest, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Manifest{}, err
	}
	defer root.Close()
	return load(root)
}

func load(root *os.Root) (Manifest, error) {
	var m Manifest
	raw, err := readSmallFile(root, ManifestName)
	if err != nil {
		return Manifest{}, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, err
	}
	canonical, err := json.MarshalIndent(m, "", "  ")
	if err != nil || !bytes.Equal(raw, append(canonical, '\n')) {
		return Manifest{}, fmt.Errorf("manifest differs from canonical schema 1 JSON")
	}
	if err := m.validate(); err != nil {
		return Manifest{}, err
	}
	raw, err = readSmallFile(root, ChecksumName)
	if err != nil {
		return Manifest{}, err
	}
	var checksums bytes.Buffer
	if err := WriteChecksums(&checksums, m.Artifacts); err != nil {
		return Manifest{}, err
	}
	if !bytes.Equal(raw, checksums.Bytes()) {
		return Manifest{}, fmt.Errorf("checksums.txt differs from the manifest inventory")
	}
	return m, nil
}

// Stage verifies the selected artifact, then unpacks it into an existing,
// empty private directory. The caller owns cleanup if extraction fails.
func (m Manifest) Stage(dir string, a Artifact, dest string) error {
	if err := m.validate(); err != nil {
		return err
	}
	for _, expected := range m.Artifacts {
		if reflect.DeepEqual(a, expected) {
			return m.stage(dir, expected, dest)
		}
	}
	return fmt.Errorf("artifact %q does not match a manifest entry", a.Name)
}

func (m Manifest) stage(dir string, a Artifact, dest string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	files, err := verifyArchive(root, a, m)
	if err != nil {
		return fmt.Errorf("%s: %w", a.Name, err)
	}
	bundled := make(map[Target]string)
	if err := verifyPayload(files, a, m, nil, bundled); err != nil {
		return fmt.Errorf("%s: %w", a.Name, err)
	}
	for t, digest := range bundled {
		thin, err := m.Select("cli", t.OS, t.Arch)
		if err != nil || thin.CLI.SHA256 != digest {
			return fmt.Errorf("%s bundled CLI slice differs from the %s headless executable", a.Name, t)
		}
	}
	return unpack(dest, files)
}

// Verify checks the exact release directory, every archive, and that desktop
// CLI slices match the headless builds. A stage callback can supply private
// extraction directories for native smoke tests. An empty path skips staging.
func Verify(dir string, all bool, stage func(Artifact) string) (Manifest, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Manifest{}, err
	}
	defer root.Close()
	m, err := verifyInventory(root, all)
	if err != nil {
		return Manifest{}, err
	}
	headless, bundled := make(map[Target]string), make(map[Target]string)
	for _, a := range m.Artifacts {
		files, err := verifyArchive(root, a, m)
		if err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", a.Name, err)
		}
		if err := verifyPayload(files, a, m, headless, bundled); err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", a.Name, err)
		}
		if stage != nil {
			if dest := stage(a); dest != "" {
				if err := unpack(dest, files); err != nil {
					return Manifest{}, err
				}
			}
		}
	}
	if !reflect.DeepEqual(headless, bundled) {
		return Manifest{}, fmt.Errorf("desktop CLI slices do not match headless binaries")
	}
	return m, nil
}

func verifyInventory(root *os.Root, all bool) (Manifest, error) {
	// Check file types before opening the manifest or any named member.
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return Manifest{}, err
	}
	names := make(map[string]bool)
	for _, f := range files {
		if !f.Type().IsRegular() {
			return Manifest{}, fmt.Errorf("unexpected non-regular release file %s", f.Name())
		}
		names[f.Name()] = true
	}
	m, err := load(root)
	if err != nil {
		return Manifest{}, err
	}
	if (all && m.Targets != "all") || len(names) != len(m.Artifacts)+2 {
		return Manifest{}, fmt.Errorf("release files do not match the %s inventory", m.Targets)
	}
	for _, a := range m.Artifacts {
		if !names[a.Name] {
			return Manifest{}, fmt.Errorf("release inventory is missing %s", a.Name)
		}
	}
	return m, nil
}

func openRegular(root *os.Root, name string) (*os.File, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("unexpected non-regular release file %s", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		_ = f.Close()
		return nil, fmt.Errorf("release file %s changed while opening", name)
	}
	return f, nil
}

func readSmallFile(root *os.Root, name string) ([]byte, error) {
	f, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if len(data) == 64<<10 {
		return nil, fmt.Errorf("oversized release metadata %s", name)
	}
	return data, err
}

func verifyArchive(root *os.Root, a Artifact, m Manifest) (map[string]PayloadFile, error) {
	f, err := openRegular(root, a.Name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	size, checksum, err := ArchiveDigest(f)
	if err != nil {
		return nil, err
	}
	if size != a.Size || checksum != a.SHA256 {
		return nil, fmt.Errorf("archive size or SHA-256 differs from manifest")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	// Parse and hash the same bytes again before any native execution.
	check := sha256.New()
	files, err := readArchive(io.TeeReader(io.LimitReader(f, size+1), check), a.layout(m), a.signaturePath())
	if err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", check.Sum(nil)) != checksum {
		return nil, fmt.Errorf("archive changed during verification")
	}
	return files, nil
}

// verifyIcon requires the desktop icon rendered for the manifest identity,
// so a stable archive cannot carry the Dev icon or the reverse.
func verifyIcon(files map[string]PayloadFile, a Artifact, m Manifest) error {
	icon, want, err := a.Icon(m)
	if err != nil {
		return err
	}
	if !bytes.Equal(files[icon].Data, want) {
		return fmt.Errorf("desktop icon %s differs from the %s icon", icon, m.Identity)
	}
	return nil
}

func verifyPayload(files map[string]PayloadFile, a Artifact, m Manifest, headless, bundled map[Target]string) error {
	required := make(map[string]bool)
	for name := range NoticeFiles("") {
		required[name] = true
	}
	verifyExe := func(x Executable, kind string, identities map[Target]string) error {
		data := files[x.Path].Data
		if Hash(data) != x.SHA256 {
			return fmt.Errorf("%s SHA-256 differs from Manifest", x.Path)
		}
		thin, err := slices(data, Target{a.OS, a.Arch})
		if err != nil {
			return err
		}
		for arch, data := range thin {
			t := Target{a.OS, arch}
			info, err := InspectBinary(data, t, kind, m)
			if err != nil {
				return fmt.Errorf("%s %s: %w", x.Path, arch, err)
			}
			for _, dep := range NoticeModules(info) {
				required[dep.Heading()] = true
			}
			if identities != nil {
				identities[t] = Hash(data)
			}
		}
		return nil
	}
	cliIdentities := headless
	if a.Shell != nil {
		if err := verifyExe(*a.Shell, "desktop", nil); err != nil {
			return err
		}
		name, contents := a.Metadata(m)
		if string(files[name].Data) != contents {
			return fmt.Errorf("invalid desktop registration metadata %s", name)
		}
		if err := verifyIcon(files, a, m); err != nil {
			return err
		}
		cliIdentities = bundled
	}
	if err := verifyExe(a.CLI, "cli", cliIdentities); err != nil {
		return err
	}
	text := string(files[a.NoticesPath()].Data)
	for name := range required {
		_, body, ok := strings.Cut(text, "\n=== "+name+" ===\n")
		section, _, _ := strings.Cut(body, "\n=== ")
		if !ok || strings.TrimSpace(section) == "" {
			return fmt.Errorf("missing third-party notice for %s", name)
		}
	}
	return nil
}
