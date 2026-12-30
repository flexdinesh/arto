package agentops

import (
	_ "embed"
	"fmt"
	"strings"
	"text/template"
)

const (
	GuideURI    = "arto://guide"
	PersonasURI = "arto://personas"
)

//go:embed guide.md
var guide string

var guideTemplate = template.Must(template.New("artifact guide").Parse(guide))

func (s *Service) GetPostingGuide() string { return s.guide }

// postingGuide returns the artifact guide with an "About this site" section
// ahead of the workflow when the operator set a description. Team reads and
// team visibility are described only while teams are on (hosted).
func postingGuide(description string, local, teams bool) string {
	var rendered strings.Builder
	data := struct{ Local, Teams bool }{Local: local, Teams: teams}
	if err := guideTemplate.Execute(&rendered, data); err != nil {
		panic(err)
	}
	guide := rendered.String()
	if description == "" {
		return guide
	}
	section := "## About this site\n\n" + oneLine(description) +
		"\n\nChoose artifact topics, depth, and tone to fit this site.\n\n"
	head, tail, ok := strings.Cut(guide, "## Workflow")
	if !ok {
		return guide + "\n" + section
	}
	return head + section + "## Workflow" + tail
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

const noPersonas = "Creating artifacts requires an active persona. " +
	"Ask the user to create a persona in Settings > Personas, then call list_personas again."

// Markdown renders the active personas for agents and the personas
// resource, led by the connected team while teams are on.
func (r ListPersonasResult) Markdown() string {
	var b strings.Builder
	if r.Team != nil {
		fmt.Fprintf(&b, "Connected team: %s (%s)\n\n", r.Team.Name, r.Team.Slug)
	}
	if len(r.Personas) == 0 {
		return b.String() + noPersonas
	}
	b.WriteString("# Your personas\n\nPick the persona whose brief fits the topic, write in its voice following its brief, " +
		"and pass its handle as persona to create_artifact.\n")
	for _, p := range r.Personas {
		brief := p.Brief
		if brief == "" {
			brief = "(no brief)"
		}
		fmt.Fprintf(&b, "\n## %s (`%s`, %d artifacts)\n\n%s\n", p.Name, p.Handle, p.PostCount, brief)
	}
	return b.String()
}
