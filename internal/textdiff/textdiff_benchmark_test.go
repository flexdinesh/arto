package textdiff

import (
	"fmt"
	"slices"
	"testing"
)

func BenchmarkLines(b *testing.B) {
	b.Run("SmallEdits", func(b *testing.B) {
		before := make([]string, 256)
		for i := range before {
			before[i] = fmt.Sprintf("Paragraph %d explains one step of the publishing workflow.", i)
		}
		after := slices.Clone(before)
		after[32] = "The review step now includes a preview."
		after[128] = "The author can compare the current draft with an earlier revision."
		after[224] = "Publishing preserves the explanation and its source together."
		b.ReportAllocs()
		for b.Loop() {
			Lines(before, after)
		}
	})
	b.Run("Disjoint", func(b *testing.B) {
		before, after := make([]string, 1024), make([]string, 1024)
		for i := range before {
			before[i] = fmt.Sprintf("Original paragraph %d of the article.", i)
			after[i] = fmt.Sprintf("Replacement paragraph %d in the rewrite.", i)
		}
		b.ReportAllocs()
		for b.Loop() {
			Lines(before, after)
		}
	})
}
