// Package ogimage renders Open Graph preview cards (1200×630 PNG): a white
// canvas with a lime band along the bottom, the wordmark and the instance host
// along the top, a headline or document excerpt, a byline and a caps meta
// label. Geist sets the frame and the prose, JetBrains Mono the machine
// values, as on the site. The pure Go renderer embeds static TTFs (see
// fonts/) and needs no system fonts or network.
package ogimage

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Version identifies the card layout. Bump it whenever the output changes so
// cached images and og:image URLs are refreshed.
const Version = 11

// Card dimensions in pixels (the Open Graph recommended size).
const (
	Width  = 1200
	Height = 630
)

// Card is the content of one preview image. Every field may be empty.
type Card struct {
	Site    string // wordmark text, e.g. "arto"
	Host    string // instance host, top right, e.g. "arto.example.com"
	Title   string // headline
	Excerpt string // prose headline without a title, otherwise a short subtitle
	Byline  string // line under the headline, e.g. "Alice’s agent using Claude Ops persona"
	Meta    string // caps label at the foot, e.g. "Markdown · 41 words"
}

// The site's light theme (tokens.css).
var (
	paper  = color.RGBA{0xff, 0xff, 0xff, 0xff} // surface
	ink    = color.RGBA{0x0b, 0x0d, 0x14, 0xff} // text (ink-950)
	ink2   = color.RGBA{0x3d, 0x42, 0x50, 0xff} // text-2 (ink-700)
	ink3   = color.RGBA{0x5b, 0x61, 0x70, 0xff} // text-3 (ink-600)
	accent = color.RGBA{0x65, 0xa3, 0x0d, 0xff} // accent-line (lime-600); the a's stem
	signal = color.RGBA{0xc6, 0xf1, 0x35, 0xff} // lime; the bottom band
)

//go:embed fonts/*.ttf
var fontFS embed.FS

// fonts: Geist at three weights for the frame and prose, JetBrains Mono for
// machine values.
type fonts struct{ medium, bold, extraBold, mono *opentype.Font }

var loadFonts = sync.OnceValues(func() (fonts, error) {
	var f fonts
	for _, l := range []struct {
		dst  **opentype.Font
		name string
	}{
		{&f.medium, "geist-medium.ttf"},
		{&f.bold, "geist-bold.ttf"},
		{&f.extraBold, "geist-extrabold.ttf"},
		{&f.mono, "jetbrains-mono-medium.ttf"},
	} {
		data, err := fontFS.ReadFile("fonts/" + l.name)
		if err != nil {
			return f, err
		}
		if *l.dst, err = opentype.Parse(data); err != nil {
			return f, fmt.Errorf("%s: %w", l.name, err)
		}
	}
	return f, nil
})

// Layout, in pixels.
const (
	padX      = 80 // text inset from the left and right edges
	textLeft  = padX
	textRight = Width - padX
	textWidth = textRight - textLeft
	markTop   = 72  // the wordmark's top
	markSize  = 52  // the mark's height
	headTop   = 200 // first headline line's top
	band      = 16  // lime band along the bottom edge
	metaBase  = Height - band - 64
	bylineGap = 50                                       // baseline to baseline, byline to meta
	headGap   = 56                                       // headline's last line bottom to byline baseline, at least
	headRoom  = metaBase - bylineGap - headGap - headTop // headline height
)

// Render draws c as a PNG.
func Render(c Card) ([]byte, error) {
	return renderCard(c, drawHeadline, drawFoot)
}

