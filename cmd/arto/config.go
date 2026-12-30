package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/flexdinesh/arto/internal/app"
	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/localservice"
)

const configUsage = `Configuration:
  arto -config PATH                serve the deployed web app from a TOML file
  arto config check [-config PATH] print the resolved configuration, secrets redacted
                                   (default: the local service's <data dir>/config.toml)`

// loadDeployed parses the deployed web app's arguments (-config is the
// only flag) and loads its configuration. ok is false when the caller
// should exit with code.
func loadDeployed(args []string, stderr io.Writer) (cfg config.Config, code int, ok bool) {
	flags := flag.NewFlagSet(identity, flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("config", "", "TOML configuration file (required; see docs/storage.md#configuration-reference)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return config.Config{}, 0, false
		}
		return config.Config{}, 2, false
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "arto: unexpected arguments %q; settings live in the -config file\n", flags.Args())
		return config.Config{}, 2, false
	}
	if *path == "" {
		fmt.Fprintln(stderr, "arto: -config PATH is required: the deployed web app reads its settings from a TOML file (see docs/storage.md#configuration-reference); run the local app with arto service run")
		return config.Config{}, 2, false
	}
	cfg, err := config.Load(*path, config.Options{DefaultMode: config.ModeDeployed, LookupEnv: os.LookupEnv})
	if err != nil {
		fmt.Fprintln(stderr, "arto:", err)
		return config.Config{}, 2, false
	}
	return cfg, 0, true
}

// runConfig handles `arto config check [-config PATH]`.
func runConfig(args []string, stdout, stderr io.Writer, dataDir func() (string, error)) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stderr, configUsage)
		return 0
	}
	if args[0] != "check" {
		fmt.Fprintf(stderr, "arto: unknown config command %q; see arto config help\n", args[0])
		return 2
	}
	flags := flag.NewFlagSet("arto config check", flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("config", "", "check this file (mode defaults to deployed) instead of the local service's config.toml")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		fmt.Fprintln(stderr, "arto: unexpected arguments:", flags.Args())
		return 2
	}
	var cfg config.Config
	note := ""
	if *path != "" {
		var err error
		if cfg, err = config.Load(*path, config.Options{DefaultMode: config.ModeDeployed, LookupEnv: os.LookupEnv}); err != nil {
			fmt.Fprintln(stderr, "arto:", err)
			return 1
		}
	} else {
		dir, err := dataDir()
		if err != nil {
			fmt.Fprintln(stderr, "arto:", err)
			return 1
		}
		var exists bool
		if cfg, exists, err = config.ReadLocal(dir, os.LookupEnv); err != nil {
			fmt.Fprintln(stderr, "arto:", err)
			return 1
		}
		if !exists {
			note = "# Not written yet: the local service writes these defaults on its first start.\n"
		}
	}
	// The local service's file must suit the local service; another file
	// is checked against the entry point its mode selects.
	check := app.CheckDeployed
	if *path == "" || cfg.Mode == config.ModeLocal {
		check = app.CheckLocal
	}
	if err := check(cfg); err != nil {
		fmt.Fprintln(stderr, "arto:", err)
		return 1
	}
	for _, n := range cfg.Notes {
		note += "# " + n + "\n"
	}
	fmt.Fprintf(stdout, "# %s: valid\n%s%s", cfg.Path, note, cfg.Redacted())
	return 0
}

func localDataDir() (string, error) {
	paths, err := localservice.Resolve(identity)
	if err != nil {
		return "", err
	}
	return paths.DataDir, nil
}
