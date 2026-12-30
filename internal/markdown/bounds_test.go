package markdown

import (
	"strings"
	"testing"
	"time"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
)

// Bodies within the source limit that would render to far more HTML than
// they hold stop at the limits and keep their source readable.
func TestRenderBounds(t *testing.T) {
	t.Parallel()
	wide := strings.Repeat("|a", 300) + "|\n" + strings.Repeat("|-", 300) + "|\n" + strings.Repeat("|a\n", 32_000)
	for name, src := range map[string]string{
		"padded table":        wide,
		"padded table quoted": "> " + strings.ReplaceAll(strings.TrimSpace(wide), "\n", "\n> "),
		"reference links":     "[a]: http://example.com/" + strings.Repeat("x", 8_000) + "\n\n" + strings.Repeat("[a] ", 20_000),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, err := Render(src)
			if err != nil {
				t.Fatal(err)
			}
			if !r.TooLarge || len(r.HTML) > MaxHTMLBytes || !strings.Contains(r.HTML, "too large to render") {
				t.Fatalf("TooLarge = %v with %d bytes of HTML, want the bounded fallback", r.TooLarge, len(r.HTML))
			}
		})
	}
	r, err := Render("| a | b |\n|---|---|\n" + strings.Repeat("| 1 | 2 |\n", 5_000))
	if err != nil || r.TooLarge || strings.Count(r.HTML, "<tr>") != 5_001 {
		t.Fatalf("a large ordinary table: TooLarge = %v, rows = %d, err = %v", r.TooLarge, strings.Count(r.HTML, "<tr>"), err)
	}
}

// Repeated headings get the ids goldmark would give them, so links to
// stored posts keep working.
func TestUniqueIDsMatchGoldmark(t *testing.T) {
	t.Parallel()
	ours, theirs := newUniqueIDs(), parser.NewContext().IDs()
	for _, h := range []string{"a", "A", "a-1", "a", "a", " Two words ", "two_words", "é", "", "é", "a-1", "a"} {
		got, want := string(ours.Generate([]byte(h), ast.KindHeading)), string(theirs.Generate([]byte(h), ast.KindHeading))
		if got != want {
			t.Fatalf("id of %q = %q, want %q", h, got, want)
		}
	}
}

// Headings that repeat "Slide" once kept generating refused slide-N ids
// forever.
func TestRepeatedSlideHeadingsFinish(t *testing.T) {
	t.Parallel()
	done := make(chan Rendered, 1)
	go func() {
		r, _ := RenderSlides("# Slide\n\n---\n\n# Slide\n\n---\n\n# Slide\n")
		done <- r
	}()
	select {
	case r := <-done:
		if r.Slides != 3 {
			t.Fatalf("slides = %d, want 3", r.Slides)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("rendering repeated slide headings did not finish")
	}
}
