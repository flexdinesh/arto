package posts_test

import (
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

const designSource = `<!doctype html><html><head><title>Huts</title></head><body>
<main data-screen="Find" data-option="A: List">list</main><main data-screen="Find" data-option="B: Map">map</main>
<main data-screen="Booked">done</main></body></html>`

func TestDesignPreview(t *testing.T) {
	runContentBoundary(t, func(t *testing.T, f fixture) {
		ctx := t.Context()
		p := f.create(t, posts.CreateInput{Format: posts.FormatDesign, ArtifactHTML: designSource, Title: "Huts", BodyMarkdown: "Why."})
		screens := p.Screens()
		if len(screens) != 2 || len(screens[0].Options) != 2 || screens[1].Key != "booked" {
			t.Fatalf("screens = %+v", screens)
		}
		count := func(want int) {
			t.Helper()
			feed, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner), Format: string(posts.FormatDesign)})
			if err != nil || len(feed.Posts) != 1 {
				t.Fatalf("feed = %+v, %v", feed.Posts, err)
			}
			// Lists carry the count, never the source.
			if m := feed.Posts[0].Metadata(f.owner, "").Metric; feed.Posts[0].ArtifactHTML != "" || m.Kind != "screens" || m.Value != want {
				t.Fatalf("metric = %+v, want %d screens", m, want)
			}
		}
		count(2)

		one := strings.Replace(designSource, `<main data-screen="Booked">done</main>`, "", 1)
		if _, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ArtifactHTML: &one}); err != nil {
			t.Fatal(err)
		}
		count(1)

		untagged := artifactSource
		_, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ArtifactHTML: &untagged})
		assertValidation(t, err, "artifact_html")
		_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Format: ptr(posts.FormatPage)})
		assertValidation(t, err, "artifact_html")
		page, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Format: ptr(posts.FormatPage), ArtifactHTML: ptr("")})
		if err != nil || page.Format != posts.FormatPage || page.Screens() != nil {
			t.Fatalf("page = %+v, %v", page, err)
		}
	})
}
