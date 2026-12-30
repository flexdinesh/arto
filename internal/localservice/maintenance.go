package localservice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Maintenance controls the installed service while the installer holds the
// definition lock. Use it synchronously within the Maintain callback.
type Maintenance struct {
	c                *Controller
	ctx              context.Context
	wasRunning       bool
	managerAvailable bool
	stopped          bool
	started          bool
	dataLock         *os.File
}

// Maintain verifies service ownership before calling apply. The callback can
// record WasRunning durably before Stop quiesces the service and locks its data.
func (c *Controller) Maintain(ctx context.Context, apply func(*Maintenance) error) error {
	if err := c.validate(); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		return errors.New("run local service maintenance as your regular user")
	}
	if !filepath.IsAbs(c.exe) || filepath.Clean(c.exe) != c.exe || strings.ContainsAny(c.exe, "\x00\r\n") {
		return fmt.Errorf("service executable %q must be an absolute installed path", c.exe)
	}
	if err := directory(filepath.Dir(c.paths.Definition), true, false); err != nil {
		return err
	}
	preflight, cancel := context.WithTimeout(ctx, DefaultWait)
	defer cancel()
	commandLock, err := waitLock(preflight, c.paths.Definition+".lock")
	if err != nil {
		return err
	}
	defer commandLock.Close()

	m := &Maintenance{c: c, ctx: ctx}
	defer m.releaseData()
	state, err := m.preflight(preflight)
	if err != nil {
		return err
	}
	m.wasRunning = state.running()
	return apply(m)
}

// WasRunning reports whether the manager owned a running or starting service
// when maintenance began.
func (m *Maintenance) WasRunning() bool { return m.wasRunning }

// ManagerAvailable reports the result of the most recent manager inspection.
func (m *Maintenance) ManagerAvailable() bool { return m.managerAvailable }

// DataLocked reports whether Stop has secured the data for installer changes.
// After a failed Start, check this before restoring the database or executable.
func (m *Maintenance) DataLocked() bool { return m.stopped && m.dataLock != nil }

// UseBuild changes the expected handshake after restoring the previous binary.
func (m *Maintenance) UseBuild(build Build) error {
	if !m.DataLocked() || build.Identity != m.c.build.Identity || build.Protocol < 1 {
		return errors.New("cannot change the expected local service build")
	}
	m.c.build = build
	return nil
}

// Stop stops an owned running instance and secures the data lock even when the
// service was already stopped.
func (m *Maintenance) Stop() error {
	if m.DataLocked() {
		return nil
	}
	if !m.started {
		if err := m.ctx.Err(); err != nil {
			return err
		}
	}
	ctx, cancel := m.operation()
	defer cancel()
	state, err := m.preflight(ctx)
	if err != nil {
		return err
	}
	if !m.managerAvailable && (m.wasRunning || m.started) {
		return errManagerUnavailable
	}
	if state.running() {
		if !m.wasRunning && !m.started {
			return fmt.Errorf("%w: managed service started during maintenance preflight", ErrInUse)
		}
		if err := m.c.stop(ctx, state); err != nil {
			return err
		}
	}
	if m.dataLock == nil {
		m.dataLock, err = waitLock(ctx, m.lockPath())
		if err != nil {
			return err
		}
	}
	m.stopped = true
	m.started = false
	return nil
}

// Register writes the on-demand definition if needed. The executable can be
// activated before Start. Existing equivalent definitions are preserved.
func (m *Maintenance) Register() error {
	ctx, cancel := m.operation()
	defer cancel()
	_, current, err := m.stoppedState(ctx)
	if err != nil {
		return err
	}
	wanted := renderDefinition(m.c.goos, m.c.build.Identity, m.c.exe, m.c.paths)
	created := current.executable == ""
	if created {
		if err := writeDefinition(m.c.paths.Definition, wanted); err != nil {
			return err
		}
	}
	if m.managerAvailable && m.c.goos == "linux" {
		err := m.c.mgr.reload(ctx)
		if err == nil {
			err = m.visible(ctx)
		}
		if err != nil && created {
			onDisk, readErr := readDefinition(m.c.paths)
			if readErr == nil && bytes.Equal(onDisk.content, wanted) {
				cleanup, cancelCleanup := m.operation()
				defer cancelCleanup()
				if removeErr := os.Remove(m.c.paths.Definition); removeErr != nil {
					return errors.Join(err, removeErr)
				}
				return errors.Join(err, m.c.mgr.reload(cleanup))
			}
		}
		return err
	}
	return nil
}

