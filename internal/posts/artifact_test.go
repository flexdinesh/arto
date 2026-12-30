package posts_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/textdiff"
)

const artifactSource = `<!doctype html>
<html lang="en" data-arto-kit="v1"><head><meta charset="utf-8">
<style>body { display: grid; }</style><script src="https://cdn.example/demo.js"></script>
</head><body><h1>unsearchablepayload</h1><script>window.example = "unsearchablepayload";</script></body></html>
`

func TestHTMLArtifactRoundTrip(t *testing.T) {
	runDeployed(t, checkHTMLArtifactRoundTrip)
}

func checkHTMLArtifactRoundTrip(t *testing.T, f fixture) {
	ctx := t.Context()
	p := f.create(t, posts.CreateInput{
		Format: posts.FormatHTML, ArtifactHTML: artifactSource,
		Title: "Forecast", BodyMarkdown: "A **readable** forecast explanation.", Visibility: posts.VisibilityLink,
	})
	if !p.IsHTML() || p.IsSlides() || p.ArtifactHTML != artifactSource {
		t.Fatalf("created format/source = %q %q", p.Format, p.ArtifactHTML)
	}
	if strings.Contains(p.BodyHTML, "unsearchablepayload") || !strings.Contains(p.BodyHTML, "<strong>readable</strong>") {
		t.Errorf("explanation html = %q", p.BodyHTML)
	}
	reads := map[string]func() (posts.Post, error){
		"Get":         func() (posts.Post, error) { return f.svc.Get(ctx, f.act(f.owner), p.ID) },
		"GetReadable": func() (posts.Post, error) { return f.svc.GetReadable(ctx, f.owner, p.ID) },
		"GetPublic":   func() (posts.Post, error) { return f.svc.GetPublic(ctx, p.ID) },
	}
	for name, get := range reads {
		got, err := get()
		if err != nil || got.ArtifactHTML != artifactSource || got.BodyMarkdown != p.BodyMarkdown {
			t.Errorf("%s = source %q explanation %q, %v", name, got.ArtifactHTML, got.BodyMarkdown, err)
		}
	}
	updatedSource := strings.ReplaceAll(artifactSource, "unsearchablepayload", "updatedpayload")
	updatedBody := "Updated **readable** explanation."
	u, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID,
		ExpectedVersion: 1, ArtifactHTML: &updatedSource, BodyMarkdown: &updatedBody,
		EditNote: "update forecast", Via: "pat:agent"})
	if err != nil || u.Version != 2 || u.ArtifactHTML != updatedSource || u.BodyMarkdown != updatedBody {
		t.Fatalf("updated = v%d source %q body %q, %v", u.Version, u.ArtifactHTML, u.BodyMarkdown, err)
	}
	var revisions []posts.Revision
	for _, tc := range []struct {
		version int
		source  string
		body    string
	}{{1, artifactSource, p.BodyMarkdown}, {2, updatedSource, updatedBody}} {
		r, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, tc.version)
		if err != nil || r.Format != posts.FormatHTML || r.ArtifactHTML != tc.source || r.BodyMarkdown != tc.body {
			t.Fatalf("revision %d = format %q source %q body %q, %v", tc.version, r.Format, r.ArtifactHTML, r.BodyMarkdown, err)
		}
		revisions = append(revisions, r)
	}
	for name, pair := range map[string][2]string{
		"markdown": {revisions[0].BodyMarkdown, revisions[1].BodyMarkdown},
		"html":     {revisions[0].ArtifactHTML, revisions[1].ArtifactHTML},
	} {
		added, removed := textdiff.Count(textdiff.Lines(textdiff.Split(pair[0]), textdiff.Split(pair[1])))
		if added != 1 || removed != 1 {
			t.Errorf("%s diff = +%d -%d, want +1 -1", name, added, removed)
		}
	}
	// Status and visibility writes must snapshot the same executable source.
	if _, err := f.svc.SetStatus(ctx, f.act(f.owner), p.ID, posts.StatusDraft, "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetVisibility(ctx, f.act(f.owner), p.ID, posts.VisibilityPrivate, "web"); err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{3, 4} {
		r, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, version)
		if err != nil || r.ArtifactHTML != updatedSource {
			t.Errorf("revision %d source = %q, %v", version, r.ArtifactHTML, err)
		}
	}
}

