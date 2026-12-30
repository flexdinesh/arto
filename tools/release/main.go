// Command release assembles and verifies local Arto distributions.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/flexdinesh/arto/internal/releaseartifact"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("use build, verify or notices")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	smoke := flags.Bool("smoke", false, "run the native CLI, private service and shell checks")
	switch args[0] {
	case "build":
		out := flags.String("out", "", "new destination directory")
		m := releaseartifact.Manifest{Schema: 1}
		flags.StringVar(&m.Channel, "channel", "", "stable or dev")
		flags.StringVar(&m.Version, "version", "", "version")
		flags.StringVar(&m.Commit, "commit", "", "source revision")
		flags.StringVar(&m.Date, "date", "", "source commit time")
		flags.StringVar(&m.Targets, "targets", "all", "all, linux-amd64, linux-arm64 or darwin")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *out == "" || flags.NArg() != 0 {
			return fmt.Errorf("build needs -out and accepts no positional arguments")
		}
		return build(*out, m, *smoke)
	case "verify":
		all := flags.Bool("all", false, "require the full cross-platform inventory")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return fmt.Errorf("verify needs one asset directory")
		}
		return verify(flags.Arg(0), *all, *smoke)
	case "notices":
		out := flags.String("out", "", "destination file")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *out == "" || flags.NArg() != 1 {
			return fmt.Errorf("notices needs -out and one built arto binary")
		}
		return writeNotices(*out, flags.Arg(0))
	case "offline-exec":
		// Apply the Linux filter before replacing this child process.
		return offlineExec(args[1:])
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
