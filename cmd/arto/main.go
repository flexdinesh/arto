// Command arto serves the arto web app (library, artifacts, settings) and its
// MCP endpoint.
//
//	arto -config PATH  serve
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/flexdinesh/arto/internal/app"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return dispatch(ctx, args)
}

// dispatch owns top-level commands. Unclaimed arguments go to the deployed
// server, whose only flag is -config.
func dispatch(ctx context.Context, args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "version":
			return runVersion(args[1:])
		case "service":
			return runService(ctx, args[1:], openLocalProduct)
		case "setup":
			return runSetup(args[1:], os.Stdout, os.Stderr, identity)
		case "auth":
			return runHostedAuth(ctx, args[1:])
		case "config":
			return runConfig(args[1:], os.Stdout, os.Stderr, localDataDir)
		case "install", "update", "uninstall":
			return runInstall(ctx, args[0], args[1:])
		case "guide", "persona", "artifact", "group", "image", "mcp":
			return runAgent(ctx, args)
		case "-h", "--help":
			fmt.Fprint(os.Stderr, agentUsage)
			fmt.Fprintln(os.Stderr, setupUsage)
			fmt.Fprint(os.Stderr, hostedAuthUsage)
			fmt.Fprint(os.Stderr, installUsage)
			fmt.Fprintln(os.Stderr, configUsage)
		}
	}
	return runDeployed(ctx, args)
}

func runDeployed(ctx context.Context, args []string) int {
	cfg, code, ok := loadDeployed(args, os.Stderr)
	if !ok {
		return code
	}

	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.SlogLevel()}))
	logger.Info("starting arto", "version", version)
	for _, note := range cfg.Notes {
		logger.Warn(note)
	}

	a, err := app.New(ctx, cfg, version, logger)
	if err != nil {
		logger.Error("startup failed", "err", err)
		return 1
	}
	if err := a.Run(ctx); err != nil {
		logger.Error("server stopped", "err", err)
		return 1
	}
	logger.Info("stopped")
	return 0
}
