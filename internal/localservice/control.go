package localservice

import (
	"bytes"
	"context"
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
	"time"
)

const DefaultWait = 20 * time.Second

type Status struct {
	Build    Build     `json:"build"`
	Paths    Paths     `json:"paths"`
	Socket   string    `json:"socket"`
	State    string    `json:"state"`
	Instance *Instance `json:"instance,omitempty"`
	Problem  string    `json:"problem,omitempty"`
}

// Controller is shared by the service commands, desktop and agent clients.
// The executable is used only when starting or replacing a managed definition.
type Controller struct {
	paths Paths
	build Build
	exe   string
	goos  string
	mgr   manager
}

func NewController(paths Paths, build Build, executable string) *Controller {
	return &Controller{paths: paths, build: build, exe: executable, goos: runtime.GOOS, mgr: newManager(paths, build.Identity)}
}

// Executable preserves an absolute invocation symlink when it identifies this
// binary, so a package manager can replace the binary behind that link.
func Executable(argv0 string) (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	if filepath.IsAbs(argv0) {
		if sameExecutable(path, argv0) {
			return filepath.Clean(argv0), nil
		}
	}
	return path, nil
}

func sameExecutable(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

func (c *Controller) checkExecutable(ctx context.Context) error {
	exe := c.exe
	if !filepath.IsAbs(exe) || strings.ContainsAny(exe, "\x00\r\n") {
		return fmt.Errorf("service executable %q must be an absolute installed path", exe)
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return fmt.Errorf("resolve installed Arto executable %q: %w", exe, err)
	}
	if strings.Contains(resolved, "/go-build") || strings.Contains(resolved, "/AppTranslocation/") {
		return fmt.Errorf("install Arto at a persistent path before starting its service (%s)", exe)
	}
	if err := directory(filepath.Dir(resolved), false, false); err != nil {
		return err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 || info.Mode().Perm()&0o022 != 0 || (owner(info) != os.Geteuid() && owner(info) != 0) {
		return fmt.Errorf("unsafe installed executable %q", exe)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "version", "--json").Output()
	if err != nil {
		return fmt.Errorf("check installed Arto executable %s: %w", exe, err)
	}
	var build Build
	if err := json.Unmarshal(out, &build); err != nil || build.Identity != c.build.Identity || build.Protocol != c.build.Protocol || build.Version == "" {
		return fmt.Errorf("executable %s must report identity %s and local protocol %d", exe, c.build.Identity, c.build.Protocol)
	}
	return nil
}

func (c *Controller) validate() error {
	if err := c.paths.validate(); err != nil {
		return err
	}
	if !validIdentity(c.build.Identity) || !filepath.IsAbs(c.paths.Definition) || filepath.Clean(c.paths.Definition) != c.paths.Definition {
		return errors.New("invalid local service identity or definition path")
	}
	return nil
}

func (c *Controller) Status(ctx context.Context) Status {
	status := Status{Build: c.build, Paths: c.paths, Socket: c.paths.Socket(), State: "stopped"}
	if err := c.validate(); err != nil {
		status.State, status.Problem = "unavailable", err.Error()
		return status
	}
	instance, err := probe(ctx, c.paths, c.build)
	if instance.ID != "" {
		status.Instance = &instance
	}
	switch {
	case err == nil:
		status.State = "ready"
	case !errors.Is(err, errOffline):
		status.State, status.Problem = "unavailable", err.Error()
	default:
		ctx, cancel := context.WithTimeout(ctx, probeLimit)
		defer cancel()
		state, err := c.inspect(ctx)
		if err != nil {
			status.State, status.Problem = "unavailable", err.Error()
		} else if state.failed {
			status.State, status.Problem = "failed", c.failure(state, 0).Error()
		} else if state.active {
			status.State = "starting"
		}
	}
	return status
}

// Ensure returns an existing compatible instance or starts the managed
// service. Cancellation rolls back a start requested by this call.
func (c *Controller) Ensure(ctx context.Context) (Instance, error) {
	return c.change(ctx, "start")
}

func (c *Controller) Restart(ctx context.Context) (Instance, error) {
	return c.change(ctx, "restart")
}

func (c *Controller) Stop(ctx context.Context) error {
	_, err := c.change(ctx, "stop")
	return err
}

// Uninstall removes the managed definition and preserves durable data.
func (c *Controller) Uninstall(ctx context.Context) error {
	_, err := c.change(ctx, "uninstall")
	return err
}

func (c *Controller) change(ctx context.Context, operation string) (Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultWait)
	defer cancel()
	if err := c.validate(); err != nil {
		return Instance{}, err
	}
	if os.Geteuid() == 0 {
		return Instance{}, errors.New("run the per-user service command as your regular user")
	}
	if operation == "start" {
		instance, err := probe(ctx, c.paths, c.build)
		if err == nil || !errors.Is(err, errOffline) {
			return instance, err
		}
	}
	if err := directory(filepath.Dir(c.paths.Definition), true, false); err != nil {
		return Instance{}, err
	}
	commandLock, err := waitLock(ctx, c.paths.Definition+".lock")
	if err != nil {
		return Instance{}, err
	}
	defer commandLock.Close()

	if operation == "start" {
		instance, err := probe(ctx, c.paths, c.build)
		if err == nil || !errors.Is(err, errOffline) {
			return instance, err
		}
	}
	state, err := c.inspect(ctx)
	if err != nil {
		return Instance{}, err
	}
	if operation != "start" {
		if operation == "restart" {
			if err := c.checkExecutable(ctx); err != nil {
				return Instance{}, err
			}
		}
		if err := c.stop(ctx, state); err != nil {
			return Instance{}, err
		}
		switch operation {
		case "stop":
			return Instance{}, nil
		case "uninstall":
			_, err := readDefinition(c.paths)
			if errors.Is(err, fs.ErrNotExist) {
				return Instance{}, nil
			}
			if err != nil {
				return Instance{}, err
			}
			if err := os.Remove(c.paths.Definition); err != nil {
				return Instance{}, err
			}
			return Instance{}, c.mgr.reload(ctx)
		}
		state, err = c.inspect(ctx)
		if err != nil {
			return Instance{}, err
		}
	}
	return c.start(ctx, state, operation == "restart")
}

func (c *Controller) inspect(ctx context.Context) (managedState, error) {
	_, defErr := readDefinition(c.paths)
	if defErr != nil && !errors.Is(defErr, fs.ErrNotExist) {
		return managedState{}, defErr
	}
	state, err := c.mgr.inspect(ctx)
	if err != nil {
		return state, fmt.Errorf("user service manager unavailable: %w; use arto service run for foreground diagnosis", err)
	}
	if state.loaded && (state.path != c.paths.Definition || defErr != nil) {
		return state, fmt.Errorf("refusing foreign or shadowed service (manager path %q, expected %q)", state.path, c.paths.Definition)
	}
	if state.overrides != "" {
		return state, fmt.Errorf("refusing service with systemd overrides at %s", state.overrides)
	}
	return state, nil
}

func (c *Controller) stop(ctx context.Context, state managedState) error {
	if !state.loaded {
		return nil
	}
	if err := c.mgr.stop(ctx); err != nil {
		return err
	}
	if !state.active && state.pid == 0 {
		return nil
	}
	if err := directory(c.paths.RuntimeDir, false, true); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	socketLock, err := waitLock(ctx, filepath.Join(c.paths.RuntimeDir, "socket.lock"))
	if err != nil {
		return err
	}
	defer socketLock.Close()
	return clearStale(ctx, c.paths.Socket())
}

func (c *Controller) start(ctx context.Context, state managedState, replace bool) (Instance, error) {
	if state.active && !state.failed {
		return c.waitReady(ctx, state, c.logOffset(), c.inspect)
	}
	// Detect a foreground startup holding either lock even if it has not
	// reached listen yet. The server takes both locks again in its process.
	if err := directory(c.paths.DataDir, true, true); err != nil {
		return Instance{}, err
	}
	if err := directory(c.paths.RuntimeDir, true, true); err != nil {
		return Instance{}, err
	}
	if err := c.checkAvailable(); err != nil {
		return Instance{}, err
	}
	if err := c.checkExecutable(ctx); err != nil {
		return Instance{}, err
	}
	wanted := renderDefinition(c.goos, c.build.Identity, c.exe, c.paths)
	current, err := readDefinition(c.paths)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return Instance{}, err
	}
	changed := missing || !bytes.Equal(current.content, wanted)
	if changed && !missing && !replace {
		existing := renderDefinition(c.goos, c.build.Identity, current.executable, c.paths)
		if !bytes.Equal(current.content, existing) || !sameExecutable(current.executable, c.exe) {
			return Instance{}, fmt.Errorf("service definition %s differs from this installation; run %s service restart to update it", c.paths.Definition, c.build.Identity)
		}
		// A CLI symlink and the desktop's bundled path can be the same file.
		changed = false
	}
	if changed {
		if err := writeDefinition(c.paths.Definition, wanted); err != nil {
			return Instance{}, err
		}
	}
	if changed || state.reload || c.goos == "linux" && !state.loaded {
		if err := c.mgr.reload(ctx); err != nil {
			return Instance{}, err
		}
		state, err = c.inspect(ctx)
		if err != nil {
			return Instance{}, err
		}
	}
	if c.goos == "linux" && !state.loaded {
		return Instance{}, fmt.Errorf("systemd user manager cannot see %s; check its XDG_CONFIG_HOME", c.paths.Definition)
	}
	return c.startManaged(ctx, state, c.inspect)
}

