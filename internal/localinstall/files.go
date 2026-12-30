// Package localinstall manages the per-user release installation. Runtime
// process and database ownership stay with localservice and store.
package localinstall

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/flexdinesh/arto/internal/localservice"
)

type layout struct {
	home, root, app, cli, link string
	desktop                    bool
}

func installLayout(home, id string, desktop bool) layout {
	root := localservice.InstallRoot(home, id)
	app := filepath.Join(root, "app")
	if desktop {
		app = localservice.DesktopAppPath(home, id)
	}
	bin := filepath.Join(app, "bin")
	if desktop && runtime.GOOS == "darwin" {
		bin = filepath.Join(app, "Contents", "Resources", "bin")
	}
	return layout{
		home: home, root: root, app: app, cli: filepath.Join(bin, id),
		link: filepath.Join(home, ".local", "bin", id), desktop: desktop,
	}
}

func installDir(path string, create bool) error {
	if path != "/" {
		if err := installDir(filepath.Dir(path), create); err != nil {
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
	uid := fileOwner(info)
	if !info.IsDir() || uid != os.Geteuid() && uid != 0 ||
		info.Mode().Perm()&0o022 != 0 && (uid != 0 || info.Mode()&fs.ModeSticky == 0) {
		return fmt.Errorf("unsafe installer directory %s", path)
	}
	return nil
}

func fileOwner(info fs.FileInfo) int { return int(info.Sys().(*syscall.Stat_t).Uid) }

func privateRegular(info fs.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode().Perm() == 0o600 &&
		fileOwner(info) == os.Geteuid() && info.Sys().(*syscall.Stat_t).Nlink == 1
}

func installLock(root string) (*os.File, error) {
	if err := installDir(root, true); err != nil {
		return nil, err
	}
	info, err := os.Lstat(root)
	if err != nil || info.Mode().Perm() != 0o700 || fileOwner(info) != os.Geteuid() {
		return nil, fmt.Errorf("install root %s must be owned by this user with mode 0700", root)
	}
	f, err := os.OpenFile(filepath.Join(root, "install.lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	info, err = f.Stat()
	if err == nil && !privateRegular(info) {
		err = errors.New("unsafe installer lock file")
	}
	if err == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = errors.New("another Arto installation command is running")
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func readState(root string) (state, error) {
	var s state
	f, err := os.OpenFile(filepath.Join(root, "install.json"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !privateRegular(info) || info.Size() > 32<<10 {
		return s, errors.New("unsafe Arto install record")
	}
	raw, err := io.ReadAll(io.LimitReader(f, 32<<10))
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("read Arto install record: %w", err)
	}
	if s.Version != 1 {
		return s, fmt.Errorf("unsupported Arto install record version %d", s.Version)
	}
	return s, nil
}

func (s state) save(root string) error {
	file := filepath.Join(root, "install.json")
	if s.Current == nil && s.Pending == nil {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return syncDir(root)
	}
	s.Version = 1
	f, err := os.CreateTemp(root, ".record-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := errors.Join(enc.Encode(s), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), file); err != nil {
		return err
	}
	return syncDir(root)
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func (l layout) checkLink() error {
	if err := installDir(filepath.Dir(l.link), false); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	target, err := os.Readlink(l.link)
	if errors.Is(err, fs.ErrNotExist) || err == nil && target == l.cli {
		return nil
	}
	return fmt.Errorf("refusing foreign PATH entry %s. Move it before continuing", l.link)
}

func (l layout) publishLink() error {
	if err := installDir(filepath.Dir(l.link), true); err != nil {
		return err
	}
	if err := os.Symlink(l.cli, l.link); errors.Is(err, fs.ErrExist) {
		return l.checkLink()
	} else if err != nil {
		return err
	}
	return syncDir(filepath.Dir(l.link))
}

func (l layout) removeLink() error {
	if err := installDir(filepath.Dir(l.link), false); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	target, err := os.Readlink(l.link)
	if err != nil || target != l.cli {
		return nil
	}
	if err := os.Remove(l.link); err != nil {
		return err
	}
	return syncDir(filepath.Dir(l.link))
}

// appDigest fingerprints the installed tree, including any signature written
// during staging. Symlinks and special files never belong to that tree.
func appDigest(root string, syncFiles bool) (string, error) {
	if info, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", fmt.Errorf("refusing non-directory application at %s", root)
	}
	h := sha256.New()
	var dirs []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		mode := info.Mode()
		if fileOwner(info) != os.Geteuid() || mode.Perm()&0o022 != 0 ||
			!mode.IsDir() && (!mode.IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1) {
			return fmt.Errorf("refusing unexpected application member %s", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%q %o\n", rel, mode)
		if entry.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		actual, err := f.Stat()
		if err != nil || !os.SameFile(info, actual) {
			_ = f.Close()
			return fmt.Errorf("application member changed during verification: %s", path)
		}
		member := sha256.New()
		_, err = io.Copy(member, f)
		if syncFiles {
			err = errors.Join(err, f.Sync())
		}
		fmt.Fprintf(h, "%x\n", member.Sum(nil))
		return errors.Join(err, f.Close())
	})
	if syncFiles && err == nil {
		for i := len(dirs) - 1; i >= 0; i-- {
			if err := syncDir(dirs[i]); err != nil {
				return "", err
			}
		}
	}
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func validDigest(value string) bool {
	_, err := hex.DecodeString(value)
	return len(value) == 64 && err == nil
}

func ownedStage(name string) bool {
	return strings.HasPrefix(name, ".arto-activation-") && filepath.Base(name) == name
}
