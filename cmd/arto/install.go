package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/flexdinesh/arto/internal/localinstall"
)

const installUsage = `Release installation:
  arto update [--version X.Y.Z | --from DIR]
  arto uninstall
`

func runInstall(ctx context.Context, operation string, args []string) int {
	flags := flag.NewFlagSet(identity+" "+operation, flag.ContinueOnError)
	var opts localinstall.Options
	flags.Usage = func() {
		fmt.Fprint(os.Stderr, installUsage)
		if operation == "install" {
			fmt.Fprintln(os.Stderr, "Use scripts/install.sh to install a verified release.")
		}
		flags.PrintDefaults()
	}
	if operation != "uninstall" {
		flags.StringVar(&opts.From, "from", "", "verified release directory")
		flags.StringVar(&opts.Version, "version", "", "specific stable release version")
	}
	var noSkills bool
	if operation == "install" {
		flags.BoolVar(&opts.Headless, "headless", false, "install without the desktop")
		flags.BoolVar(&noSkills, "no-skills", false, "deprecated: the installer no longer installs skills")
		flags.BoolVar(&opts.Download, "download", false, "fetch the matching desktop asset from the stable release")
		flags.BoolVar(&opts.Update, "update", false, "require an existing install")
	}
	if code, done := parseCommand(flags, args); done {
		return code
	}
	if noSkills {
		fmt.Fprintln(os.Stderr, "arto: --no-skills is deprecated and has no effect; the installer no longer installs skills")
	}
	if operation == "install" && opts.From == "" || operation == "update" && opts.From != "" && opts.Version != "" {
		flags.Usage()
		return 2
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return agentExit(err)
	}
	if opts.From != "" {
		opts.From, err = filepath.Abs(opts.From)
		if err != nil {
			return agentExit(err)
		}
	}
	installer := localinstall.Installer{Home: home, Build: localBuild(), Out: os.Stdout, Err: os.Stderr}
	switch operation {
	case "install":
		err = installer.Install(ctx, opts)
	case "update":
		err = installer.Update(ctx, opts)
	case "uninstall":
		err = installer.Uninstall(ctx)
	}
	return agentExit(err)
}
