package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/app"
	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/desktopnotify"
	"github.com/flexdinesh/arto/internal/localinstall"
	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/mcpserver"
	"github.com/flexdinesh/arto/internal/ui"
)

// Release builds can stamp main.identity and main.commit alongside main.version.
var (
	identity = "arto"
	commit   string
)

func localBuild() localservice.Build {
	revision := commit
	if revision == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					revision = setting.Value
				}
			}
		}
	}
	return localservice.Build{Identity: identity, Version: version, Commit: revision, Protocol: localservice.Protocol}
}

// openLocalProduct runs after the launcher acquires the data lock and before
// it publishes the Unix socket.
func openLocalProduct(ctx context.Context, paths localservice.Paths) (http.Handler, func(), error) {
	cfg, created, err := config.LoadLocal(paths.DataDir, os.LookupEnv)
	if err != nil {
		return nil, nil, err
	}
	if created {
		slog.Info("wrote default configuration", "path", cfg.Path)
	}
	for _, note := range cfg.Notes {
		slog.Warn(note)
	}
	var native desktopnotify.Backend
	desktop, err := localinstall.InstalledNotificationDesktop(localBuild(), paths)
	if err != nil {
		slog.Warn("find installed desktop for notifications", "err", err)
	} else if desktop.Executable != "" {
		native = desktopnotify.NewPlatform(desktopnotify.Installation{
			Identity: identity, Name: desktop.Name, AppID: desktop.AppID, Executable: desktop.Executable, Launcher: desktop.Launcher,
		})
	}
	return app.OpenLocal(ctx, cfg, app.LocalOptions{
		Version: version, Site: ui.Site{Name: identity, BaseURL: localservice.Origin, DevIcon: identity == "arto-dev"}, LinkScheme: identity, Logger: slog.Default(),
		NativeNotifications: native,
		RegisterAgent: func(mux *http.ServeMux, ops *agentops.Service) {
			mcpserver.RegisterLocal(mux, ops, version, slog.Default())
		},
	})
}

// checkLocalConfig validates the local configuration without writing it,
// so start and restart fail before the service manager runs the service.
func checkLocalConfig(paths localservice.Paths) error {
	cfg, _, err := config.ReadLocal(paths.DataDir, os.LookupEnv)
	if err != nil {
		return err
	}
	return app.CheckLocal(cfg)
}

func runVersion(args []string) int {
	flags := flag.NewFlagSet("arto version", flag.ContinueOnError)
	jsonOutput := flags.Bool("json", false, "print build identity as JSON")
	if code, done := parseCommand(flags, args); done {
		return code
	}
	build := localBuild()
	if *jsonOutput {
		_ = json.NewEncoder(os.Stdout).Encode(build)
	} else {
		fmt.Printf("%s %s (local protocol %d)\n", build.Identity, build.Version, build.Protocol)
	}
	return 0
}

