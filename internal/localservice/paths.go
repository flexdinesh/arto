// Package localservice manages Arto's per-user Unix service. Product composition
// belongs to the caller of Serve.
package localservice

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// Paths names the installation's durable data, private socket directory and
// service-manager definition.
type Paths struct {
	DataDir    string `json:"dataDir"`
	RuntimeDir string `json:"runtimeDir"`
	Definition string `json:"definition"`
}

func (p Paths) Socket() string { return filepath.Join(p.RuntimeDir, "arto.sock") }
func (p Paths) log() string    { return filepath.Join(p.DataDir, "service.log") }

func validIdentity(id string) bool { return id == "arto" || id == "arto-dev" }

// Resolve uses the user's HOME and, on Linux, the absolute XDG locations.
func Resolve(identity string) (Paths, error) {
	if !validIdentity(identity) {
		return Paths{}, fmt.Errorf("unknown Arto installation %q", identity)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	return resolve(runtime.GOOS, os.Geteuid(), identity, home, os.Getenv)
}

func resolve(goos string, uid int, id, home string, getenv func(string) string) (Paths, error) {
	if !filepath.IsAbs(home) {
		return Paths{}, errors.New("HOME must be an absolute path")
	}
	root := "/tmp"
	if goos == "darwin" {
		// macOS /tmp is a system symlink to /private/tmp.
		root = "/private/tmp"
	}
	fallback := filepath.Join(root, "arto-runtime-"+strconv.Itoa(uid), id)
	var p Paths
	switch goos {
	case "linux":
		p.DataDir = filepath.Join(absoluteOr(getenv("XDG_DATA_HOME"), filepath.Join(home, ".local", "share")), id)
		p.Definition = filepath.Join(absoluteOr(getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config")), "systemd", "user", id+".service")
		p.RuntimeDir = fallback
		runtimeBase := absoluteOr(getenv("XDG_RUNTIME_DIR"), "")
		if runtimeBase == "" {
			candidate := filepath.Join("/run/user", strconv.Itoa(uid))
			if _, err := os.Lstat(candidate); err == nil {
				runtimeBase = candidate
			}
		}
		if runtimeBase != "" {
			p.RuntimeDir = filepath.Join(runtimeBase, id)
		}
	case "darwin":
		p.DataDir = filepath.Join(home, "Library", "Application Support", id)
		p.Definition = filepath.Join(p.DataDir, label(id)+".plist")
		p.RuntimeDir = fallback
	default:
		return Paths{}, fmt.Errorf("local services are unsupported on %s", goos)
	}
	return p, p.validate()
}

func absoluteOr(value, fallback string) string {
	if filepath.IsAbs(value) {
		return value
	}
	return fallback
}

func label(id string) string { return "io.github.flexdinesh." + id }

func (p Paths) validate() error {
	for _, path := range []string{p.DataDir, p.RuntimeDir} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" || strings.ContainsAny(path, "\x00\r\n") {
			return fmt.Errorf("invalid absolute service directory %q", path)
		}
	}
	// Darwin has the smaller sun_path (104 bytes including the terminator).
	if len(p.Socket()) >= 104 {
		return fmt.Errorf("socket path %q exceeds the Unix path limit; use a shorter runtime directory", p.Socket())
	}
	return nil
}

// directory checks every ancestor before traversing it. A root-owned sticky
// directory (such as /tmp) is safe above a user-owned directory.
func directory(path string, create, private bool) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("service directory %q must be absolute", path)
	}
	if path != "/" {
		parent := filepath.Dir(path)
		fallbackRoot := "/tmp"
		if runtime.GOOS == "darwin" {
			fallbackRoot = "/private/tmp"
		}
		privateParent := parent == filepath.Join(fallbackRoot, "arto-runtime-"+strconv.Itoa(os.Geteuid()))
		if err := directory(parent, create, privateParent); err != nil {
			return err
		}
	}
	info, err := os.Lstat(path)
	if create && errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return err
	}
	uid := owner(info)
	mode := info.Mode()
	safe := mode.IsDir() && (uid == os.Geteuid() || uid == 0) &&
		(mode.Perm()&0o022 == 0 || uid == 0 && mode&fs.ModeSticky != 0)
	if private {
		safe = mode.IsDir() && uid == os.Geteuid() && mode.Perm() == 0o700
	}
	if !safe {
		return fmt.Errorf("unsafe directory %q (owner %d, mode %v); service directories must be owned by this user with mode 0700", path, uid, mode)
	}
	return nil
}

func owner(info fs.FileInfo) int { return int(info.Sys().(*syscall.Stat_t).Uid) }

func privateFile(info fs.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode().Perm() == 0o600 &&
		owner(info) == os.Geteuid() && info.Sys().(*syscall.Stat_t).Nlink == 1
}

func openPrivate(path string, flags int) (*os.File, error) {
	// Avoid blocking on a FIFO or following a link even if the name changes
	// between the initial check and open.
	if info, err := os.Lstat(path); err == nil && !privateFile(info) {
		return nil, fmt.Errorf("refusing unsafe file %q", path)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	file, err := os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !privateFile(info) {
		_ = file.Close()
		return nil, fmt.Errorf("refusing unsafe file %q", path)
	}
	return file, nil
}
