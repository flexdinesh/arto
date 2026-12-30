package agentsetup

import (
	"strings"
	"testing"
)

func TestLocalSnippetNamesOnlyItsInstallation(t *testing.T) {
	t.Parallel()
	stable, dev := LocalSnippet("arto"), LocalSnippet("arto-dev")
	if strings.Contains(stable, "{{") || strings.Contains(dev, "{{") {
		t.Fatal("unreplaced placeholder")
	}
	if !strings.Contains(stable, "`arto guide`") || !strings.Contains(dev, "`arto-dev guide`") {
		t.Fatal("snippet does not name its command")
	}
	if strings.Contains(dev, "`arto ") {
		t.Fatal("dev snippet routes to the stable installation")
	}
	if !strings.HasPrefix(stable, "## Arto\n\nUse the `arto` skill ") || strings.Contains(dev, "`arto` skill") {
		t.Fatal("only the stable snippet should recommend the repo skill")
	}
}

func TestInstallNotice(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, cli string
		updating  bool
		install   bool
		refresh   bool
	}{
		{name: "stable install", cli: "arto", install: true},
		{name: "stable update", cli: "arto", updating: true, install: true, refresh: true},
		{name: "dev update", cli: "arto-dev", updating: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			notice := InstallNotice(tc.cli, tc.updating)
			if strings.Contains(notice, SkillCommand) != tc.install || strings.Contains(notice, SkillUpdateCommand) != tc.refresh {
				t.Errorf("unexpected skill guidance:\n%s", notice)
			}
			for _, c := range LocalMCPCommands(tc.cli) {
				if !strings.Contains(notice, c.Command) {
					t.Errorf("notice lacks %s stdio registration:\n%s", c.Client, notice)
				}
			}
			if !strings.HasSuffix(notice, LocalSnippet(tc.cli)) || !strings.Contains(notice, "`"+tc.cli+" setup agents`") {
				t.Errorf("notice lacks its instructions or how to print them:\n%s", notice)
			}
		})
	}
}

func TestMCPCommandsUseTheirTarget(t *testing.T) {
	t.Parallel()
	for _, c := range LocalMCPCommands("arto-dev") {
		if !strings.Contains(c.Command, "arto-dev-local -- arto-dev mcp") {
			t.Errorf("%s: %q", c.Client, c.Command)
		}
	}
	endpoint := "https://arto.example.com/mcp"
	for _, c := range HostedMCPCommands(endpoint) {
		if !strings.Contains(c.Command, " arto ") || !strings.Contains(c.Command, endpoint) {
			t.Errorf("%s: %q", c.Client, c.Command)
		}
	}
}
