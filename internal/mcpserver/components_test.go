package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/markdown"
	"github.com/flexdinesh/arto/internal/mcpserver"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestGuideComponentExamplesValidate(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, kit *testkit.Env) {
		f := memFixture(t, kit, mcpserver.Options{})
		guide := text(f.call(t, "get_artifact_guide", map[string]any{}))
		if err := markdown.ValidateComponents(guide); err != nil {
			t.Fatalf("guide teaches an invalid component: %v", err)
		}
		if strings.Count(guide, "```arto-interactive\n") != 1 || strings.Count(guide, "```arto-svg\n") != 1 || strings.Count(guide, "```arto-chart\n") != 1 {
			t.Fatal("guide must contain complete interactive, SVG and chart examples")
		}
	})
}
