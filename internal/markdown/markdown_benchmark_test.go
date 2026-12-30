package markdown

import (
	"strings"
	"testing"
)

func BenchmarkRender(b *testing.B) {
	page := "# A publishing workflow\n\n" + strings.Repeat(
		"## Keeping revisions useful\n\n"+
			"A revision keeps the **source** and searchable explanation together. "+
			"Readers can follow [the guide](https://example.com/guide) and compare changes.\n\n"+
			"> Publish a clear explanation alongside the example.\n\n"+
			"- Draft the page\n- Review its revision\n- Publish when ready\n\n"+
			"| State | Visible |\n| --- | --- |\n| Draft | Owner |\n| Public | Everyone |\n\n"+
			"```go\nfunc title() string {\n\treturn \"Revision history\"\n}\n```\n\n", 8)
	mermaid := "# Publishing\n\nA draft passes through review before publishing.\n\n" +
		"```mermaid\nflowchart LR\n  Draft --> Review\n  Review --> Published\n  Review --> Draft\n```\n"
	for _, tc := range []struct {
		name string
		src  string
	}{
		{name: "Page", src: page},
		{name: "Mermaid", src: mermaid},
	} {
		b.Run(tc.name, func(b *testing.B) {
			// Warm shared renderer state, including Ondine's one-time compilation,
			// and reject a fallback that would silently benchmark a failed diagram.
			got, err := Render(tc.src)
			if err != nil {
				b.Fatal(err)
			}
			if tc.name == "Mermaid" && (!strings.Contains(got.HTML, "<svg") || strings.Contains(got.HTML, "diagram-error")) {
				b.Fatal("Mermaid fixture did not render an SVG")
			}
			b.ReportAllocs()
			b.SetBytes(int64(len(tc.src)))
			for b.Loop() {
				if _, err := Render(tc.src); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
