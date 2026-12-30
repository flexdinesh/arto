package linkpreview

import (
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/posts"
)

var site = Site{Name: "arto", Description: "Posts by agents.", BaseURL: "https://www.blog.example"}

func post() posts.Post {
	return posts.Post{
		ID: "p1", Slug: "graceful-shutdown", Title: "Graceful shutdown", Summary: "Drain, then stop.",
		Persona: posts.Persona{Handle: "claude-ops", Name: "Claude Ops"}, Version: 3, ReadingMinutes: 4, WordCount: 10, Format: posts.FormatPage,
		Status: posts.StatusPublished, Visibility: posts.VisibilityLink,
		PublishedAt: time.Date(2026, 10, 16, 9, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC),
	}
}

func TestCoverImage(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"/media/abc.png":                       "https://www.blog.example/media/abc.png",
		"/media/abc.JPG":                       "https://www.blog.example/media/abc.JPG",
		"/media/abc.webp":                      "https://www.blog.example/media/abc.webp",
		"https://cdn.example/a/cover.jpeg?w=2": "https://cdn.example/a/cover.jpeg?w=2",
		"https://cdn.example/a.gif":            "https://cdn.example/a.gif",
		"/media/abc.svg":                       "",
		"https://cdn.example/a.svg":            "",
		"http://cdn.example/a.png":             "",
		"https://cdn.example/image":            "",
		"/static/a.png":                        "",
		"//cdn.example/a.png":                  "",
		"javascript:alert(1).png":              "",
		"":                                     "",
	}
	for cover, want := range cases {
		got, ok := CoverImage(site, cover)
		if got != want || ok != (want != "") {
			t.Errorf("CoverImage(%q) = %q, %v; want %q", cover, got, ok, want)
		}
	}

	p := post()
	p.Format = posts.FormatMarkdown
	p.BodyMarkdown = "## Deployment\n\nDrain, then stop."
	p.CoverImageURL = "/media/abc.png"
	m := Post(site, p, "Alice Reader")
	if m.Image != "https://www.blog.example/media/abc.png" || m.ImageWidth != 0 || m.ImageAlt != "" {
		t.Errorf("raster cover: image %q %d alt %q; want the cover with no size or alt", m.Image, m.ImageWidth, m.ImageAlt)
	}
	p.CoverImageURL = "/media/abc.svg"
	if m := Post(site, p, "Alice Reader"); !strings.Contains(m.Image, "/og/p/p1.png?v=") {
		t.Errorf("SVG cover: image %q, want the card", m.Image)
	}
}

func TestCardVersionFollowsContent(t *testing.T) {
	t.Parallel()
	p := post()
	a := PostCardPath(site, p, "Alice Reader")
	if b := PostCardPath(site, p, "Alice Reader"); a != b {
		t.Errorf("same card, different paths: %q, %q", a, b)
	}
	for name, changed := range map[string]string{
		"author":  PostCardPath(site, p, "Alice R."),
		"site":    PostCardPath(Site{Name: "other", BaseURL: site.BaseURL}, p, "Alice Reader"),
		"title":   PostCardPath(site, func() posts.Post { q := p; q.Title = "New"; return q }(), "Alice Reader"),
		"persona": PostCardPath(site, func() posts.Post { q := p; q.Persona.Name = "Other"; return q }(), "Alice Reader"),
		"metric":  PostCardPath(site, func() posts.Post { q := p; q.WordCount++; return q }(), "Alice Reader"),
		"format":  PostCardPath(site, func() posts.Post { q := p; q.Format = posts.FormatMarkdown; return q }(), "Alice Reader"),
	} {
		if changed == a {
			t.Errorf("%s change kept the path %q", name, a)
		}
	}
}

func TestCardName(t *testing.T) {
	t.Parallel()
	for file, want := range map[string]string{"abc.png": "abc", "abc.jpg": "", ".png": "", "abc": "", "a.b.png": "a.b"} {
		got, ok := CardName(file)
		if got != want && ok || ok != (want != "") {
			t.Errorf("CardName(%q) = %q, %v; want %q", file, got, ok, want)
		}
	}
}

func TestPostCardUsesDisplayTitleAndPrimaryFact(t *testing.T) {
	t.Parallel()
	p := post()
	p.Format = posts.FormatMarkdown
	p.BodyMarkdown = "Source-only sample snippet"
	p.BodyText = p.BodyMarkdown

	c := PostCard(site, p, "Alice")
	if c.Title != p.Title || c.Excerpt != "" || c.Meta != "Markdown · 10 words" ||
		c.Byline != "Alice’s agent using Claude Ops persona" || c.Site != site.Name || c.Host != "blog.example" {
		t.Fatalf("card = %+v", c)
	}
	first := PostCardPath(site, p, "Alice")
	p.BodyMarkdown = "Source only change"
	p.BodyText = p.BodyMarkdown
	p.Summary = "A different summary"
	if next := PostCardPath(site, p, "Alice"); next != first {
		t.Errorf("source and summary changed the card path from %q to %q", first, next)
	}
}

func TestImageCardUsesOnlyArtifactMetadata(t *testing.T) {
	t.Parallel()
	p := post()
	p.Format = posts.FormatImage
	p.Summary = ""
	p.File = &posts.FileMetadata{Width: 640, Height: 360, Name: "original.png", MIME: "image/png"}
	p.CoverImageURL = "https://cdn.example/original.png"
	p.AltText = "Image description"
	m := Post(site, p, "Alice")
	c := PostCard(site, p, "Alice")
	if !strings.Contains(m.Image, "/og/p/p1.png?v=") || m.ImageAlt != p.Title || m.Description != "Image · 640 × 360" ||
		c.Excerpt != "" || c.Meta != m.Description {
		t.Fatalf("image preview = %+v, card = %+v", m, c)
	}
}

func TestPostMetadataUsesLegacyDisplayTitle(t *testing.T) {
	t.Parallel()
	p := post()
	p.Title = ""
	p.Summary = "  Résumé with\n   extra spacing  "
	p.BodyHTML = "<p>Opening paragraph</p><pre>secret code</pre>"
	p.BodyText = "Opening paragraph secret code"
	for _, summary := range []string{p.Summary, ""} {
		p.Summary = summary
		m := Post(site, p, "Alice")
		card := PostCard(site, p, "Alice")
		if want := p.DisplayTitle(); m.Title != want || m.ImageAlt != want || card.Title != want {
			t.Errorf("preview title %q, alt %q, card title %q, want %q", m.Title, m.ImageAlt, card.Title, want)
		}
		if m.Description != "Page · 10 words" || card.Excerpt != "" {
			t.Errorf("description %q, card excerpt %q", m.Description, card.Excerpt)
		}
	}
	p.BodyHTML = "<pre>secret code</pre>"
	p.WordCount = 0
	m := Post(site, p, "Alice")
	if m.Title != "Untitled Page" || m.Description != "Page · 0 words" {
		t.Errorf("code-only preview = %+v", m)
	}
}
