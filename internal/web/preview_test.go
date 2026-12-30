package web_test

import (
	"bytes"
	"context"
	"html"
	"image/png"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/ogimage"
	"github.com/flexdinesh/arto/internal/posts"
)

var ogImageRe = regexp.MustCompile(`<meta property="og:image" content="([^"]+)">`)

// ogImage returns the page's og:image as a site-relative path.
func ogImage(t *testing.T, r response) string {
	t.Helper()
	m := ogImageRe.FindStringSubmatch(r.body)
	if m == nil {
		t.Fatalf("no og:image in page")
	}
	return strings.TrimPrefix(html.UnescapeString(m[1]), "https://blog.example")
}

// wantCard checks that path serves a 1200x630 PNG card with cacheControl.
func wantCard(t *testing.T, f fixture, path, cacheControl string) {
	t.Helper()
	r := f.getAs(t, nil, path)
	r.wantStatus(t, http.StatusOK)
	for k, want := range map[string]string{
		"Content-Type":           "image/png",
		"Cache-Control":          cacheControl,
		"X-Robots-Tag":           "noindex",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := r.header.Get(k); got != want {
			t.Errorf("%s: %s = %q, want %q", path, k, got, want)
		}
	}
	img, err := png.Decode(bytes.NewReader([]byte(r.body)))
	if err != nil {
		t.Fatalf("%s: decode: %v", path, err)
	}
	if b := img.Bounds(); b.Dx() != ogimage.Width || b.Dy() != ogimage.Height {
		t.Errorf("%s: size = %dx%d", path, b.Dx(), b.Dy())
	}
}

// wantNoCard checks that path is a plain 404 for every viewer.
func wantNoCard(t *testing.T, f fixture, path string) {
	t.Helper()
	for _, a := range f.viewers() {
		r := f.getAs(t, a, path)
		r.wantStatus(t, http.StatusNotFound)
		if ct := r.header.Get("Content-Type"); strings.HasPrefix(ct, "image/") {
			t.Errorf("%s as %s: Content-Type = %q", path, viewerName(a), ct)
		}
		wantProtectedCardHeaders(t, r.header)
	}
}

// A published link post unfurls with its card for every viewer; the
// owner's private post carries no preview tags.
func TestPostLinkPreview(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	titled := f.create(t, posts.CreateInput{Title: "Graceful shutdown", Summary: "Drain, then stop.", Visibility: posts.VisibilityLink})
	diary := f.create(t, posts.CreateInput{Title: "Own diary", Format: posts.FormatMarkdown, BodyMarkdown: "Private notes", Visibility: posts.VisibilityPrivate})

	for _, a := range f.viewers() {
		r := f.getAs(t, a, postPath(titled))
		r.wantStatus(t, http.StatusOK)
		r.wantContains(t,
			`<meta property="og:title" content="Graceful shutdown">`,
			`<meta property="og:description" content="Drain, then stop.">`,
			`<meta property="og:url" content="https://blog.example`+postPath(titled)+`">`,
			`<meta name="robots" content="noindex">`,
		)
		if got := r.header.Get("X-Robots-Tag"); got != "noindex" {
			t.Errorf("%s: X-Robots-Tag = %q", viewerName(a), got)
		}
		img := ogImage(t, r)
		if !strings.HasPrefix(img, "/og/p/"+titled.ID+".png?v=") {
			t.Errorf("%s: og:image = %q, want the post's card", viewerName(a), img)
		}
		if a == nil {
			wantCard(t, f, img, "private, no-store")
		}
	}

	r := f.get(t, postPath(diary))
	r.wantStatus(t, http.StatusOK)
	r.wantNotContains(t, `property="og:`, `name="twitter:`, "data-copy-text=")
}

func TestPostPreviewUsesPrimaryFactForEveryFormat(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	title := strings.Repeat("Planificación für la entrega 東京 ", 4) + "2026"
	cases := []struct {
		input posts.CreateInput
		fact  string
	}{
		{posts.CreateInput{Format: posts.FormatPage, BodyMarkdown: "Quiet prose."}, "Page · 2 words"},
		{posts.CreateInput{Format: posts.FormatMarkdown, BodyMarkdown: "Quiet prose."}, "Markdown · 2 words"},
		{posts.CreateInput{Format: posts.FormatMermaid, BodyMarkdown: "flowchart LR\r\n  A --> B\r\n"}, "Mermaid · 2 lines"},
		{posts.CreateInput{Format: posts.FormatSlides, BodyMarkdown: "First.\n\n---\n\nSecond."}, "Slides · 2 slides"},
		{posts.CreateInput{Format: posts.FormatHTML, ArtifactHTML: artifactSource}, "HTML · " + strconv.Itoa(len(artifactSource)) + " bytes"},
	}
	for _, tc := range cases {
		t.Run(string(tc.input.Format), func(t *testing.T) {
			in := tc.input
			in.Title = title
			in.Visibility = posts.VisibilityLink
			p := f.create(t, in)
			r := f.getAs(t, nil, postPath(p))
			r.wantStatus(t, http.StatusOK)
			r.wantContains(t,
				`<meta property="og:title" content="`+title+`">`,
				`<meta property="og:description" content="`+tc.fact+`">`,
				`<meta property="og:image:alt" content="`+title+`">`,
			)
			if img := ogImage(t, r); !strings.HasPrefix(img, "/og/p/"+p.ID+".png?v=") {
				t.Errorf("og:image = %q, want generated card", img)
			}
		})
	}
}

