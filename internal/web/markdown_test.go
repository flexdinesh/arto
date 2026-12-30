package web_test

import (
	"mime"
	"net/http"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func TestMarkdownDocumentAccess(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const source = "The literal tag is `<script>alert(1)</script>`.\r\n"
	for _, tc := range []struct {
		name       string
		status     posts.Status
		visibility posts.Visibility
	}{
		{"private", posts.StatusPublished, posts.VisibilityPrivate},
		{"link", posts.StatusPublished, posts.VisibilityLink},
		{"draft", posts.StatusDraft, posts.VisibilityLink},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := f.create(t, posts.CreateInput{
				Title: tc.name, Format: posts.FormatMarkdown, BodyMarkdown: source,
				Status: tc.status, Visibility: tc.visibility,
			})
			raw := "/_/md/" + p.ID
			postPage := postPath(p)
			sourcePage := postPage + "?view=source"
			detailsPage := postPage + "?panel=details"
			for _, viewer := range []*account{&f.alice, &f.bob, nil} {
				ok := viewer == &f.alice || tc.name == "link"
				got := f.getAs(t, viewer, raw)
				if !ok {
					got.wantStatus(t, http.StatusNotFound)
					got.wantNotContains(t, "alert(1)")
					denied := http.StatusNotFound
					if viewer == nil {
						denied = http.StatusSeeOther
					}
					page := f.getAs(t, viewer, sourcePage)
					page.wantStatus(t, denied)
					page.wantNotContains(t, "alert(1)")
					details := f.getAs(t, viewer, detailsPage)
					details.wantStatus(t, denied)
					details.wantNotContains(t, "Written by")
					continue
				}
				got.wantStatus(t, http.StatusOK)
				if got.body != source {
					t.Errorf("download = %q, want original source %q", got.body, source)
				}
				for name, want := range map[string]string{
					"Cache-Control":           "private, no-store",
					"Content-Type":            "text/markdown; charset=utf-8",
					"Content-Security-Policy": "default-src 'none'; sandbox",
					"X-Content-Type-Options":  "nosniff",
				} {
					if actual := got.header.Get(name); actual != want {
						t.Errorf("%s = %q, want %q", name, actual, want)
					}
				}
				disposition, params, err := mime.ParseMediaType(got.header.Get("Content-Disposition"))
				if err != nil || disposition != "attachment" || params["filename"] != p.Slug+".md" {
					t.Errorf("Content-Disposition = %q", got.header.Get("Content-Disposition"))
				}
				page := f.getAs(t, viewer, sourcePage)
				page.wantStatus(t, http.StatusOK)
				page.wantNotContains(t, "<script>alert(1)</script>")
				details := f.getAs(t, viewer, detailsPage)
				details.wantStatus(t, http.StatusOK)
				if viewer == nil {
					page.wantContains(t, "`&lt;script&gt;alert(1)&lt;/script&gt;`", `href="/_/source/`+p.ID+`"`)
					details.wantContains(t, "Written by Alice Reader")
					details.wantNotContains(t, "Share preview", "Copy artifact ID", "/revisions/", `/status"`, `/visibility"`)
				}
			}
			if tc.name == "link" {
				if _, err := f.svc.SetVisibility(t.Context(), f.env.Actor(f.alice.id), p.ID, posts.VisibilityPrivate, "web"); err != nil {
					t.Fatal(err)
				}
				f.getAs(t, nil, raw).wantStatus(t, http.StatusNotFound)
			}
		})
	}
	p := f.create(t, posts.CreateInput{Title: "Page", BodyMarkdown: "**Content**", Visibility: posts.VisibilityLink})
	f.get(t, "/_/md/"+p.ID).wantStatus(t, http.StatusNotFound)
}
