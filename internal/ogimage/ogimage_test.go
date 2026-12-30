package ogimage

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
)

func render(t *testing.T, c Card) image.Image {
	t.Helper()
	data, err := Render(c)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return decodePNG(t, data)
}

func decodePNG(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return img
}

func TestRenderProducesOpenGraphSizedPNG(t *testing.T) {
	t.Parallel()
	cases := map[string]Card{
		"long": {Site: strings.Repeat("s", 80), Host: strings.Repeat("h", 120), Title: strings.Repeat("Supercalifragilistic expialidocious ", 30),
			Byline: strings.Repeat("b", 200), Meta: strings.Repeat("x", 80)},
		"latin-ext": {Site: "arto", Title: "Zażółć gęślą jaźń: Ærøskøbing’s ŋ and ǅ"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			img := render(t, c)
			if b := img.Bounds(); b.Dx() != Width || b.Dy() != Height {
				t.Fatalf("size = %dx%d, want %dx%d", b.Dx(), b.Dy(), Width, Height)
			}
		})
	}
}

func TestRenderDrawsBandAndHeadline(t *testing.T) {
	t.Parallel()
	extended(t)
	blank := render(t, Card{})
	img := render(t, Card{Title: "Graceful shutdown"})
	if got := color.RGBAModel.Convert(img.At(Width/2, Height-band/2)); got != signal {
		t.Errorf("bottom band pixel = %v, want lime %v", got, signal)
	}
	if got := color.RGBAModel.Convert(img.At(Width/2, band*2)); got != paper {
		t.Errorf("top margin pixel = %v, want paper %v", got, paper)
	}
	if inked(img) <= inked(blank) {
		t.Error("a headline added no ink to the card")
	}
}

func TestCardSummaryBelowTitle(t *testing.T) {
	t.Parallel()
	c := Card{Title: "Order routing"}
	title := render(t, c)
	c.Excerpt = "In-stock orders go straight to dispatch."
	if inked(render(t, c)) <= inked(title) {
		t.Error("missing summary below title")
	}
}

// inked counts the pixels darker than paper, the mark and the text.
func inked(img image.Image) int {
	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if r, _, _, _ := img.At(x, y).RGBA(); r < 0x8000 {
				n++
			}
		}
	}
	return n
}

func TestWrapEllipsizesOverflow(t *testing.T) {
	t.Parallel()
	f, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	fc, err := newFace(f.bold, 76, -0.03)
	if err != nil {
		t.Fatal(err)
	}
	defer fc.Close()

	lines, fits := wrap(fc, "Short title", textWidth, 3)
	if !fits || len(lines) != 1 || lines[0] != "Short title" {
		t.Fatalf("short: lines=%q fits=%v", lines, fits)
	}

	lines, fits = wrap(fc, strings.Repeat("word ", 200), textWidth, 3)
	if fits || len(lines) != 3 {
		t.Fatalf("long: %d lines, fits=%v; want 3 lines, not fitting", len(lines), fits)
	}
	if !strings.HasSuffix(lines[2], "…") {
		t.Errorf("last line %q does not end in an ellipsis", lines[2])
	}
	for _, l := range lines {
		if w := measure(fc, l).Ceil(); w > textWidth {
			t.Errorf("line %q is %dpx wide, limit %d", l, w, textWidth)
		}
	}

	lines, _ = wrap(fc, strings.Repeat("a", 300), textWidth, 3)
	for _, l := range lines {
		if w := measure(fc, l).Ceil(); w > textWidth {
			t.Errorf("unbreakable word line is %dpx wide, limit %d", w, textWidth)
		}
	}
}

func TestFitLineEllipsizes(t *testing.T) {
	t.Parallel()
	f, err := loadFonts()
	if err != nil {
		t.Fatal(err)
	}
	fc, err := newFace(f.mono, 24, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer fc.Close()
	if got := fitLine(fc, "arto.dev", 400); got != "arto.dev" {
		t.Errorf("short line = %q, want it unchanged", got)
	}
	got := fitLine(fc, strings.Repeat("h", 100), 300)
	if !strings.HasSuffix(got, "…") || measure(fc, got).Ceil() > 300 {
		t.Errorf("long line = %q (%dpx), want an ellipsized line within 300px", got, measure(fc, got).Ceil())
	}
}

// extended skips t unless ARTO_EXTENDED=1, as mise run check:extended sets:
// slow rendering checks stay out of required validation (ADR 0032).
func extended(t *testing.T) {
	t.Helper()
	if os.Getenv("ARTO_EXTENDED") != "1" {
		t.Skip("slow rendering check: runs in mise run check:extended (ARTO_EXTENDED=1)")
	}
}
