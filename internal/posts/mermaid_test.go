package posts_test

import (
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func TestMermaidFile(t *testing.T) {
	runEngines(t, func(t *testing.T, f fixture) {
		ctx := t.Context()
		actor := f.act(f.owner)
		const src = "flowchart LR\r\n  %% HiddenComment\r\n  A[Warehouse] --> B[Delivery]\r\n"
		p := f.create(t, posts.CreateInput{Format: posts.FormatMermaid, BodyMarkdown: src})
		if !p.IsMermaid() || p.BodyMarkdown != src || !strings.Contains(p.BodyHTML, "ondine-flowchart") || !strings.Contains(p.BodyText, "Warehouse") || strings.Contains(p.BodyText, "HiddenComment") {
			t.Fatalf("stored diagram: %+v", p)
		}
		for q, n := range map[string]int{"Warehouse": 1, "HiddenComment": 0} {
			hits, err := f.svc.Search(ctx, posts.SearchQuery{Actor: actor, Q: q})
			if err != nil || len(hits.Hits) != n {
				t.Errorf("search %s: %+v %v", q, hits, err)
			}
		}
		st, err := f.svc.Stats(ctx, actor, posts.ScopeMine)
		if err != nil || st.Mermaid != 1 {
			t.Errorf("stats: %+v %v", st, err)
		}
		const bad = "flowchart LR\n  A --> "
		check, err := f.svc.Check(ctx, f.owner, posts.CheckInput{Format: p.Format, BodyMarkdown: bad})
		if err != nil || check.Valid || len(check.Errors) != 1 || check.Errors[0].Rule != "mermaid" || check.Errors[0].Line < 2 {
			t.Fatalf("check: %+v %v", check, err)
		}
		_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: actor, ID: p.ID, BodyMarkdown: ptr(bad)})
		assertValidation(t, err, "body_markdown")
		if !strings.Contains(err.Error(), check.Errors[0].String()) {
			t.Error(err)
		}
		revised, err := f.svc.Update(ctx, posts.UpdateInput{Actor: actor, ID: p.ID, BodyMarkdown: ptr("sequenceDiagram\n Alice->>Bob: Hello")})
		if err != nil || revised.Version != 2 || !strings.Contains(revised.BodyHTML, "ondine-sequence") {
			t.Fatalf("revision: %+v %v", revised, err)
		}
		rev, err := f.svc.Revision(ctx, actor, p.ID, 1)
		if err != nil || rev.Format != p.Format || rev.BodyMarkdown != src {
			t.Fatalf("original: %+v %v", rev, err)
		}
	})
}
