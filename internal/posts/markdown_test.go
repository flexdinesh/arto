package posts_test

import (
	"context"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func TestMarkdownFormat(t *testing.T) {
	runContentBoundary(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		source := "# Deployment\n\n## Regions\n\n```arto-svg\nplain code\n```"
		p, err := f.svc.Create(ctx, posts.CreateInput{
			Actor: f.act(f.owner), Persona: "alice", BodyMarkdown: source, Format: posts.FormatMarkdown,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !p.IsMarkdown() || p.Title != "Deployment" || p.Slug != "deployment" ||
			!strings.Contains(p.BodyHTML, `<h1 id="deployment">`) || p.BodyMarkdown != source {
			t.Fatalf("create returned %+v", p)
		}
		if len(p.Findings) != 1 || p.Findings[0].Rule != "component-fence" {
			t.Fatalf("findings = %+v", p.Findings)
		}
		stored, err := f.svc.Get(ctx, f.act(f.owner), p.ID)
		if err != nil || len(stored.Findings) != 0 {
			t.Fatalf("read findings = %v, %v", stored.Findings, err)
		}
		revised, err := f.svc.Update(ctx, posts.UpdateInput{
			Actor: f.act(f.owner), ID: p.ID, BodyMarkdown: ptr("# Maintenance\n\nRun the checks."),
		})
		if err != nil || revised.Title != "Deployment" || revised.Slug != "deployment" ||
			!strings.Contains(revised.BodyHTML, `<h1 id="maintenance">`) {
			t.Fatalf("revised document = %+v, %v", revised, err)
		}
		metadata, err := f.svc.Update(ctx, posts.UpdateInput{
			Actor: f.act(f.owner), ID: p.ID, Summary: ptr("Runbook"),
		})
		if err != nil || metadata.Title != revised.Title || metadata.Slug != revised.Slug ||
			metadata.BodyHTML != revised.BodyHTML || len(metadata.Findings) != 0 {
			t.Fatalf("metadata update = %+v, %v", metadata, err)
		}
		explicit, err := f.svc.Update(ctx, posts.UpdateInput{
			Actor: f.act(f.owner), ID: p.ID, Title: ptr("Operations runbook"),
		})
		if err != nil || explicit.Title != "Operations runbook" || explicit.BodyHTML != revised.BodyHTML {
			t.Fatalf("explicit title document = %+v, %v", explicit, err)
		}
		edited, err := f.svc.Update(ctx, posts.UpdateInput{
			Actor: f.act(f.owner), ID: p.ID, BodyMarkdown: ptr("# Incident response\n\nAlert the on-call engineer."),
		})
		if err != nil || edited.Title != explicit.Title || edited.Slug != explicit.Slug ||
			!strings.Contains(edited.BodyHTML, `<h1 id="incident-response">`) {
			t.Fatalf("explicit title after source edit = %+v, %v", edited, err)
		}
		asPage, err := f.svc.Update(ctx, posts.UpdateInput{
			Actor: f.act(f.owner), ID: p.ID, Format: ptr(posts.FormatPage),
		})
		if err != nil || asPage.IsMarkdown() || asPage.BodyMarkdown != edited.BodyMarkdown {
			t.Fatalf("converted document = %+v, %v", asPage, err)
		}
	})
}

func TestMarkdownCheckMatchesWrite(t *testing.T) {
	runContentBoundary(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		body := "# Deployment\n\n<script>raw HTML</script>"
		in := posts.CheckInput{Format: posts.FormatMarkdown, BodyMarkdown: body}
		check, err := f.svc.Check(ctx, f.owner, in)
		if err != nil || check.Valid || check.Title != "Deployment" || len(check.Errors) != 1 ||
			check.Errors[0].Rule != "raw-html" || check.Errors[0].Line != 3 {
			t.Fatalf("check = %+v, %v", check, err)
		}
		_, err = f.svc.Create(ctx, posts.CreateInput{
			Actor: f.act(f.owner), Persona: "alice", Format: in.Format, BodyMarkdown: body,
		})
		assertValidation(t, err, "body_markdown")
		if !strings.Contains(err.Error(), "line 3 col 1 [raw-html]") {
			t.Errorf("write error = %v", err)
		}
		st, err := f.svc.Stats(ctx, f.act(f.owner), posts.ScopeMine)
		if err != nil || st.Posts != 0 {
			t.Fatalf("posts after check and rejected write = %d, %v", st.Posts, err)
		}
		page := f.create(t, posts.CreateInput{BodyMarkdown: body})
		if len(page.Findings) != 1 || page.Findings[0].Severity != "warning" ||
			strings.Contains(page.BodyHTML, "<script>") {
			t.Fatalf("legacy content = %+v", page)
		}
		_, err = f.svc.Update(ctx, posts.UpdateInput{
			Actor: f.act(f.owner), ID: page.ID, Format: ptr(posts.FormatMarkdown),
		})
		assertValidation(t, err, "body_markdown")
	})
}
