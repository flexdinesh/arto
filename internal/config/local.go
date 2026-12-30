package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// LocalFile is the local configuration's name inside the data directory.
const LocalFile = "config.toml"

// DefaultLocal is the configuration LoadLocal writes on first boot.
const DefaultLocal = `# Arto local configuration. Changes apply on the next service start.
# Relative paths resolve against this directory. Reference: docs/storage.md
mode = "local"

[storage.data]
backend = "sqlite"
path = "arto.db"

[storage.files]
backend = "filesystem"
path = "files"
`

// LocalPath returns the local configuration file in dataDir.
func LocalPath(dataDir string) string { return filepath.Join(dataDir, LocalFile) }

// LoadLocal reads dataDir's config.toml, first writing DefaultLocal
// atomically (mode 0600) when it is missing. created reports that write.
// The caller holds the data directory's lock and has checked that the
// directory is owner-private.
func LoadLocal(dataDir string, lookup func(string) (string, bool)) (c Config, created bool, err error) {
	path := LocalPath(dataDir)
	data, err := readLocal(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := writeAtomic(path, []byte(DefaultLocal)); err != nil {
			return Config{}, false, fmt.Errorf("config: write default %s: %w", path, err)
		}
		data, created, err = []byte(DefaultLocal), true, nil
	}
	if err != nil {
		return Config{}, false, err
	}
	c, err = parseLocal(data, path, lookup)
	return c, created, err
}

// ReadLocal reads dataDir's config.toml without writing. A missing file
// yields the defaults LoadLocal would write, with exists false.
func ReadLocal(dataDir string, lookup func(string) (string, bool)) (c Config, exists bool, err error) {
	path := LocalPath(dataDir)
	data, err := readLocal(path)
	exists = err == nil
	if errors.Is(err, fs.ErrNotExist) {
		data, err = []byte(DefaultLocal), nil
	}
	if err != nil {
		return Config{}, false, err
	}
	c, err = parseLocal(data, path, lookup)
	return c, exists, err
}

func parseLocal(data []byte, path string, lookup func(string) (string, bool)) (Config, error) {
	if !filepath.IsAbs(path) {
		return Config{}, fmt.Errorf("config: data directory %q must be absolute", filepath.Dir(path))
	}
	return Parse(data, path, Options{DefaultMode: ModeLocal, LookupEnv: lookup})
}

// readLocal reads path if it is a regular file (not a link) that only its
// owner can write: it decides which database the service opens.
func readLocal(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("config: refusing %s (mode %v): it must be a regular file writable only by its owner; run chmod 600 %s", path, info.Mode(), path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %w", err)
	}
	return data, nil
}

// writeAtomic writes data to path through a synced 0600 temporary file in
// the same directory, then renames it into place and syncs the directory.
func writeAtomic(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