func (c *Controller) startManaged(ctx context.Context, state managedState, inspect func(context.Context) (managedState, error)) (Instance, error) {
	offset := c.logOffset()
	err := c.mgr.start(ctx, state)
	if err == nil {
		var instance Instance
		instance, err = c.waitReady(ctx, state, offset, inspect)
		if err == nil {
			return instance, nil
		}
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout+2*time.Second)
	defer cancel()
	owned, inspectErr := inspect(cleanup)
	if inspectErr != nil {
		return Instance{}, errors.Join(err, fmt.Errorf("check failed start before cleanup: %w", inspectErr))
	}
	if stopErr := c.stop(cleanup, owned); stopErr != nil {
		return Instance{}, errors.Join(err, fmt.Errorf("clean up failed start: %w", stopErr))
	}
	return Instance{}, err
}

func (c *Controller) checkAvailable() error {
	f, err := lock(filepath.Join(c.paths.DataDir, "data.lock"))
	if err != nil {
		return err
	}
	defer f.Close()
	f2, err := lock(filepath.Join(c.paths.RuntimeDir, "socket.lock"))
	if err != nil {
		return err
	}
	return f2.Close()
}

func (c *Controller) waitReady(ctx context.Context, before managedState, offset int64, inspect func(context.Context) (managedState, error)) (Instance, error) {
	for {
		state, err := inspect(ctx)
		if err != nil {
			return Instance{}, err
		}
		instance, err := probe(ctx, c.paths, c.build)
		if err == nil {
			if !instance.Managed || state.pid != 0 && state.pid != instance.PID {
				return Instance{}, fmt.Errorf("%w: process %d at %s is not the managed service", ErrInUse, instance.PID, c.paths.Socket())
			}
			if state.pid == instance.PID {
				return instance, nil
			}
		} else if !errors.Is(err, errOffline) {
			return Instance{}, err
		}
		if state.failed && (c.goos != "darwin" || state.runs > before.runs) {
			return Instance{}, c.failure(state, offset)
		}
		if err := pause(ctx); err != nil {
			return Instance{}, fmt.Errorf("wait for readiness at %s: %w; %w", c.paths.Socket(), err, c.failure(state, offset))
		}
	}
}