func renderCard(c Card, steps ...func(*image.RGBA, fonts, Card) error) ([]byte, error) {
	f, err := loadFonts()
	if err != nil {
		return nil, fmt.Errorf("ogimage: load fonts: %w", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, Width, Height))
	fill(img, img.Bounds(), paper)
	fill(img, image.Rect(0, Height-band, Width, Height), signal)

	if err := drawTop(img, f, c); err != nil {
		return nil, err
	}
	for _, step := range steps {
		if err := step(img, f, c); err != nil {
			return nil, err
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("ogimage: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// face is a sized font with its letter spacing in pixels.
type face struct {
	font.Face
	track fixed.Int26_6
}

func newFace(f *opentype.Font, size, trackEm float64) (face, error) {
	ff, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return face{}, fmt.Errorf("ogimage: face: %w", err)
	}
	return face{Face: ff, track: fixed.Int26_6(math.Round(size * trackEm * 64))}, nil
}

// drawTop draws the mark (a lowercase a: square lime stem, ink bowl, as in
// favicon.svg) and the site name at the left, and the host at the right, on
// one baseline.
func drawTop(img *image.RGBA, f fonts, c Card) error {
	// The site's 32-unit mark at 2x, cropped to its ink so the bowl sits
	// flush with the headline and centred in the mark's row.
	const markWidth, markInk = 56, 44
	inkTop := markTop + (markSize-markInk)/2
	fill(img, image.Rect(textLeft+38, inkTop, textLeft+markWidth, inkTop+markInk), accent)
	fillDisc(img, float64(textLeft+22), float64(inkTop+22), 22, ink)

	name, err := newFace(f.extraBold, 36, -0.025)
	if err != nil {
		return err
	}
	defer name.Close()
	baseline := markTop + (markSize+name.Metrics().CapHeight.Round())/2
	nameRight := textLeft + markWidth + 14
	if site := strings.TrimSpace(c.Site); site != "" {
		drawText(img, name, site, nameRight, baseline, ink)
		nameRight += measure(name, site).Ceil()
	}

	host := strings.TrimSpace(c.Host)
	if host == "" {
		return nil
	}
	mono, err := newFace(f.mono, 24, 0)
	if err != nil {
		return err
	}
	defer mono.Close()
	room := textRight - nameRight - 48
	if room <= 0 {
		return nil
	}
	host = fitLine(mono, host, room)
	drawText(img, mono, host, textRight-measure(mono, host).Ceil(), baseline, ink3)
	return nil
}

// headStyle is one candidate size for the headline.
type headStyle struct {
	size, leading, trackEm float64
}

func drawHeadline(img *image.RGBA, f fonts, c Card) error {
	text, typeface, most := strings.TrimSpace(c.Title), f.bold, headRoom
	room := headRoom
	subtitle := ""
	if text != "" && c.Excerpt != "" {
		subtitle = strings.Join(strings.Fields(c.Excerpt), " ")
		room -= 60
	}
	styles := []headStyle{{84, 1.08, -0.03}, {76, 1.08, -0.03}, {68, 1.1, -0.03}, {60, 1.1, -0.025}, {54, 1.12, -0.025}}
	if text == "" {
		// An excerpt is prose: at most three lines, so it reads as a lede.
		text, typeface = strings.TrimSpace(c.Excerpt), f.medium
		styles = []headStyle{{52, 1.3, -0.015}, {46, 1.32, -0.01}, {42, 1.35, -0.01}}
		most = 3
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return nil
	}
	var fc face
	var lines []string
	var lineH int
	for i, s := range styles {
		if fc.Face != nil {
			fc.Close()
		}
		var err error
		if fc, err = newFace(typeface, s.size, s.trackEm); err != nil {
			return err
		}
		lineH = int(math.Round(s.size * s.leading))
		var fits bool
		lines, fits = wrap(fc, text, textWidth, max(1, min(most, room/lineH)))
		if fits || i == len(styles)-1 {
			break
		}
	}
	defer fc.Close()
	// Centre each line's cap height and descent in its line box.
	m := fc.Metrics()
	ascent := m.Ascent.Ceil()
	half := (lineH - (m.Ascent + m.Descent).Ceil()) / 2
	for i, line := range lines {
		drawText(img, fc, line, textLeft, headTop+half+ascent+i*lineH, ink)
	}
	if subtitle != "" {
		sub, err := newFace(f.medium, 34, 0)
		if err != nil {
			return err
		}
		defer sub.Close()
		drawText(img, sub, fitLine(sub, subtitle, textWidth), textLeft, headTop+len(lines)*lineH+46, ink2)
	}
	return nil
}

func drawFoot(img *image.RGBA, f fonts, c Card) error {
	if err := drawByline(img, f, c); err != nil {
		return err
	}
	label := strings.ToUpper(strings.TrimSpace(c.Meta))
	if label == "" {
		return nil
	}
	caps, err := newFace(f.medium, 22, 0.07)
	if err != nil {
		return err
	}
	defer caps.Close()
	drawText(img, caps, fitLine(caps, label, textWidth), textLeft, metaBase, ink3)
	return nil
}

// drawByline draws the byline in the prose type on one line above the meta
// label.
func drawByline(img *image.RGBA, f fonts, c Card) error {
	by := strings.TrimSpace(c.Byline)
	if by == "" {
		return nil
	}
	prose, err := newFace(f.medium, 30, -0.01)
	if err != nil {
		return err
	}
	defer prose.Close()
	drawText(img, prose, fitLine(prose, by, textWidth), textLeft, metaBase-bylineGap, ink2)
	return nil
}

// fitLine returns s, ellipsized to fit width on one line.
func fitLine(fc face, s string, width int) string {
	if measure(fc, s).Ceil() <= width {
		return s
	}
	return ellipsize(fc, []string{s}, width)[0]
}

// wrap breaks text into at most maxLines lines no wider than width. It
// reports whether everything fit; when it did not, the last line ends in an
// ellipsis.
func wrap(fc face, text string, width, maxLines int) ([]string, bool) {
	fits := func(s string) bool { return measure(fc, s).Ceil() <= width }
	var lines []string
	line := ""
	words := strings.Fields(text)
	for i := 0; i < len(words); i++ {
		w := words[i]
		next := w
		if line != "" {
			next = line + " " + w
		}
		if fits(next) {
			line = next
			continue
		}
		if line == "" {
			// A single word wider than the line: split it by runes.
			head, tail := splitWord(fc, w, width)
			lines = append(lines, head)
			words[i] = tail
			i--
		} else {
			lines = append(lines, line)
			line = ""
			i--
		}
		if len(lines) == maxLines {
			return ellipsize(fc, lines, width), false
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	if len(lines) > maxLines {
		return ellipsize(fc, lines[:maxLines], width), false
	}
	return lines, true
}

func splitWord(fc face, w string, width int) (string, string) {
	n := 0
	for i := range w {
		if i > 0 && measure(fc, w[:i]).Ceil() > width {
			break
		}
		n = i
	}
	if n == 0 {
		_, size := utf8.DecodeRuneInString(w)
		n = size
	}
	return w[:n], w[n:]
}

func ellipsize(fc face, lines []string, width int) []string {
	last := strings.TrimRight(lines[len(lines)-1], " .,;:")
	for last != "" && measure(fc, last+"…").Ceil() > width {
		_, size := utf8.DecodeLastRuneInString(last)
		last = strings.TrimRight(last[:len(last)-size], " .,;:")
	}
	lines[len(lines)-1] = last + "…"
	return lines
}

// measure is the advance drawText gives s: glyph advances, kerning and the
// face's letter spacing between runes.
func measure(fc face, s string) fixed.Int26_6 {
	var w fixed.Int26_6
	prev := rune(-1)
	for _, r := range s {
		if prev >= 0 {
			w += fc.Kern(prev, r) + fc.track
		}
		adv, _ := fc.GlyphAdvance(r)
		w += adv
		prev = r
	}
	return w
}

// drawText draws s from x on baseline with kerning and the face's letter
// spacing.
func drawText(img *image.RGBA, fc face, s string, x, baseline int, c color.Color) {
	d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: fc.Face, Dot: fixed.P(x, baseline)}
	prev := rune(-1)
	for _, r := range s {
		if prev >= 0 {
			d.Dot.X += fc.Kern(prev, r) + fc.track
		}
		d.DrawString(string(r))
		prev = r
	}
}

// fill fills r with c.
func fill(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
}

// fillDisc fills a circle of radius r centred on (cx, cy), antialiased at
// the edge.
func fillDisc(img *image.RGBA, cx, cy, r float64, c color.RGBA) {
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			cover := min(1, max(0, r+0.5-math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)))
			if cover > 0 {
				blend(img, x, y, c, cover)
			}
		}
	}
}

func blend(img *image.RGBA, x, y int, c color.RGBA, a float64) {
	if a >= 1 {
		img.SetRGBA(x, y, c)
		return
	}
	bg := img.RGBAAt(x, y)
	mix := func(f, b uint8) uint8 { return uint8(float64(f)*a + float64(b)*(1-a) + 0.5) }
	img.SetRGBA(x, y, color.RGBA{mix(c.R, bg.R), mix(c.G, bg.G), mix(c.B, bg.B), 0xff})
}
