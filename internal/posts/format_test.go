package posts_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/posts"
)

const deck = "## One\n\nfirst platypus\n\n---\n\n## Two\n\nsecond"

func TestCreateSlides(t *testing.T) {
	runDeployed(t, checkCreateSlides)
}

func checkCreateSlides(t *testing.T, f fixture) {
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{Title: "Deck", BodyMarkdown: deck, Format: posts.FormatSlides})
	if p.Format != posts.FormatSlides || !p.IsSlides() || p.Slides() != 2 {
		t.Fatalf("format = %q, slides = %d", p.Format, p.Slides())
	}
	if !strings.Contains(p.BodyHTML, `id="slide-2" aria-label="Slide 2 of 2"`) {
		t.Errorf("html = %s", p.BodyHTML)
	}
	if p.Excerpt() != "One first platypus Two second" {
		t.Errorf("excerpt = %q", p.Excerpt())
	}

	// Every read path carries the format.
	got, err := f.svc.Get(ctx, f.act(f.owner), p.ID)
	if err != nil || got.Format != posts.FormatSlides || got.BodyHTML != p.BodyHTML {
		t.Errorf("Get = %q, %v", got.Format, err)
	}
	if got, err := f.svc.GetReadable(ctx, f.owner, p.ID); err != nil || got.Format != posts.FormatSlides {
		t.Errorf("GetReadable = %q, %v", got.Format, err)
	}
	if feed, err := f.svc.Feed(ctx, posts.FeedQuery{Actor: f.act(f.owner)}); err != nil || len(feed.Posts) != 1 || feed.Posts[0].Format != posts.FormatSlides {
		t.Errorf("Feed = %+v, %v", feed.Posts, err)
	}
	if res, err := f.svc.Search(ctx, posts.SearchQuery{Actor: f.act(f.owner), Q: "platypus"}); err != nil || len(res.Hits) != 1 || res.Hits[0].Format != posts.FormatSlides {
		t.Errorf("Search = %+v, %v", res.Hits, err)
	}
	if page, err := f.svc.AdminList(ctx, posts.AdminQuery{Actor: f.act(f.owner)}); err != nil || len(page.Posts) != 1 || page.Posts[0].Format != posts.FormatSlides {
		t.Errorf("AdminList = %+v, %v", page.Posts, err)
	}
	if _, err := f.svc.SetVisibility(ctx, f.act(f.owner), p.ID, posts.VisibilityLink, "web"); err != nil {
		t.Fatal(err)
	}
	got, err = f.svc.GetPublic(ctx, p.ID)
	if err != nil || got.Format != posts.FormatSlides {
		t.Errorf("GetPublic = %q, %v", got.Format, err)
	}
	rev, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, 1)
	if err != nil || rev.Format != posts.FormatSlides {
		t.Errorf("revision 1 = %q, %v", rev.Format, err)
	}
}

func TestUpdateFormatOnly(t *testing.T) {
	runContentBoundary(t, checkUpdateFormatOnly)
}

func checkUpdateFormatOnly(t *testing.T, f fixture) {
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{Title: "Talk", BodyMarkdown: deck})
	f.clock.Advance(time.Minute)

	u, err := f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, ExpectedVersion: 1, Format: ptr(posts.FormatSlides), EditNote: "present it"})
	if err != nil {
		t.Fatal(err)
	}
	if u.Version != 2 || u.Format != posts.FormatSlides || u.Slides() != 2 || u.BodyMarkdown != p.BodyMarkdown || u.Slug != p.Slug {
		t.Errorf("updated = %q v%d slides %d slug %q", u.Format, u.Version, u.Slides(), u.Slug)
	}
	if !strings.Contains(u.BodyHTML, `<section class="slide" id="slide-1"`) {
		t.Errorf("not re-rendered: %s", u.BodyHTML)
	}
	rev, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, 2)
	if err != nil || rev.Format != posts.FormatSlides || rev.EditNote != "present it" {
		t.Errorf("revision 2 = %+v, %v", rev, err)
	}
	if r1, err := f.svc.Revision(ctx, f.act(f.owner), p.ID, 1); err != nil || r1.Format != posts.FormatPage {
		t.Errorf("revision 1 = %q, %v", r1.Format, err)
	}

	// Back to a page: the separators are rules again.
	u, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Format: ptr(posts.FormatPage)})
	if err != nil {
		t.Fatal(err)
	}
	if u.Version != 3 || u.Format != posts.FormatPage || u.BodyHTML != p.BodyHTML {
		t.Errorf("back to page: %q v%d html %s", u.Format, u.Version, u.BodyHTML)
	}
}

func TestFormatValidation(t *testing.T) {
	runContentBoundary(t, checkFormatValidation)
}

func checkFormatValidation(t *testing.T, f fixture) {
	ctx := context.Background()
	_, err := f.svc.Create(ctx, posts.CreateInput{Actor: f.act(f.owner), Persona: "alice", BodyMarkdown: "x", Format: "deck"})
	assertValidation(t, err, "format")
	var ve *posts.ValidationError
	if errors.As(err, &ve) && ve.Message != "must be page, slides, html, design, markdown, mermaid, txt, log, json, csv or image" {
		t.Errorf("message = %q", ve.Message)
	}

	p := f.create(t, posts.CreateInput{BodyMarkdown: "x"})
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Format: ptr(posts.Format("Slides"))})
	assertValidation(t, err, "format")
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: p.ID, Format: ptr(posts.FormatTXT)})
	assertValidation(t, err, "file")

	// A deck needs a non-empty slide.
	_, err = f.svc.Create(ctx, posts.CreateInput{Actor: f.act(f.owner), Persona: "alice", BodyMarkdown: "---\n\n***\n", Format: posts.FormatSlides})
	assertValidation(t, err, "body_markdown")

	// At most MaxSlides slides; the message states the limit and the count.
	many := strings.Repeat("slide\n\n---\n\n", posts.MaxSlides) + "one too many"
	_, err = f.svc.Create(ctx, posts.CreateInput{Actor: f.act(f.owner), Persona: "alice", BodyMarkdown: many, Format: posts.FormatSlides})
	assertValidation(t, err, "body_markdown")
	if errors.As(err, &ve) && !strings.Contains(ve.Message, "at most 100 slides, found 101") {
		t.Errorf("message = %q", ve.Message)
	}
	// The same body is a fine page, but cannot become slides.
	long := f.create(t, posts.CreateInput{BodyMarkdown: many})
	_, err = f.svc.Update(ctx, posts.UpdateInput{Actor: f.act(f.owner), ID: long.ID, Format: ptr(posts.FormatSlides)})
	assertValidation(t, err, "body_markdown")
	exact := strings.Repeat("slide\n\n---\n\n", posts.MaxSlides)
	if p := f.create(t, posts.CreateInput{BodyMarkdown: exact, Format: posts.FormatSlides}); p.Slides() != posts.MaxSlides {
		t.Errorf("slides = %d, want %d", p.Slides(), posts.MaxSlides)
	}
}