func TestHTMLArtifactSourceExcludedFromListingsAndSearch(t *testing.T) {
	runContentBoundary(t, checkHTMLArtifactSourceExcludedFromListingsAndSearch)
}

func checkHTMLArtifactSourceExcludedFromListingsAndSearch(t *testing.T, f fixture) {
	ctx := t.Context()
	p := f.create(t, posts.CreateInput{Format: posts.FormatHTML, ArtifactHTML: artifactSource,
		BodyMarkdown: "otterforecast readable explanation"})
	feed, err := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(f.owner)})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner)})
	if err != nil {
		t.Fatal(err)
	}
	listings := map[string][]posts.Post{"feed": feed.Posts, "admin": admin.Posts}
	if f.local {
		if _, err := f.svc.GetPublic(ctx, p.ID); !errors.Is(err, posts.ErrNotFound) {
			t.Errorf("local public read = %v, want ErrNotFound", err)
		}
	}
	for name, listed := range listings {
		if len(listed) != 1 || listed[0].ID != p.ID || listed[0].ArtifactHTML != "" {
			t.Errorf("%s source should be omitted: %+v", name, listed)
		}
	}
	hits, err := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: "otterforecast"})
	if err != nil || len(hits.Hits) != 1 || hits.Hits[0].ArtifactHTML != "" {
		t.Errorf("explanation search = %+v, %v", hits.Hits, err)
	}
	if found, err := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: "unsearchablepayload"}); err != nil || len(found.Hits) != 0 {
		t.Errorf("source indexed: %+v, %v", found.Hits, err)
	}
	if strings.Contains(p.BodyText, "unsearchablepayload") || p.WordCount != 3 {
		t.Errorf("source in text/count: %q, %d", p.BodyText, p.WordCount)
	}
	revs, err := f.svc.Revisions(ctx, f.act(f.owner), p.ID)
	if err != nil || len(revs) != 1 || revs[0].ArtifactHTML != "" {
		t.Errorf("revision listing source should be omitted: %+v, %v", revs, err)
	}
}

func TestHTMLArtifactValidationAndTransitions(t *testing.T) {
	runContentBoundary(t, checkHTMLArtifactValidationAndTransitions)
}

