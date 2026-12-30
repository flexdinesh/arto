package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/flexdinesh/arto/internal/agentsetup"
)

const setupUsage = `Agent setup
  arto setup agents   print instructions for a global AGENTS.md or CLAUDE.md`

// runSetup prints agent setup for the installation whose command is cli.
// The instructions go to stdout alone so they can be copied to a file;
// the skill and MCP commands go to stderr.
func runSetup(args []string, stdout, stderr io.Writer, cli string) int {
	usage := strings.Replace(setupUsage, "arto", cli, 1)
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Fprintln(stderr, usage)
		return 0
	}
	switch args[0] {
	case "agents":
	case "skills":
		if cli == agentsetup.StableCLI {
			fmt.Fprintln(stderr, "arto setup skills was removed. To install the skill, run "+agentsetup.SkillCommand)
		} else {
			fmt.Fprintf(stderr, "%s setup skills was removed. Run %s setup agents for instructions.\n", cli, cli)
		}
		return 2
	default:
		fmt.Fprintf(stderr, "%s: unknown setup command %q; see %s setup help\n", cli, args[0], cli)
		return 2
	}
	flags := flag.NewFlagSet(cli+" setup agents", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, usage)
		fmt.Fprintf(stderr, "Add or replace the section in your global %s.\n", agentsetup.InstructionFiles)
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return 2
	}
	fmt.Fprint(stdout, agentsetup.LocalSnippet(cli))
	fmt.Fprintf(stderr, "Add or replace the Arto section in your global %s.\n", agentsetup.InstructionFiles)
	if cli == agentsetup.StableCLI {
		fmt.Fprintln(stderr, "Install the arto skill: "+agentsetup.SkillCommand)
	}
	fmt.Fprintln(stderr, "Optional stdio MCP:")
	for _, c := range agentsetup.LocalMCPCommands(cli) {
		fmt.Fprintf(stderr, "  %s: %s\n", c.Client, c.Command)
	}
	return 0
}
