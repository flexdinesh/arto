package localservice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// DesktopHeader marks settings requests forwarded by the native webview
// bridge on the per-user Unix socket.
const DesktopHeader = "X-Arto-Desktop"

// InstallRoot is the per-user root for the script install's executable state.
func InstallRoot(home, id string) string { return filepath.Join(home, ".local", "lib", id) }

// DesktopAppPath returns the script-installed desktop's stable location.
func DesktopAppPath(home, id string) string {
	if runtime.GOOS == "darwin" {
		name := "Arto.app"
		if id == "arto-dev" {
			name = "Arto Dev.app"
		}
		return filepath.Join(home, "Applications", name)
	}
	return filepath.Join(InstallRoot(home, id), "app")
}

// LockInstalledDesktop holds a shared lock for the lifetime of the installed
// desktop. Unpacked and development shells run independently of this install.
func LockInstalledDesktop(id string) (*os.File, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	app := DesktopAppPath(home, id)
	if runtime.GOOS == "darwin" {
		app = filepath.Join(app, "Contents", "MacOS")
	}
	want := filepath.Join(app, id+"-desktop")
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	invoked, _ := filepath.Abs(os.Args[0])
	if exe != want && invoked != want && !sameExecutable(exe, want) {
		return nil, nil
	}
	f, err := desktopLock(home, id, syscall.LOCK_SH)
	if err != nil {
		return nil, err
	}
	if !sameExecutable(exe, want) {
		_ = f.Close()
		return nil, errors.New("open Arto again to use the freshly installed version")
	}
	return f, nil
}

// LockDesktopInstall excludes installed desktop processes during activation.
func LockDesktopInstall(home, id string) (*os.File, error) {
	return desktopLock(home, id, syscall.LOCK_EX)
}

func desktopLock(home, id string, kind int) (*os.File, error) {
	root := InstallRoot(home, id)
	if err := directory(root, false, true); err != nil {
		return nil, err
	}
	f, err := openPrivate(filepath.Join(root, "desktop.lock"), os.O_CREATE|os.O_RDWR)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), kind|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			if kind == syscall.LOCK_EX {
				return nil, errors.New("quit the Arto desktop, then retry the installation command")
			}
			return nil, errors.New("installation is in progress, open Arto again when it finishes")
		}
		return nil, fmt.Errorf("lock the Arto desktop: %w", err)
	}
	return f, nil
}