func checkHTMLArtifactValidationAndTransitions(t *testing.T, f fixture) {
	ctx := t.Context()
	for _, tc := range []struct {
		name, source string
		format       posts.Format
	}{
		{"missing", "", posts.FormatHTML},
		{"blank", " \n\t", posts.FormatHTML},
		{"fragment", "<h1>fragment</h1>", posts.FormatHTML},
		{"missing head", "<html><body>Hello</body></html>", posts.FormatHTML},
		{"lookalike elements", "<!-- <html><head></head><body></body></html> -->", posts.FormatHTML},
		{"wrong order", "<html><body>Hello</body><head></head></html>", posts.FormatHTML},
		{"duplicate body", "<html><head></head><body></body><body></body></html>", posts.FormatHTML},
		{"invalid utf8", "<html><head></head><body>\xff</body></html>", posts.FormatHTML},
		{"null", "<html><head></head><body>\x00</body></html>", posts.FormatHTML},
		{"unknown kit", strings.Replace(artifactSource, `data-arto-kit="v1"`, `data-arto-kit="v2"`, 1), posts.FormatHTML},
		{"page source", artifactSource, posts.FormatPage},
		{"slides source", artifactSource, posts.FormatSlides},
		{"too large", artifactSource + strings.Repeat(" ", posts.MaxArtifactHTMLBytes), posts.FormatHTML},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.svc.Create(ctx, posts.CreateInput{Actor: f.act(f.owner), Persona: "alice", Format: tc.format,
				BodyMarkdown: "Explanation", ArtifactHTML: tc.source})
			assertValidation(t, err, "artifact_html")
		})
	}
	// The limit is bytes, not code points. Exactly the limit is accepted.
	exact := artifactSource + strings.Repeat(" ", posts.MaxArtifactHTMLBytes-len(artifactSource))
	p := f.create(t, posts.CreateInput{Format: posts.FormatHTML, ArtifactHTML: exact, BodyMarkdown: "Explanation"})
	tooLarge := exact + "é"
	_, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ArtifactHTML: &tooLarge})
	assertValidation(t, err, "artifact_html")
	var ve *posts.ValidationError
	if errors.As(err, &ve) && !strings.Contains(ve.Message, fmt.Sprint(posts.MaxArtifactHTMLBytes)) {
		t.Errorf("limit absent from error: %v", err)
	}
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Format: ptr(posts.FormatPage)})
	assertValidation(t, err, "artifact_html")
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ArtifactHTML: ptr("")})
	assertValidation(t, err, "artifact_html")
	u, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ExpectedVersion: 1,
		Format: ptr(posts.FormatPage), ArtifactHTML: ptr("")})
	if err != nil || u.Format != posts.FormatPage || u.ArtifactHTML != "" || u.Version != 2 {
		t.Fatalf("converted to page = %q source %q v%d, %v", u.Format, u.ArtifactHTML, u.Version, err)
	}
	// Converting a page to HTML requires supplying source atomically.
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Format: ptr(posts.FormatHTML)})
	assertValidation(t, err, "artifact_html")
	u, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ExpectedVersion: 2,
		Format: ptr(posts.FormatHTML), ArtifactHTML: ptr(artifactSource)})
	if err != nil || !u.IsHTML() || u.ArtifactHTML != artifactSource || u.Version != 3 {
		t.Errorf("converted to html = %q source %q v%d, %v", u.Format, u.ArtifactHTML, u.Version, err)
	}
	if r, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, 1); err != nil || r.ArtifactHTML != exact {
		t.Errorf("conversion lost source revision: %v", err)
	}
}

func TestHTMLArtifactIsolationAndPublicVisibility(t *testing.T) {
	runDeployed(t, checkHTMLArtifactIsolationAndPublicVisibility)
}