func TestPostCardImage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	public, private := posts.VisibilityLink, posts.VisibilityPrivate
	open := f.create(t, posts.CreateInput{Title: "Open note", Format: posts.FormatMarkdown, BodyMarkdown: "Shared notes", Visibility: public})
	diary := f.create(t, posts.CreateInput{Title: "Own diary", Format: posts.FormatMarkdown, BodyMarkdown: "Private notes", Visibility: private})
	draft := f.create(t, posts.CreateInput{Title: "Draft", Format: posts.FormatMarkdown, BodyMarkdown: "Draft notes", Visibility: public, Status: posts.StatusDraft})
	bobs := f.create(t, posts.CreateInput{Actor: f.env.Actor(f.bob.id), Title: "Bob diary", Visibility: private})

	wantCard(t, f, "/og/p/"+open.ID+".png?v=stale", "private, no-store") // the version only busts caches
	for _, path := range []string{
		"/og/p/" + diary.ID + ".png",
		"/og/p/" + draft.ID + ".png",
		"/og/p/" + bobs.ID + ".png",
		"/og/p/nope.png",
		"/og/p/" + open.ID + ".jpg",
		"/og/p/.png",
	} {
		wantNoCard(t, f, path)
	}

	// Made private, the card is gone at once.
	if _, err := f.svc.SetVisibility(context.Background(), f.env.Actor(f.alice.id), open.ID, private, "web"); err != nil {
		t.Fatal(err)
	}
	wantNoCard(t, f, "/og/p/"+open.ID+".png")

	// A disabled owner's public posts lose their cards with their pages.
	other := f.create(t, posts.CreateInput{Actor: f.env.Actor(f.bob.id), Title: "Bob open", Visibility: public})
	wantCard(t, f, "/og/p/"+other.ID+".png", "private, no-store")
	if err := f.env.Identity.SetDisabled(context.Background(), f.adminID, f.bob.id, true); err != nil {
		t.Fatal(err)
	}
	wantNoCard(t, f, "/og/p/"+other.ID+".png")
}

// A post's card is never stored and carries no validator, so every GET, HEAD
// and conditional request is authorized again: unpublishing or making the
// post private answers 404, never a cached image or 304. The site card,
// which names no post, stays cacheable.
func TestPostCardRevalidatesEachRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	p := f.create(t, posts.CreateInput{Title: "Open note", Format: posts.FormatMarkdown, BodyMarkdown: "Shared notes", Visibility: posts.VisibilityLink})
	path := "/og/p/" + p.ID + ".png?v=any"

	requests := map[string]func() *http.Request{
		"GET":  func() *http.Request { return httptest.NewRequest(http.MethodGet, path, nil) },
		"HEAD": func() *http.Request { return httptest.NewRequest(http.MethodHead, path, nil) },
		"conditional GET": func() *http.Request {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("If-None-Match", "*")
			req.Header.Set("If-Modified-Since", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
			return req
		},
	}
	check := func(state string, want int) {
		t.Helper()
		for name, req := range requests {
			r := f.do(t, nil, req())
			if r.status != want {
				t.Errorf("%s, %s: status = %d, want %d", state, name, r.status, want)
			}
			wantProtectedCardHeaders(t, r.header)
			if name == "HEAD" && want == http.StatusOK && r.body != "" {
				t.Errorf("%s, HEAD: response includes an image body", state)
			}
			if ct := r.header.Get("Content-Type"); (ct == "image/png") != (want == http.StatusOK) {
				t.Errorf("%s, %s: Content-Type = %q", state, name, ct)
			}
		}
	}

	check("link", http.StatusOK)
	if _, err := f.svc.SetStatus(ctx, f.env.Actor(f.alice.id), p.ID, posts.StatusDraft, "web"); err != nil {
		t.Fatal(err)
	}
	check("unpublished", http.StatusNotFound)
	if _, err := f.svc.SetStatus(ctx, f.env.Actor(f.alice.id), p.ID, posts.StatusPublished, "web"); err != nil {
		t.Fatal(err)
	}
	check("republished", http.StatusOK)
	if _, err := f.svc.SetVisibility(ctx, f.env.Actor(f.alice.id), p.ID, posts.VisibilityPrivate, "web"); err != nil {
		t.Fatal(err)
	}
	check("private", http.StatusNotFound)

	wantCard(t, f, "/og/site.png", "public, max-age=3600")
}

func wantProtectedCardHeaders(t *testing.T, h http.Header) {
	t.Helper()
	for k, want := range map[string]string{
		"Cache-Control": "private, no-store",
		"X-Robots-Tag":  "noindex",
		"ETag":          "",
		"Last-Modified": "",
	} {
		if got := h.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestUnsharedPagesHaveNoPreview(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// Pages that are not shared carry no preview.
	for _, path := range []string{"/", "/search?q=x"} {
		f.get(t, path).wantNotContains(t, `property="og:`)
	}
	f.get(t, "/no/such/page").wantNotContains(t, `property="og:`)
}

func postPath(p posts.Post) string { return "/p/" + p.Slug + "--" + p.ID }

// viewers are an anonymous reader, another signed-in user and the owner
// alice.
func (f fixture) viewers() []*account { return []*account{nil, &f.bob, &f.alice} }

func viewerName(a *account) string {
	if a == nil {
		return "anonymous"
	}
	return a.name
}
