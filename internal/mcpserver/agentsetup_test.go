package mcpserver_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/agentsetup"
)

// The hosted agent instructions name only real MCP tools and fields, so a
// renamed tool or field fails here. TestToolsList keeps the fixture in step
// with the served tools.
func TestHostedInstructionsNameRealToolsAndFields(t *testing.T) {
	t.Parallel()
	contract := readAgentContract(t)
	known := map[string]bool{}
	for name, tool := range contract.Tools {
		known[name] = true
		for _, field := range append(append(tool.Input, tool.Output...), tool.Required...) {
			known[field] = true
		}
	}
	snippet := agentsetup.HostedSnippet()
	names := regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(snippet, -1)
	if len(names) == 0 {
		t.Fatal("hosted instructions name no tools")
	}
	for _, m := range names {
		name := m[1]
		if strings.HasPrefix(name, `"`) && strings.HasSuffix(name, `"`) {
			continue // a field value, such as "draft"
		}
		if !known[name] {
			t.Errorf("hosted instructions name %q, which is no MCP tool or field", name)
		}
	}
}
