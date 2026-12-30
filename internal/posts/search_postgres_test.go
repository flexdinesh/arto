package posts_test

import (
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

// The tsvector index weighs a title match above a body match.
func TestPostgresIndexRanksTitleFirst(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.create(t, posts.CreateInput{Title: "Unrelated", BodyMarkdown: "We tuned the sqlite & WAL settings for sqlite."})
	inTitle := f.create(t, posts.CreateInput{Title: "SQLite tips", BodyMarkdown: "Some notes on databases."})
	res, err := f.svc.Search(t.Context(), posts.SearchQuery{Actor: f.act(f.owner), Q: "sqli"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 2 || res.Hits[0].ID != inTitle.ID {
		t.Fatalf("hits = %v, want title hit %s first", hitIDs(res.Hits), inTitle.ID)
	}
}
