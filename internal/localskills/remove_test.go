package localskills

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const bundled = "---\nname: arto-local\n---\n\nBundled release.\n"

func TestRemoveUneditedCopies(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	claude, codex := skillPath(home, ".claude", "arto-local"), skillPath(home, ".agents", "arto-local")
	legacy(t, home, "arto", map[string]fileRecord{
		dirOf(".claude", "arto-local"): {Digest: digest(bundled)},
		dirOf(".agents", "arto-local"): {Digest: digest("older"), Pending: digest(bundled)},
	})
	write(t, claude, bundled)
	write(t, codex, bundled)

	r, err := RemoveLegacy(home, "arto")
	checkResult(t, r, err, 2, 0)
	missing(t, filepath.Dir(claude))
	missing(t, filepath.Dir(codex))
	missing(t, filepath.Join(home, ".config", "arto", "local-skills", manifestFile))

	r, err = RemoveLegacy(home, "arto")
	checkResult(t, r, err, 0, 0)
}

func TestKeepEditedForeignAndNeighborFiles(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	claude, codex := skillPath(home, ".claude", "arto-local"), skillPath(home, ".agents", "arto-local")
	legacy(t, home, "arto", map[string]fileRecord{
		dirOf(".claude", "arto-local"): {Digest: digest(bundled)},
		dirOf(".agents", "arto-local"): {Digest: digest(bundled)},
	})
	write(t, claude, bundled+"\nUser edit.\n")
	write(t, codex, bundled)
	neighbor := filepath.Join(filepath.Dir(codex), "notes.md")
	write(t, neighbor, "personal notes")
	foreign := skillPath(home, ".claude", "arto")
	write(t, foreign, "installed by the skills CLI")

	r, err := RemoveLegacy(home, "arto")
	checkResult(t, r, err, 1, 1)
	if read(t, claude) != bundled+"\nUser edit.\n" || read(t, neighbor) != "personal notes" || read(t, foreign) != "installed by the skills CLI" {
		t.Fatal("cleanup altered an edited, neighboring or foreign file")
	}
	missing(t, codex)
	missing(t, filepath.Join(home, ".config", "arto", "local-skills", manifestFile))

	// The edited copy is no longer tracked, so later runs stay quiet.
	r, err = RemoveLegacy(home, "arto")
	checkResult(t, r, err, 0, 0)
	read(t, claude)
}

func TestKeepLinkedOrReadOnlyCopies(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	claude, codex := skillPath(home, ".claude", "arto-local"), skillPath(home, ".agents", "arto-local")
	legacy(t, home, "arto", map[string]fileRecord{
		dirOf(".claude", "arto-local"): {Digest: digest(bundled)},
		dirOf(".agents", "arto-local"): {Digest: digest(bundled)},
	})
	write(t, claude, bundled)
	if err := os.Chmod(claude, 0o400); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "SKILL.md")
	write(t, target, bundled)
	if err := os.MkdirAll(filepath.Dir(codex), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, codex); err != nil {
		t.Fatal(err)
	}

	r, err := RemoveLegacy(home, "arto")
	checkResult(t, r, err, 0, 2)
	read(t, claude)
	if link, err := os.Readlink(codex); err != nil || link != target || read(t, target) != bundled {
		t.Fatalf("cleanup altered a symlink or its target: %s, %v", link, err)
	}
}

func TestNoManifestChangesNothing(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	unrecorded := skillPath(home, ".claude", "arto-local")
	write(t, unrecorded, bundled)
	r, err := RemoveLegacy(home, "arto")
	checkResult(t, r, err, 0, 0)
	read(t, unrecorded)
	missing(t, filepath.Join(home, ".config", "arto"))
}

func TestIdentitiesStaySeparate(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	for _, identity := range []string{"arto", "arto-dev"} {
		legacy(t, home, identity, map[string]fileRecord{dirOf(".claude", identity+"-local"): {Digest: digest(bundled)}})
		write(t, skillPath(home, ".claude", identity+"-local"), bundled)
	}
	r, err := RemoveLegacy(home, "arto")
	checkResult(t, r, err, 1, 0)
	missing(t, skillPath(home, ".claude", "arto-local"))
	read(t, skillPath(home, ".claude", "arto-dev-local"))
	read(t, filepath.Join(home, ".config", "arto-dev", "local-skills", manifestFile))

	r, err = RemoveLegacy(home, "arto-dev")
	checkResult(t, r, err, 1, 0)
	missing(t, skillPath(home, ".claude", "arto-dev-local"))

	if _, err := RemoveLegacy(home, "other"); err == nil {
		t.Fatal("unknown identity accepted")
	}
}

// legacy writes the manifest an earlier installer kept for identity.
func legacy(t *testing.T, home, identity string, files map[string]fileRecord) {
	t.Helper()
	dir := filepath.Join(home, ".config", identity, "local-skills")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	state, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if err := (manifest{Schema: 1, Files: files}).save(state); err != nil {
		t.Fatal(err)
	}
}

func digest(content string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(content))) }

func dirOf(client, skill string) string { return filepath.Join(client, "skills", skill) }

func checkResult(t *testing.T, r Result, err error, changes, warnings int) {
	t.Helper()
	if err != nil || len(r.Changes) != changes || len(r.Warnings) != warnings {
		t.Fatalf("cleanup = %+v, %v, want %d changes and %d warnings", r, err, changes, warnings)
	}
}

func skillPath(home, client, skill string) string {
	return filepath.Join(home, client, "skills", skill, "SKILL.md")
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func missing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing %s, got %v", path, err)
	}
}
