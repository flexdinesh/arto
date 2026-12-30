package mcpserver_test

import (
	"testing"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestCheckAndWriteMarkdown(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		before := ok[agentops.ListPostsResult](t, f, "list_artifacts", agentops.ListPostsInput{})
		invalid := agentops.CheckPostInput{Format: "markdown", BodyMarkdown: "# Runbook\n\n<p>Raw HTML</p>"}
		defaultCheck := ok[agentops.CheckPostResult](t, f, "check_artifact", map[string]any{
			"format": "", "body_markdown": invalid.BodyMarkdown,
		})
		if !defaultCheck.Valid {
			t.Fatalf("explicit empty format should check as a page: %+v", defaultCheck)
		}
		check := ok[agentops.CheckPostResult](t, f, "check_artifact", invalid)
		if check.Valid || len(check.Errors) != 1 || check.Errors[0].Rule != "raw-html" || check.Errors[0].Line != 3 {
			t.Fatalf("invalid Markdown check: %+v", check)
		}
		rejected := agentops.CreatePostInput{Persona: "ana", Format: invalid.Format, BodyMarkdown: invalid.BodyMarkdown}
		mustContain(t, fails(t, f, "create_artifact", rejected), "invalid body_markdown:", "line 3 col 1 [raw-html]", "check_artifact")

		const validBody = "# Runbook\n\n## Deploy\n\n```\narto deploy\n```"
		checked := ok[agentops.CheckPostResult](t, f, "check_artifact", agentops.CheckPostInput{
			Format: "markdown", BodyMarkdown: validBody,
		})
		if !checked.Valid || checked.Title != "Runbook" || len(checked.Headings) != 2 ||
			checked.Headings[0].ID != "runbook" || checked.Headings[1].ID != "deploy" ||
			len(checked.Warnings) != 1 || checked.Warnings[0].Rule != "code-no-lang" {
			t.Fatalf("valid Markdown check: %+v", checked)
		}
		after := ok[agentops.ListPostsResult](t, f, "list_artifacts", agentops.ListPostsInput{})
		if before.Total != after.Total {
			t.Fatalf("checks or rejected write persisted content: before %d, after %d", before.Total, after.Total)
		}

		created := ok[agentops.PostSummary](t, f, "create_artifact", agentops.CreatePostInput{
			Persona: "ana", Format: "markdown", BodyMarkdown: validBody,
		})
		if created.Format != "markdown" || created.Title != checked.Title || len(created.Warnings) != 1 ||
			created.Warnings[0] != checked.Warnings[0] {
			t.Fatalf("write differs from check: %+v", created)
		}
	})
}

func TestLegacyArtifactToolCalls(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		if got := f.call(t, "get_posting_guide", map[string]any{}); got.IsError || text(got) == "" {
			t.Fatalf("legacy guide call failed: %+v", got)
		}

		const body = "# Runbook\n\nRun the setup command."
		check := ok[agentops.CheckPostResult](t, f, "check_post", agentops.CheckPostInput{Format: "markdown", BodyMarkdown: body})
		if !check.Valid || check.Title != "Runbook" {
			t.Fatalf("legacy check returned %+v", check)
		}
		created := ok[agentops.PostSummary](t, f, "create_post", agentops.CreatePostInput{
			Persona: "ana", Format: "markdown", BodyMarkdown: body, Status: "draft",
		})
		updated := ok[agentops.PostSummary](t, f, "update_post", map[string]any{
			"id": created.ID, "expected_version": created.Version, "title": "Setup runbook",
		})
		got := ok[agentops.PostResult](t, f, "get_post", agentops.GetPostInput{ID: created.ID})
		if got.Title != "Setup runbook" || got.Version != updated.Version || got.BodyMarkdown != body {
			t.Fatalf("legacy read after update returned %+v", got)
		}
		list := ok[agentops.ListPostsResult](t, f, "list_posts", agentops.ListPostsInput{Status: "draft"})
		if len(list.Items) != 1 || list.Items[0].ID != created.ID {
			t.Fatalf("legacy list returned %+v", list)
		}
	})
}

func TestMermaidArtifact(t *testing.T) {
	t.Parallel()
	eachHTTPFixture(t, testkit.Options{}, func(t *testing.T, kit *testkit.Env) {
		f := newFixture(t, kit)
		bad := agentops.CheckPostInput{Format: "mermaid", BodyMarkdown: "notADiagram"}
		check := ok[agentops.CheckPostResult](t, f, "check_artifact", bad)
		if check.Valid || len(check.Errors) != 1 || check.Errors[0].Rule != "mermaid" {
			t.Fatalf("invalid diagram: %+v", check)
		}
		mustContain(t, fails(t, f, "create_artifact", agentops.CreatePostInput{Persona: "ana", Format: bad.Format, BodyMarkdown: bad.BodyMarkdown}), "mermaid", "check_artifact")
		const body = "flowchart LR\n  A --> B\n"
		created := ok[agentops.PostSummary](t, f, "create_artifact", agentops.CreatePostInput{Persona: "ana", Format: "mermaid", Filename: "order.mmd", BodyMarkdown: body})
		got := ok[agentops.PostResult](t, f, "get_artifact", agentops.GetPostInput{ID: created.ID})
		if got.Format != "mermaid" || got.BodyMarkdown != body {
			t.Fatalf("get: %+v", got)
		}
	})
}
