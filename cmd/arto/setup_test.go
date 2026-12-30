package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/agentsetup"
)

func TestSetupAgentsPrintsOnlyInstructionsToStdout(t *testing.T) {
	t.Parallel()
	for _, cli := range []string{"arto", "arto-dev"} {
		t.Run(cli, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			if code := runSetup([]string{"agents"}, &stdout, &stderr, cli); code != 0 {
				t.Fatalf("setup agents = %d\n%s", code, stderr.String())
			}
			if stdout.String() != agentsetup.LocalSnippet(cli) {
				t.Fatalf("stdout is not exactly the instructions:\n%s", stdout.String())
			}
			if strings.Contains(stderr.String(), agentsetup.SkillCommand) != (cli == "arto") {
				t.Fatalf("unexpected skill guidance on stderr:\n%s", stderr.String())
			}
			for _, c := range agentsetup.LocalMCPCommands(cli) {
				if !strings.Contains(stderr.String(), c.Command) {
					t.Errorf("missing %s registration on stderr:\n%s", c.Client, stderr.String())
				}
			}
		})
	}
}

func TestSetupRejectsOtherArguments(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	if code := runSetup([]string{"skills"}, &stdout, &stderr, "arto"); code != 2 {
		t.Fatalf("setup skills = %d, want 2", code)
	}
	if code := runSetup([]string{"agents", "extra"}, &stdout, &stderr, "arto"); code != 2 {
		t.Fatalf("setup agents with arguments = %d, want 2", code)
	}
}
