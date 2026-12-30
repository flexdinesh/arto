package localservice

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	Protocol    = 2
	Origin      = "http://arto.local"
	readyPath   = "/__arto/ready"
	probeLimit  = 500 * time.Millisecond
	pollDelay   = 100 * time.Millisecond
	stopTimeout = 8 * time.Second
)

var (
	ErrInUse        = errors.New("local service is already in use")
	ErrIncompatible = errors.New("incompatible Arto local service")
	errOffline      = errors.New("local service is not listening")
)

// Build is the identity of a CLI or server. Only Protocol determines wire
// compatibility, so builds can be upgraded without needless service restarts.
type Build struct {
	Identity string `json:"identity"`
	Version  string `json:"version"`
	Commit   string `json:"commit,omitempty"`
	Protocol int    `json:"protocol"`
}

type Instance struct {
	Build
	PID     int    `json:"pid"`
	ID      string `json:"instanceId"`
	Managed bool   `json:"managed"`
	DataDir string `json:"dataDir"`
}

// OpenProduct initializes the local handler while the launcher owns the data
// lock. Its cleanup runs even when initialization fails or is cancelled.
type OpenProduct func(context.Context, Paths) (http.Handler, func(), error)

func lock(path string) (*os.File, error) {
	f, err := openPrivate(path, os.O_CREATE|os.O_RDWR)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: %s", ErrInUse, path)
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return f, nil
}

func socketInfo(path string) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().Type() != fs.ModeSocket || info.Mode().Perm() != 0o600 || owner(info) != os.Geteuid() {
		return nil, fmt.Errorf("refusing unsafe socket path %q", path)
	}
	return info, nil
}

func removeIfSame(path string, original fs.FileInfo) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(original, info) {
		return fmt.Errorf("socket path %q was replaced", path)
	}
	return os.Remove(path)
}

func clearStale(ctx context.Context, path string) error {
	return clearSocket(ctx, path, true)
}

func clearSocket(ctx context.Context, path string, published bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode().Type() != fs.ModeSocket || owner(info) != os.Geteuid() || published && info.Mode().Perm() != 0o600 {
		return fmt.Errorf("refusing unsafe socket path %q", path)
	}
	probe, cancel := context.WithTimeout(ctx, probeLimit)
	defer cancel()
	var dial net.Dialer
	conn, err := dial.DialContext(probe, "unix", path)
	if err == nil {
		_ = conn.Close()
		return fmt.Errorf("%w: a process is listening at %s", ErrInUse, path)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return fmt.Errorf("cannot establish whether %s is stale: %w", path, err)
	}
	return removeIfSame(path, info)
}

// Serve runs a single foreground or manager-owned instance until cancellation.
// It reports readiness only after the product factory returns successfully.
func Serve(ctx context.Context, paths Paths, build Build, managed bool, open OpenProduct) error {
	if err := paths.validate(); err != nil {
		return err
	}
	for _, path := range []string{paths.DataDir, paths.RuntimeDir} {
		if err := directory(path, true, true); err != nil {
			return err
		}
	}
	dataLock, err := lock(filepath.Join(paths.DataDir, "data.lock"))
	if err != nil {
		return err
	}
	defer dataLock.Close()
	socketLock, err := lock(filepath.Join(paths.RuntimeDir, "socket.lock"))
	if err != nil {
		return err
	}
	defer socketLock.Close()
	path := paths.Socket()
	if err := clearStale(ctx, path); err != nil {
		return err
	}
	binding := filepath.Join(paths.RuntimeDir, ".binding")
	if err := clearSocket(ctx, binding, false); err != nil {
		return err
	}

	handler, closeProduct, err := open(ctx, paths)
	if closeProduct != nil {
		defer closeProduct()
	}
	if err != nil {
		return fmt.Errorf("initialize local product: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if handler == nil {
		return errors.New("local product supplied no HTTP handler")
	}

	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: binding, Net: "unix"})
	if err != nil {
		return fmt.Errorf("listen on %s: %w", path, err)
	}
	listener.SetUnlinkOnClose(false)
	defer listener.Close()
	info, err := os.Lstat(binding)
	if err != nil {
		return err
	}
	defer removeIfSame(binding, info)
	if err := os.Chmod(binding, 0o600); err != nil {
		return err
	}
	// Publish only after setting the mode and preserve any file that appeared
	// at the public name while the product was initializing.
	if err := publishSocket(binding, path); err != nil {
		return fmt.Errorf("publish socket %s: %w", path, err)
	}
	defer removeIfSame(path, info)

	instance := Instance{Build: build, PID: os.Getpid(), ID: rand.Text(), Managed: managed, DataDir: paths.DataDir}
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == readyPath {
				if r.Method != http.MethodGet {
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				_ = json.NewEncoder(w).Encode(instance)
				return
			}
			handler.ServeHTTP(w, r)
		}),
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), stopTimeout)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
		<-done
		return nil
	}
}

// HTTPClient connects only to the verified private Unix socket. Call Ensure
// first when the caller needs the manager to start a missing service.
func HTTPClient(paths Paths) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				if err := directory(paths.RuntimeDir, false, true); err != nil {
					return nil, err
				}
				if _, err := socketInfo(paths.Socket()); err != nil {
					return nil, err
				}
				var dial net.Dialer
				return dial.DialContext(ctx, "unix", paths.Socket())
			},
			IdleConnTimeout: 30 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func probe(ctx context.Context, paths Paths, build Build) (Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, probeLimit)
	defer cancel()
	client := HTTPClient(paths)
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Origin+readyPath, nil)
	if err != nil {
		return Instance{}, err
	}
	resp, err := client.Do(req)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return Instance{}, errOffline
	}
	if err != nil {
		return Instance{}, fmt.Errorf("probe %s: %w", paths.Socket(), err)
	}
	defer resp.Body.Close()
	var instance Instance
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK || decoder.Decode(&instance) != nil || instance.PID <= 0 || instance.ID == "" || instance.Version == "" {
		return Instance{}, fmt.Errorf("%w at %s: missing readiness handshake", ErrIncompatible, paths.Socket())
	}
	if instance.Protocol != build.Protocol || instance.Identity != build.Identity || instance.DataDir != paths.DataDir {
		return instance, fmt.Errorf("%w at %s: service %s %s protocol %d data %s, client %s %s protocol %d data %s; inspect service status before restarting",
			ErrIncompatible, paths.Socket(), instance.Identity, instance.Version, instance.Protocol, instance.DataDir,
			build.Identity, build.Version, build.Protocol, paths.DataDir)
	}
	return instance, nil
}