// Remove removes the owned definition while retaining the data lock.
func (m *Maintenance) Remove() error {
	ctx, cancel := m.operation()
	defer cancel()
	state, current, err := m.stoppedState(ctx)
	if err != nil || current.executable == "" {
		return err
	}
	if m.c.goos == "darwin" && state.loaded {
		// Unregister an inactive job retained by launchd after an exit.
		if err := m.c.mgr.stop(ctx); err != nil {
			return err
		}
	}
	if err := os.Remove(m.c.paths.Definition); err != nil {
		return err
	}
	if m.managerAvailable && m.c.goos == "linux" {
		if err := m.c.mgr.reload(ctx); err != nil {
			return errors.Join(err, writeDefinition(m.c.paths.Definition, current.content))
		}
	}
	return nil
}

// Start verifies the installed executable and hands the data lock to the
// service. On failure it cleans up the requested start and attempts to recover
// the data lock so the callback can roll back and start the previous version.
func (m *Maintenance) Start() (Instance, error) {
	ctx, cancel := m.operation()
	defer cancel()
	state, current, err := m.stoppedState(ctx)
	if err != nil {
		return Instance{}, err
	}
	if !m.managerAvailable {
		return Instance{}, errManagerUnavailable
	}
	if current.executable == "" {
		return Instance{}, errors.New("register the installed service before starting it")
	}
	if m.c.goos == "linux" && (state.reload || !state.loaded) {
		if err := m.c.mgr.reload(ctx); err != nil {
			return Instance{}, err
		}
		state, _, err = m.stoppedState(ctx)
		if err != nil {
			return Instance{}, err
		}
		if !state.loaded {
			return Instance{}, m.invisible()
		}
	}
	if err := m.c.checkExecutable(ctx); err != nil {
		return Instance{}, err
	}
	if err := directory(m.c.paths.RuntimeDir, true, true); err != nil {
		return Instance{}, err
	}
	m.releaseData()
	instance, err := m.c.startManaged(ctx, state, m.inspectStart)
	if err == nil {
		m.stopped, m.started = false, true
		return instance, nil
	}
	recovery, cancelRecovery := m.operation()
	defer cancelRecovery()
	m.dataLock, err = recoverLock(recovery, m.lockPath(), err)
	return Instance{}, err
}

func recoverLock(ctx context.Context, path string, startErr error) (*os.File, error) {
	dataLock, err := waitLock(ctx, path)
	if err != nil {
		return nil, errors.Join(startErr, fmt.Errorf("reacquire service data lock after failed start: %w", err))
	}
	return dataLock, startErr
}

// Once maintenance stops the service, cancellation of the initiating command
// must leave the callback able to finish activation or roll back.
func (m *Maintenance) operation() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(m.ctx), DefaultWait)
}

func (m *Maintenance) lockPath() string { return filepath.Join(m.c.paths.DataDir, "data.lock") }

func (m *Maintenance) releaseData() {
	if m.dataLock != nil {
		_ = m.dataLock.Close()
		m.dataLock = nil
	}
}

func (m *Maintenance) preflight(ctx context.Context) (managedState, error) {
	state, _, err := m.inspect(ctx)
	if err != nil {
		return state, err
	}
	if m.dataLock == nil {
		if err := directory(m.c.paths.DataDir, true, true); err != nil {
			return state, err
		}
		m.dataLock, err = lock(m.lockPath())
		if err != nil && (!state.running() || !errors.Is(err, ErrInUse)) {
			return state, err
		}
	}
	instance, err := probe(ctx, m.c.paths, m.c.build)
	if errors.Is(err, errOffline) && m.dataLock != nil {
		return state, nil
	}
	// An older protocol may be running during an upgrade. The handshake must
	// still identify the process, installation and data bound to the manager.
	if instance.ID != "" && (err == nil || errors.Is(err, ErrIncompatible)) &&
		state.running() && state.pid == instance.PID && instance.Managed &&
		instance.Identity == m.c.build.Identity && instance.DataDir == m.c.paths.DataDir {
		return state, nil
	}
	if err == nil || errors.Is(err, errOffline) || errors.Is(err, ErrIncompatible) {
		return state, fmt.Errorf("%w: cannot attribute the local service or data lock to the user manager", ErrInUse)
	}
	return state, err
}