func (p Paths) OpenLog() (*os.File, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	if err := directory(p.DataDir, true, true); err != nil {
		return nil, err
	}
	return openPrivate(p.log(), os.O_CREATE|os.O_WRONLY|os.O_APPEND)
}

func (c *Controller) logOffset() int64 {
	info, err := os.Lstat(c.paths.log())
	if err == nil && privateFile(info) {
		return info.Size()
	}
	return 0
}

func (c *Controller) failure(state managedState, offset int64) error {
	if err := directory(c.paths.DataDir, false, true); err == nil {
		if f, err := openPrivate(c.paths.log(), os.O_RDONLY); err == nil {
			defer f.Close()
			if info, err := f.Stat(); err == nil {
				if _, err := f.Seek(max(offset, info.Size()-4096), io.SeekStart); err == nil {
					tail, _ := io.ReadAll(io.LimitReader(f, 4096))
					if detail := strings.TrimSpace(string(tail)); detail != "" {
						return fmt.Errorf("service failed (%s); %s:\n%s", state.details, c.paths.log(), detail)
					}
				}
			}
		}
	}
	return fmt.Errorf("service is not ready (%s); inspect %s or run %s service run in the foreground", state.details, c.paths.log(), c.build.Identity)
}

func waitLock(ctx context.Context, path string) (*os.File, error) {
	for {
		f, err := lock(path)
		if !errors.Is(err, ErrInUse) {
			return f, err
		}
		if err := pause(ctx); err != nil {
			return nil, fmt.Errorf("wait for %s: %w", path, err)
		}
	}
}

func pause(ctx context.Context) error {
	timer := time.NewTimer(pollDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
