// Package localskills removes the Claude Code and Codex skill files that
// earlier installers placed and recorded. Users now install the arto skill
// with the skills CLI (agentsetup.SkillCommand); the installer only cleans up
// its own unedited copies.
package localskills

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type Result struct {
	Changes  []string
	Warnings []string
}

const manifestFile = "manifest.json"

type manifest struct {
	Schema   int                   `json:"schema"`
	Disabled bool                  `json:"disabled"`
	Files    map[string]fileRecord `json:"files"`
}

type fileRecord struct {
	Digest string `json:"digest,omitempty"`
	// An interrupted refresh recorded the next digest before publishing the
	// file, so either digest can describe an unedited copy.
	Pending string `json:"pending,omitempty"`
}

var errOccupied = errors.New("preserving existing path")

// RemoveLegacy removes the skill copies an earlier installer recorded for one
// build identity ("arto" or "arto-dev") when they are unedited. Edited,
// linked or read-only copies and other files beside them stay, with a
// warning, and are no longer tracked. The manifest goes once nothing is
// tracked. Without a manifest it changes nothing. Filesystem failures are
// returned after processing both clients.
func RemoveLegacy(home, identity string) (Result, error) {
	var result Result
	if identity != "arto" && identity != "arto-dev" {
		return result, fmt.Errorf("unknown Arto installation %q", identity)
	}
	if !filepath.IsAbs(home) || filepath.Clean(home) == "/" {
		return result, errors.New("HOME must be an absolute user directory")
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return result, err
	}
	defer root.Close()
	statePath := filepath.Join(".config", identity, "local-skills")
	if err := directories(root, statePath); errors.Is(err, fs.ErrNotExist) {
		return result, nil
	} else if err != nil {
		return result, err
	}
	state, err := root.OpenRoot(statePath)
	if err != nil {
		return result, err
	}
	defer state.Close()
	lock, err := regularFile(state, "lock", os.O_RDWR|os.O_CREATE)
	if err != nil {
		return result, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return result, fmt.Errorf("lock local skill cleanup: %w", err)
	}
	m, err := loadManifest(state)
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	name := identity + "-local"
	var failures []error
	for _, client := range []string{".claude", ".agents"} {
		dir := filepath.Join(client, "skills", name)
		path := filepath.Join(home, dir, "SKILL.md")
		removed, err := remove(root, state, &m, dir)
		switch {
		case errors.Is(err, errOccupied):
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s: edited or unmanaged skill, leaving it in place", path))
		case err != nil:
			failures = append(failures, fmt.Errorf("%s: %w", path, err))
		case removed:
			result.Changes = append(result.Changes, "Removed "+path)
		}
	}
	if len(m.Files) == 0 {
		if err := state.Remove(manifestFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return result, errors.Join(failures...)
}

// remove deletes the recorded copy at dir if it is unedited and forgets the
// record. An edited copy is forgotten and reported as errOccupied.
func remove(root, state *os.Root, m *manifest, dir string) (bool, error) {
	record, tracked := m.Files[dir]
	if !tracked {
		return false, nil
	}
	forget := func() error {
		delete(m.Files, dir)
		return m.save(state)
	}
	if err := directories(root, dir); errors.Is(err, fs.ErrNotExist) {
		return false, forget()
	} else if errors.Is(err, errOccupied) {
		return false, errors.Join(err, forget())
	} else if err != nil {
		return false, err
	}
	path := filepath.Join(dir, "SKILL.md")
	current, err := fileDigest(root, path)
	switch {
	case errors.Is(err, errOccupied):
		return false, errors.Join(err, forget())
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return false, err
	case current != "" && current != record.Digest && current != record.Pending:
		return false, errors.Join(errOccupied, forget())
	}
	if current != "" {
		if err := root.Remove(path); err != nil {
			return false, err
		}
	}
	// Keep additional files and their directory.
	if err := root.Remove(dir); err != nil && !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, syscall.EEXIST) {
		return false, err
	}
	return current != "", forget()
}

// directories reports whether every component of path is a real directory.
func directories(root *os.Root, path string) error {
	var dir string
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		info, err := root.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s: %w", filepath.Join(root.Name(), dir), errOccupied)
		}
	}
	return nil
}

func regularFile(root *os.Root, path string, flags int) (*os.File, error) {
	if info, err := root.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, errOccupied
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	f, err := root.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if errors.Is(err, syscall.ELOOP) {
		return nil, errOccupied
	}
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		return nil, errOccupied
	}
	return f, nil
}

func fileDigest(root *os.Root, path string) (string, error) {
	f, err := regularFile(root, path, os.O_RDONLY)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.Mode().Perm()&0o200 == 0 || info.Size() > 64<<10 {
		return "", errOccupied
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// loadManifest returns fs.ErrNotExist when no installer recorded skills.
func loadManifest(state *os.Root) (manifest, error) {
	var m manifest
	f, err := regularFile(state, manifestFile, os.O_RDONLY)
	if err != nil {
		return m, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("read local skill manifest: %w", err)
	}
	if m.Schema != 1 || m.Files == nil {
		return m, errors.New("unsupported local skill manifest")
	}
	return m, nil
}

func (m manifest) save(state *os.Root) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := ".arto-skills-" + rand.Text()
	f, err := state.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer state.Remove(tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return state.Rename(tmp, manifestFile)
}
