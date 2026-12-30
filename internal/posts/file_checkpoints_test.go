package posts_test

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestTXTCheckpointRoundTrip(t *testing.T) {
	t.Parallel()
	testkit.EachEngine(t, func(t *testing.T, env *testkit.Env) {
		u := env.Owner(t, "author", "Author")
		env.Persona(t, u.ID, "writer", "Writer")
		a := env.Actor(u.ID)
		const stride = 64 * 1024
		// The first stride crosses UTF-8. The next crosses CRLF.
		source := "\uFEFF" + strings.Repeat("a", stride-4) + "🚀" + strings.Repeat("b", stride-1) + "\r\n\nlast"
		name := "mixed.txt"
		p, err := env.Posts.CreateArtifactFile(t.Context(), posts.CreateInput{Actor: a, Persona: "writer", Format: posts.FormatTXT},
			posts.FileSource{Name: name, Text: &source}, posts.ValidateTXT)
		if err != nil {
			t.Fatal(err)
		}
		d := readFile(t, env.Posts, a, p.ID, p.Version, true, source)
		want := []posts.FileCheckpoint{
			{Line: 1, Offset: stride + 3, Continued: true},
			{Line: 2, Offset: 2*stride + 4},
		}
		if !slices.Equal(d.Checkpoints, want) || d.Lines != 3 {
			t.Fatalf("checkpoints: %+v, lines %d, want %+v, lines 3", d.Checkpoints, d.Lines, want)
		}
		for _, c := range d.Checkpoints {
			if !utf8.RuneStart(source[c.Offset]) || source[c.Offset-1:c.Offset+1] == "\r\n" {
				t.Fatalf("checkpoint at unsafe boundary: %+v", c)
			}
		}
		if _, err := env.DB.Write.ExecContext(t.Context(), "UPDATE posts SET render_version = 0 WHERE id = $1", p.ID); err != nil {
			t.Fatal(err)
		}
		if count, err := env.Posts.RerenderStale(t.Context()); err != nil || count != 0 {
			t.Fatalf("startup rerender saw TXT: %d, %v", count, err)
		}
	})
}
