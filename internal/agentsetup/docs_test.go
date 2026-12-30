package agentsetup

import (
	"os"
	"strings"
	"testing"
)

// TestDocsRepeatSetupText checks that the docs repeat the setup text users
// copy verbatim, so a change here fails until the docs follow.
func TestDocsRepeatSetupText(t *testing.T) {
	t.Parallel()
	hosted := HostedMCPCommands("https://<host>/mcp")
	local := LocalMCPCommands(StableCLI)
	docs := map[string][]string{
		"site/src/pages/docs/agents.mdx": {
			SkillCommand, SkillUpdateCommand, LocalSnippet(StableCLI), HostedSnippet(),
			local[0].Command, local[1].Command, hosted[0].Command, hosted[1].Command,
		},
		"README.md":       {SkillCommand},
		"docs/plugins.md": {SkillCommand, HostedSnippet()},
	}
	for doc, texts := range docs {
		b, err := os.ReadFile("../../" + doc)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range texts {
			if !strings.Contains(string(b), text) {
				t.Errorf("%s does not repeat:\n%s", doc, text)
			}
		}
	}
}