func runService(ctx context.Context, args []string, open localservice.OpenProduct) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(os.Stderr, "usage: arto service run|start|status|stop|restart|uninstall")
		return 0
	}
	command := args[0]
	flags := flag.NewFlagSet("arto service "+command, flag.ContinueOnError)
	switch command {
	case "run":
		managed := flags.Bool("managed", false, "run under the user service manager")
		data := flags.String("data-dir", "", "data directory pinned by the service manager")
		runtimeDir := flags.String("runtime-dir", "", "socket directory pinned by the service manager")
		if code, done := parseCommand(flags, args[1:]); done {
			return code
		}
		return serveLocal(ctx, *managed, *data, *runtimeDir, open)
	case "start", "status", "stop", "restart", "uninstall":
	default:
		fmt.Fprintf(os.Stderr, "arto: unknown service command %q; see arto service help\n", command)
		return 2
	}
	jsonOutput := flags.Bool("json", false, "print service state as JSON")
	wait := flags.Duration("wait", localservice.DefaultWait, "maximum time to wait for the service")
	if code, done := parseCommand(flags, args[1:]); done {
		return code
	}
	if *wait <= 0 || *wait > localservice.DefaultWait {
		fmt.Fprintf(os.Stderr, "arto: --wait must be greater than zero and at most %s\n", localservice.DefaultWait)
		return 2
	}

	build := localBuild()
	paths, err := localservice.Resolve(build.Identity)
	if err != nil {
		return printService(localservice.Status{Build: build}, err, *jsonOutput)
	}
	status := localservice.Status{Build: build, Paths: paths, Socket: paths.Socket()}
	exe, err := localservice.Executable(os.Args[0])
	if err != nil {
		return printService(status, err, *jsonOutput)
	}
	ctx, cancel := context.WithTimeout(ctx, *wait)
	defer cancel()
	control := localservice.NewController(paths, build, exe)
	switch command {
	case "status":
		status = control.Status(ctx)
	case "start", "restart":
		if err := checkLocalConfig(paths); err != nil {
			return printService(status, err, *jsonOutput)
		}
		var instance localservice.Instance
		if command == "start" {
			instance, err = control.Ensure(ctx)
		} else {
			instance, err = control.Restart(ctx)
		}
		if err == nil {
			status.State, status.Instance = "ready", &instance
		}
	case "stop":
		err = control.Stop(ctx)
		status.State = "stopped"
	case "uninstall":
		err = control.Uninstall(ctx)
		status.State = "uninstalled"
	}
	return printService(status, err, *jsonOutput)
}

func printService(status localservice.Status, err error, jsonOutput bool) int {
	code := 0
	if err != nil {
		status.State, status.Problem = "failed", err.Error()
	}
	if status.Problem != "" {
		fmt.Fprintln(os.Stderr, "arto:", status.Problem)
		code = 1
	}
	if jsonOutput {
		_ = json.NewEncoder(os.Stdout).Encode(status)
	} else if code == 0 {
		fmt.Printf("%s %s (%s)\n", status.Build.Identity, status.State, status.Socket)
		if status.Instance != nil {
			fmt.Printf("pid %d, version %s, protocol %d\n", status.Instance.PID, status.Instance.Version, status.Instance.Protocol)
		}
	}
	return code
}

func serveLocal(ctx context.Context, managed bool, data, runtimeDir string, open localservice.OpenProduct) int {
	var paths localservice.Paths
	build := localBuild()
	var err error
	switch {
	case managed && data != "" && runtimeDir != "":
		paths = localservice.Paths{DataDir: data, RuntimeDir: runtimeDir}
	case !managed && data == "" && runtimeDir == "":
		paths, err = localservice.Resolve(build.Identity)
	default:
		err = errors.New("--managed requires both --data-dir and --runtime-dir; use service run for foreground diagnosis")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "arto:", err)
		return 2
	}
	if os.Geteuid() == 0 {
		fmt.Fprintln(os.Stderr, "arto: run the per-user service as your regular user")
		return 78
	}
	var stderr io.Writer = os.Stderr
	if managed {
		log, err := paths.OpenLog()
		if err != nil {
			fmt.Fprintln(stderr, "arto: open service log:", err)
			return startupExit()
		}
		defer log.Close()
		stderr = io.MultiWriter(stderr, log)
	}
	if err := localservice.Serve(ctx, paths, build, managed, open); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(stderr, "arto: local service:", err)
		if managed {
			return startupExit()
		}
		return 1
	}
	return 0
}

func startupExit() int {
	// launchd's KeepAlive can filter successful exits, but not specific codes.
	if runtime.GOOS == "darwin" {
		return 0
	}
	return 78
}

func parseCommand(flags *flag.FlagSet, args []string) (int, bool) {
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, true
		}
		return 2, true
	}
	if flags.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "arto: unexpected arguments:", flags.Args())
		return 2, true
	}
	return 0, false
}
