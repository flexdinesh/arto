// Package agentsetup is what Arto tells users to give their coding agents:
// the instructions to add to a global AGENTS.md or CLAUDE.md, the skill
// install command and the MCP registration commands. The installer, the
// `arto setup agents` command, the settings pages and the docs all show
// this text, so it lives in one place. It imports no arto package.
package agentsetup

import "strings"

// StableCLI is the stable local installation's command and identity. The
// skill install command applies only to it.
const StableCLI = "arto"

// SkillCommand installs the arto skill (skills/arto in this repository) for
// the user's agents with the skills CLI.
const SkillCommand = "npx skills add flexdinesh/arto --skill arto -g"

// SkillUpdateCommand refreshes the installed global arto skill.
const SkillUpdateCommand = "npx skills update -g arto"

// InstructionFiles names where the snippet goes, for prose around it.
const InstructionFiles = "~/.claude/CLAUDE.md or ~/.codex/AGENTS.md"

const localSnippet = "## Arto\n" +
	"\n" +
	"{{skill}}Use `{{cli}}` to save pages, Markdown documents, Mermaid diagrams, slide decks, HTML artifacts, design previews, TXT files, log snapshots, JSON files, CSV sheets and standalone images to my local Arto library. Run `{{cli}} guide` once per session and follow it. Add `--help` to any command for flags.\n" +
	"\n" +
	"Core workflow:\n" +
	"1. `{{cli}} persona list --json` - Pick a persona handle\n" +
	"2. `{{cli}} artifact check --format markdown --body-file <file.md> --json` - Check the effective title and source before writing\n" +
	"3. `{{cli}} artifact create --persona <handle> --title \"<title>\" --status draft --body-file <file.md> --json` - Create (`--format markdown|mermaid|slides|html|design`, `--html-file` for HTML and design)\n" +
	"4. `{{cli}} artifact get --id <id> --json` - Read source and `version`\n" +
	"5. `{{cli}} artifact update --id <id> --expected-version <version> --body-file <file.md> --json` - Edit\n" +
	"6. Report the returned `url` and `id`\n"

const hostedSnippet = "## Arto\n" +
	"\n" +
	"Use the arto MCP tools to publish pages, Markdown documents, Mermaid diagrams, slide decks, HTML artifacts, design previews, TXT files, log snapshots, JSON files, CSV sheets and standalone images to my Arto account. Call `get_artifact_guide` once per session and follow it.\n" +
	"\n" +
	"Core workflow:\n" +
	"1. `list_personas` - Pick a persona\n" +
	"2. `upload_image` - Upload each image, paste the returned markdown\n" +
	"3. `check_artifact` - Check the effective title and source before writing\n" +
	"4. `create_artifact` - Create (omit `status` to publish, `\"draft\"` for a draft)\n" +
	"5. `get_artifact`, then `update_artifact` with `expected_version` - Edit\n" +
	"6. Report the returned `url`\n"

// LocalSnippet is the AGENTS.md / CLAUDE.md section for a local installation
// whose command is cli ("arto" or "arto-dev").
func LocalSnippet(cli string) string {
	skill := ""
	if cli == StableCLI {
		skill = "Use the `arto` skill when available. "
	}
	return strings.NewReplacer("{{cli}}", cli, "{{skill}}", skill).Replace(localSnippet)
}

// HostedSnippet is the AGENTS.md / CLAUDE.md section for an agent connected
// to a deployed instance over MCP.
func HostedSnippet() string { return hostedSnippet }

// Command is one client's setup command.
type Command struct {
	Client  string
	Command string
}

// LocalMCPCommands register the local stdio MCP server for Claude Code and
// Codex. The server name is cli + "-local", so it never collides with a
// hosted "arto" server.
func LocalMCPCommands(cli string) []Command {
	name := cli + "-local"
	return []Command{
		{Client: "Claude Code", Command: "claude mcp add --scope user --transport stdio " + name + " -- " + cli + " mcp"},
		{Client: "Codex", Command: "codex mcp add " + name + " -- " + cli + " mcp"},
	}
}

// HostedMCPCommands register a deployed instance's MCP endpoint for Claude
// Code and Codex. Both clients sign in with OAuth on first use.
func HostedMCPCommands(endpoint string) []Command {
	return []Command{
		{Client: "Claude Code", Command: "claude mcp add --scope user --transport http arto " + endpoint},
		{Client: "Codex", Command: "codex mcp add arto --url " + endpoint + "\ncodex mcp login arto"},
	}
}

// InstallNotice is what the installer prints after installing or updating
// the local installation whose command is cli.
func InstallNotice(cli string, updating bool) string {
	var b strings.Builder
	b.WriteString("\nAgent setup\n")
	if cli == StableCLI {
		b.WriteString("  Install the arto skill from GitHub and use the `arto` CLI.\n")
		b.WriteString("  " + SkillCommand + "\n")
		if updating {
			b.WriteString("  If you already installed the skill, refresh it.\n")
			b.WriteString("  " + SkillUpdateCommand + "\n")
		}
	}
	b.WriteString("\n  Optional stdio MCP\n")
	for _, c := range LocalMCPCommands(cli) {
		b.WriteString("  " + c.Client + "\n    " + c.Command + "\n")
	}
	b.WriteString("\nAdd or replace the section below in your global " + InstructionFiles + ".\n")
	b.WriteString("Run `" + cli + " setup agents` to print it again.\n\n")
	b.WriteString(LocalSnippet(cli))
	return b.String()
}