func (s managedState) running() bool { return s.active || s.pid > 0 }

func (m *Maintenance) stoppedState(ctx context.Context) (managedState, definition, error) {
	if !m.DataLocked() {
		return managedState{}, definition{}, errors.New("stop the local service and secure the data lock before changing the installation")
	}
	state, current, err := m.inspect(ctx)
	if err == nil && state.running() {
		err = fmt.Errorf("%w: managed service started during maintenance", ErrInUse)
	}
	return state, current, err
}

func (m *Maintenance) inspect(ctx context.Context) (managedState, definition, error) {
	c := m.c
	current, err := readDefinition(c.paths)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return managedState{}, definition{}, err
	}
	if current.executable != "" &&
		(!bytes.Equal(current.content, renderDefinition(c.goos, c.build.Identity, current.executable, c.paths)) ||
			(current.executable != c.exe && !ownedExecutableLink(current.executable, c.exe))) {
		return managedState{}, definition{}, fmt.Errorf("refusing service definition %s that differs from this installation", c.paths.Definition)
	}
	state, err := c.mgr.inspect(ctx)
	m.managerAvailable = err == nil
	if errors.Is(err, errManagerUnavailable) {
		return managedState{}, current, nil
	}
	if err != nil {
		return managedState{}, definition{}, fmt.Errorf("inspect user service manager: %w", err)
	}
	if c.goos == "linux" && current.executable == "" && state.loaded && state.path == c.paths.Definition &&
		state.reload && !state.running() && state.overrides == "" && !strings.HasPrefix(state.unitFile, "enabled") {
		// An interrupted uninstall can leave systemd caching a removed,
		// stopped fragment. Reload before treating it as a collision.
		if err := c.mgr.reload(ctx); err != nil {
			return state, current, err
		}
		state, err = c.mgr.inspect(ctx)
		if err != nil {
			return state, current, err
		}
	}
	if (state.loaded || state.running()) && (state.path != c.paths.Definition || current.executable == "") {
		return state, current, fmt.Errorf("refusing foreign or shadowed service (manager path %q, expected %q)", state.path, c.paths.Definition)
	}
	if state.overrides != "" || strings.HasPrefix(state.unitFile, "enabled") {
		return state, current, fmt.Errorf("refusing service with systemd overrides or login startup (%s %s)", state.overrides, state.unitFile)
	}
	if state.running() && state.reload {
		return state, current, errors.New("refusing running service whose loaded systemd definition differs from disk")
	}
	if c.goos == "darwin" && state.loaded &&
		(state.program != current.executable || !slices.Equal(state.args, managerArgs(current.executable, c.paths))) {
		return state, current, errors.New("refusing launchd service whose loaded executable or arguments differ from disk")
	}
	return state, current, nil
}

func ownedExecutableLink(path, executable string) bool {
	if filepath.Clean(path) != path || strings.ContainsAny(path, "\x00\r\n") ||
		directory(filepath.Dir(path), false, false) != nil {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 || owner(info) != os.Geteuid() {
		return false
	}
	target, err := os.Readlink(path)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		// Cleaning interior ".." would skip any symlinks the kernel traverses
		// before that component. Permit only an already-clean relative target.
		if filepath.Clean(target) != target {
			return false
		}
		target = filepath.Join(filepath.Dir(path), target)
	}
	return target == executable
}

func (m *Maintenance) inspectStart(ctx context.Context) (managedState, error) {
	state, _, err := m.inspect(ctx)
	if err == nil && !m.managerAvailable {
		err = errManagerUnavailable
	}
	return state, err
}

func (m *Maintenance) visible(ctx context.Context) error {
	state, err := m.inspectStart(ctx)
	if err == nil && !state.loaded {
		err = m.invisible()
	}
	return err
}

func (m *Maintenance) invisible() error {
	return fmt.Errorf("systemd user manager cannot see %s; check its XDG_CONFIG_HOME", m.c.paths.Definition)
}
