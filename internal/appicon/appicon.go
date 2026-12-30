// Package appicon draws the Arto mark (the ui-mark a) as raster app icons:
// the web app's install icons and the desktop icons of each installation
// identity. Stable Arto and Arto Dev get different tiles so both can be
// installed side by side and told apart in a launcher or Dock.
package appicon

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"golang.org/x/image/vector"
)

// Icon colours, kept in step with the primitives in internal/ui/css/tokens.css
// (internal/ui tests check). Stable is the dark theme's a on its ground.
const (
	StableGround = "#152220" // --pine-950: the icon's own ground
	StableStem   = "#c6f135" // --lime-400: dark-theme --color-accent-line
	StableBowl   = "#eef6f2" // --pine-25: the icon's own paper
	DevGround    = "#e3c341" // --yellow-400
	DevMark      = "#0b0d14" // --ink-950: stem and bowl
)

// Palette is one icon's colours as #rrggbb.
type Palette struct{ Ground, Stem, Bowl string }

var (
	Stable = Palette{Ground: StableGround, Stem: StableStem, Bowl: StableBowl}
	Dev    = Palette{Ground: DevGround, Stem: DevMark, Bowl: DevMark}
)

// ForIdentity returns the desktop palette of an installation identity.
func ForIdentity(identity string) (Palette, error) {
	switch identity {
	case "arto":
		return Stable, nil
	case "arto-dev":
		return Dev, nil
	}
	return Palette{}, fmt.Errorf("appicon: unknown identity %q", identity)
}

// Square renders a size x size PNG: an opaque square of the palette's
// ground (transparent when ground is false) with the mark frac of size tall.
func Square(p Palette, size int, frac float64, ground bool) ([]byte, error) {
	g, stem, bowl, err := p.colours()
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	if ground {
		draw.Draw(img, img.Bounds(), image.NewUniform(g), image.Point{}, draw.Src)
	}
	Mark(img, size, frac, stem, bowl)
	return encode(img)
}

// tileMark is the desktop icon's mark height as a fraction of its side,
// the apple-touch icon's scale.
const tileMark = 0.48

// Tile renders the desktop icon at size: an unrounded, full-bleed square
// of the palette's ground (DESIGN.md rounds nothing) with the mark centred.
func Tile(p Palette, size int) ([]byte, error) { return Square(p, size, tileMark, true) }

// Desktop returns an identity's desktop icon as a 1024px PNG (Linux
// launchers) and an ICNS (macOS bundles). Both are deterministic.
func Desktop(identity string) (pngData, icns []byte, err error) {
	p, err := ForIdentity(identity)
	if err != nil {
		return nil, nil, err
	}
	pngData, err = Tile(p, 1024)
	if err != nil {
		return nil, nil, err
	}
	icns, err = ICNS(p)
	if err != nil {
		return nil, nil, err
	}
	return pngData, icns, nil
}

// icnsTypes are the PNG-backed ICNS entries macOS 10.7 and later read,
// largest first, with their pixel sizes.
var icnsTypes = []struct {
	kind string
	size int
}{
	{"ic10", 1024}, {"ic14", 512}, {"ic09", 512}, {"ic13", 256},
	{"ic08", 256}, {"ic07", 128}, {"ic12", 64}, {"ic11", 32},
}

// ICNS renders the palette's tile into an Apple icon image: the "icns"
// header, then one PNG entry per type, each with its big-endian length.
func ICNS(p Palette) ([]byte, error) {
	rendered := map[int][]byte{}
	var body bytes.Buffer
	for _, t := range icnsTypes {
		data, ok := rendered[t.size]
		if !ok {
			var err error
			if data, err = Tile(p, t.size); err != nil {
				return nil, err
			}
			rendered[t.size] = data
		}
		body.WriteString(t.kind)
		_ = binary.Write(&body, binary.BigEndian, uint32(8+len(data)))
		body.Write(data)
	}
	var out bytes.Buffer
	out.WriteString("icns")
	_ = binary.Write(&out, binary.BigEndian, uint32(8+body.Len()))
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

// Mark paints the ui-mark a (stem rect x 21 y 5 w 9 h 22, bowl circle
// cx 13 cy 16 r 11 on a 32-unit grid; the bowl over the stem) so it is
// frac of size tall, centred: the shapes' bounding box is centred on (16, 16).
func Mark(dst draw.Image, size int, frac float64, stem, bowl color.Color) {
	k := frac * float64(size) / 22
	at := func(u float64) float32 { return float32(float64(size)/2 + (u-16)*k) }
	z := vector.NewRasterizer(size, size)
	z.DrawOp = draw.Over

	z.MoveTo(at(21), at(5))
	z.LineTo(at(30), at(5))
	z.LineTo(at(30), at(27))
	z.LineTo(at(21), at(27))
	z.ClosePath()
	z.Draw(dst, dst.Bounds(), image.NewUniform(stem), image.Point{})

	// A circle from four cubic Béziers (control offset 0.5523 r).
	z.Reset(size, size)
	z.DrawOp = draw.Over
	const cx, cy, r, c = 13.0, 16.0, 11.0, 11.0 * 0.5522847498
	z.MoveTo(at(cx+r), at(cy))
	z.CubeTo(at(cx+r), at(cy+c), at(cx+c), at(cy+r), at(cx), at(cy+r))
	z.CubeTo(at(cx-c), at(cy+r), at(cx-r), at(cy+c), at(cx-r), at(cy))
	z.CubeTo(at(cx-r), at(cy-c), at(cx-c), at(cy-r), at(cx), at(cy-r))
	z.CubeTo(at(cx+c), at(cy-r), at(cx+r), at(cy-c), at(cx+r), at(cy))
	z.ClosePath()
	z.Draw(dst, dst.Bounds(), image.NewUniform(bowl), image.Point{})
}

// Hex parses an opaque #rrggbb colour.
func Hex(s string) (color.NRGBA, error) {
	var r, g, b uint8
	if len(s) != 7 {
		return color.NRGBA{}, fmt.Errorf("colour %q: want #rrggbb", s)
	}
	if _, err := fmt.Sscanf(s, "#%02x%02x%02x", &r, &g, &b); err != nil {
		return color.NRGBA{}, fmt.Errorf("colour %q: %w", s, err)
	}
	return color.NRGBA{R: r, G: g, B: b, A: 255}, nil
}

func (p Palette) colours() (ground, stem, bowl color.NRGBA, err error) {
	if ground, err = Hex(p.Ground); err != nil {
		return
	}
	if stem, err = Hex(p.Stem); err != nil {
		return
	}
	bowl, err = Hex(p.Bowl)
	return
}

func encode(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