func checkHTMLArtifactIsolationAndPublicVisibility(t *testing.T, f fixture) {
	ctx := t.Context()
	p := f.create(t, posts.CreateInput{Actor: f.act(f.other), Persona: "carol", Format: posts.FormatHTML,
		ArtifactHTML: artifactSource, BodyMarkdown: "Private explanation", Visibility: posts.VisibilityPrivate})
	for name, get := range map[string]func() error{
		"Get other":         func() error { _, err := f.svc.Get(ctx, f.act(f.owner), p.ID); return err },
		"GetReadable other": func() error { _, err := f.svc.GetReadable(ctx, f.owner, p.ID); return err },
		"Revision other":    func() error { _, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, 1); return err },
		"Revisions other":   func() error { _, err := f.svc.Revisions(ctx, f.act(f.owner), p.ID); return err },
		"GetPublic private": func() error { _, err := f.svc.GetPublic(ctx, p.ID); return err },
		"Update other": func() error {
			_, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ArtifactHTML: ptr(artifactSource)})
			return err
		},
	} {
		if err := get(); !errors.Is(err, posts.ErrNotFound) {
			t.Errorf("%s = %v, want ErrNotFound", name, err)
		}
	}
	for name, get := range map[string]func() error{
		"Get":         func() error { _, err := f.svc.Get(ctx, posts.Actor{}, p.ID); return err },
		"GetReadable": func() error { _, err := f.svc.GetReadable(ctx, "", p.ID); return err },
		"Revision":    func() error { _, err := f.svc.Revision(ctx, posts.Actor{}, p.ID, 1); return err },
		"Revisions":   func() error { _, err := f.svc.Revisions(ctx, posts.Actor{}, p.ID); return err },
	} {
		t.Run("empty user "+name, func(t *testing.T) { assertValidation(t, get(), "user") })
	}
	if _, err := f.svc.SetVisibility(ctx, f.act(f.other), p.ID, posts.VisibilityLink, "web"); err != nil {
		t.Fatal(err)
	}
	if got, err := f.svc.GetPublic(ctx, p.ID); err != nil || got.ArtifactHTML != artifactSource {
		t.Errorf("public source = %q, %v", got.ArtifactHTML, err)
	}
	if err := f.ids.SetDisabled(ctx, f.owner, f.other, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.GetPublic(ctx, p.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("disabled owner public source = %v", err)
	}
	if err := f.ids.SetDisabled(ctx, f.owner, f.other, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetStatus(ctx, f.act(f.other), p.ID, posts.StatusDraft, "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.GetPublic(ctx, p.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("draft public source = %v", err)
	}
	if _, err := f.svc.GetReadable(ctx, f.owner, p.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("draft read by another user = %v", err)
	}
	if err := f.svc.Delete(ctx, f.act(f.other), p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.GetPublic(ctx, p.ID); !errors.Is(err, posts.ErrNotFound) {
		t.Errorf("deleted public source = %v", err)
	}
}

func TestHTMLArtifactConcurrentEditsKeepSourceAndExplanationAtomic(t *testing.T) {
	runEngines(t, checkHTMLArtifactConcurrentEditsKeepSourceAndExplanationAtomic)
}

func checkHTMLArtifactConcurrentEditsKeepSourceAndExplanationAtomic(t *testing.T, f fixture) {
	ctx := t.Context()
	p := f.create(t, posts.CreateInput{Format: posts.FormatHTML, ArtifactHTML: artifactSource, BodyMarkdown: "Initial explanation"})
	writers := []*posts.Service{f.svc, f.secondWriter(t)}
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() {
			<-start
			_, errs[i] = writers[i].Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ExpectedVersion: 1,
				ArtifactHTML: ptr(fmt.Sprintf("<html><head></head><body>choice %d</body></html>", i)),
				BodyMarkdown: ptr(fmt.Sprintf("Explanation %d", i))})
		})
	}
	close(start)
	wg.Wait()
	winner := -1
	for i, err := range errs {
		if err == nil {
			if winner != -1 {
				t.Fatal("both concurrent edits succeeded")
			}
			winner = i
		} else if !errors.Is(err, posts.ErrConflict) {
			t.Fatalf("edit %d = %v, want success or conflict", i, err)
		}
	}
	if winner == -1 {
		t.Fatal("neither edit succeeded")
	}
	got, err := f.svc.Get(ctx, f.act(f.owner), p.ID)
	if err != nil || got.Version != 2 || got.BodyMarkdown != fmt.Sprintf("Explanation %d", winner) ||
		got.ArtifactHTML != fmt.Sprintf("<html><head></head><body>choice %d</body></html>", winner) {
		t.Errorf("concurrent result = source %q body %q v%d, %v", got.ArtifactHTML, got.BodyMarkdown, got.Version, err)
	}
	r, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, 2)
	if err != nil || r.ArtifactHTML != got.ArtifactHTML || r.BodyMarkdown != got.BodyMarkdown {
		t.Errorf("concurrent revision does not match committed pair: %v", err)
	}
}

func TestHTMLSourceReplacementPreservesLegacyExplanation(t *testing.T) {
	runContentBoundary(t, func(t *testing.T, f fixture) {
		ctx := t.Context()
		document := "<html><head><title>Before</title></head><body>Before</body></html>"
		p := f.create(t, posts.CreateInput{Format: posts.FormatHTML, ArtifactHTML: document, BodyMarkdown: "Existing explanation."})
		legacyBody := "Existing explanation.\n\n```arto-chart\n{}\n```"
		if _, err := f.db.Write.ExecContext(ctx, "UPDATE posts SET body_markdown = $1 WHERE id = $2", legacyBody, p.ID); err != nil {
			t.Fatal(err)
		}
		replacement := strings.ReplaceAll(document, "Before", "After")
		updated, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ArtifactHTML: &replacement})
		if err != nil || updated.BodyMarkdown != legacyBody || updated.BodyHTML != p.BodyHTML ||
			updated.ArtifactHTML != replacement || updated.Validation.Source != posts.SourceChecked ||
			!slices.Contains(updated.Validation.VerifiedFields, "artifact_html") ||
			slices.Contains(updated.Validation.VerifiedFields, "body_markdown") {
			t.Fatalf("update = %+v, %v", updated, err)
		}
	})
}
