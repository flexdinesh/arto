package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func BenchmarkFileReaderRoutes(b *testing.B) {
	f := newFixture(b)
	actor := f.env.Actor(f.alice.id)
	// More than 5,000 lines exercises paged comparison. The long opening
	// row forces a continuation even though the rest of the lines are short.
	source := strings.Repeat("雪", 25_000) + "\r\n" + strings.Repeat("synthetic row\n", 6_000) + "tail"
	p := createTXT(b, f, actor, posts.VisibilityPrivate, posts.StatusPublished, "before replacement\n")
	_, err := f.svc.UpdateArtifactFile(b.Context(), posts.UpdateInput{Actor: actor, ID: p.ID, ExpectedVersion: 1},
		posts.FormatTXT, &posts.FileSource{Text: &source}, posts.ValidateTXT)
	if err != nil {
		b.Fatal(err)
	}
	saved, err := f.svc.Get(b.Context(), actor, p.ID)
	if err != nil {
		b.Fatal(err)
	}
	for _, request := range []struct{ name, path string }{
		{"first_open", postPath(saved)},
		{"metadata_search", "/_/api/v1/search?q=notes"},
		{"navigation", fileRoute(p.ID, 2, false, "page") + "?line=6002"},
		{"download", fileRoute(p.ID, 2, false, "original")},
		{"revision_compare", "/p/" + p.ID + "/revisions/2/diff"},
	} {
		b.Run(request.name, func(b *testing.B) {
			b.ReportAllocs()
			largest := 0
			for b.Loop() {
				r := httptest.NewRequestWithContext(b.Context(), http.MethodGet, request.path, nil)
				r.AddCookie(&http.Cookie{Name: "arto_session", Value: f.alice.session})
				w := httptest.NewRecorder()
				f.handler.ServeHTTP(w, r)
				if w.Code != http.StatusOK {
					b.Fatalf("%s: %d", request.name, w.Code)
				}
				largest = max(largest, w.Body.Len())
			}
			b.ReportMetric(float64(largest), "max-response-B")
		})
	}
}
