// Package appicon draws the Arto mark (the ui-mark a) as app icons: the web
// app's favicon and install icons, and the desktop icons of each installation
// identity. Stable and dev get different palettes so both can be installed or
// open side by side and told apart in a tab, launcher or Dock.
package appicon

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strconv"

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

// Shape is the ground behind the mark. Each platform gets the one it does not
// draw itself.
type Shape int

const (
	// Bare has no ground and fills the canvas: the notification badge.
	Bare Shape = iota
	// Themed has no ground and keeps to the mask's safe zone: the silhouette
	// Android tints for themed home screens.
	Themed
	// Square is full bleed, for platforms that mask icons: macOS, iOS and
	// Android. macOS 26 and later puts a grey plate behind the small sizes of
	// an icon that arrives already rounded.
	Square
	// Rounded fills the canvas with its own corners, for platforms that draw
	// the file as it is: browser tabs, and web apps on Windows and Linux.
	Rounded
	// Inset is Rounded with the margin Linux launchers expect.
	Inset
)

// The rounded ground on the mark's 32-unit grid.
const (
	gridSide    = 32.0
	cornerUnits = 7.0
	insetUnits  = 3.0 // each side: 26 of 32 units, GNOME's 104 of 128px
)

// roundedMark is the mark's height as a fraction of a rounded tile. Half
// puts its edges on whole pixels at 16 and 32px.
const roundedMark = 0.5

// maskedMark keeps the mark's farthest corner (the stem's, 17.8 grid units
// from the centre) inside the 80% circle a mask may cut to.
const maskedMark = 0.48

// ground returns the tile's offset and side for a size px canvas, and its
// corner radius.
func (s Shape) ground(size int) (offset, side, radius float64) {
	side = float64(size)
	switch s {
	case Rounded:
		radius = side * cornerUnits / gridSide
	case Inset:
		offset = side * insetUnits / gridSide
		side -= 2 * offset
		radius = side * cornerUnits / gridSide
	}
	return offset, side, radius
}

// markScale is the mark's height as a fraction of the tile's side.
func (s Shape) markScale() float64 {
	switch s {
	case Bare:
		return 22 / gridSide // the mark's own height on its grid
	case Rounded, Inset:
		return roundedMark
	}
	return maskedMark
}

// Render draws a size x size PNG of the mark on the shape's ground.
func Render(p Palette, size int, shape Shape) ([]byte, error) {
	g, stem, bowl, err := p.colours()
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	offset, side, radius := shape.ground(size)
	switch shape {
	case Bare, Themed:
	case Square:
		draw.Draw(img, img.Bounds(), image.NewUniform(g), image.Point{}, draw.Src)
	default:
		roundedRect(img, offset, side, radius, g)
	}
	Mark(img, size, shape.markScale()*side/float64(size), stem, bowl)
	return encode(img)
}

// SVG draws the rounded tile as the favicon.
func SVG(p Palette) []byte {
	const k = roundedMark * gridSide / 22
	at := func(u float64) string { return number(gridSide/2 + (u-16)*k) }
	return fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32">`+
		`<rect fill="%s" width="32" height="32" rx="%s"/>`+
		`<rect fill="%s" x="%s" y="%s" width="%s" height="%s"/>`+
		`<circle fill="%s" cx="%s" cy="%s" r="%s"/></svg>`+"\n",
		p.Ground, number(cornerUnits), p.Stem, at(21), at(5), number(9*k), number(22*k),
		p.Bowl, at(13), at(16), number(11*k))
}

func number(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) }

// icoSizes are the favicon.ico entries: tabs, high-density tabs and Windows
// shortcuts.
var icoSizes = []int{16, 32, 48}

// ICO renders the rounded tile into a favicon.ico of PNG entries, for
// clients that ask for that path or cannot read an SVG icon.
func ICO(p Palette) ([]byte, error) {
	var dir, body bytes.Buffer
	_ = binary.Write(&dir, binary.LittleEndian, []uint16{0, 1, uint16(len(icoSizes))})
	offset := 6 + 16*len(icoSizes)
	for _, size := range icoSizes {
		data, err := Render(p, size, Rounded)
		if err != nil {
			return nil, err
		}
		dir.Write([]byte{byte(size), byte(size), 0, 0})
		_ = binary.Write(&dir, binary.LittleEndian, []uint16{1, 32})
		_ = binary.Write(&dir, binary.LittleEndian, []uint32{uint32(len(data)), uint32(offset + body.Len())})
		body.Write(data)
	}
	return append(dir.Bytes(), body.Bytes()...), nil
}

// Desktop returns an identity's desktop icon as a 1024px PNG (Linux
// launchers: Inset) and an ICNS (macOS bundles: Square). Both are
// deterministic.
func Desktop(identity string) (pngData, icns []byte, err error) {
	p, err := ForIdentity(identity)
	if err != nil {
		return nil, nil, err
	}
	pngData, err = Render(p, 1024, Inset)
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

// ICNS renders the palette's square into an Apple icon image: the "icns"
// header, then one PNG entry per type, each with its big-endian length.
func ICNS(p Palette) ([]byte, error) {
	rendered := map[int][]byte{}
	var body bytes.Buffer
	for _, t := range icnsTypes {
		data, ok := rendered[t.size]
		if !ok {
			var err error
			if data, err = Render(p, t.size, Square); err != nil {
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

// arc is the control offset of a quarter circle drawn as a cubic Bézier, as a
// fraction of its radius.
const arc = 0.5522847498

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

	// A circle from four cubic Béziers.
	z.Reset(size, size)
	z.DrawOp = draw.Over
	const cx, cy, r, c = 13.0, 16.0, 11.0, 11.0 * arc
	z.MoveTo(at(cx+r), at(cy))
	z.CubeTo(at(cx+r), at(cy+c), at(cx+c), at(cy+r), at(cx), at(cy+r))
	z.CubeTo(at(cx-c), at(cy+r), at(cx-r), at(cy+c), at(cx-r), at(cy))
	z.CubeTo(at(cx-r), at(cy-c), at(cx-c), at(cy-r), at(cx), at(cy-r))
	z.CubeTo(at(cx+c), at(cy-r), at(cx+r), at(cy-c), at(cx+r), at(cy))
	z.ClosePath()
	z.Draw(dst, dst.Bounds(), image.NewUniform(bowl), image.Point{})
}

// roundedRect fills a square of side px at (offset, offset) with circular
// corners.
func roundedRect(dst draw.Image, offset, side, radius float64, fill color.Color) {
	b := dst.Bounds()
	z := vector.NewRasterizer(b.Dx(), b.Dy())
	lo, hi := float32(offset), float32(offset+side)
	r, c := float32(radius), float32(radius*(1-arc))
	z.MoveTo(lo+r, lo)
	z.LineTo(hi-r, lo)
	z.CubeTo(hi-c, lo, hi, lo+c, hi, lo+r)
	z.LineTo(hi, hi-r)
	z.CubeTo(hi, hi-c, hi-c, hi, hi-r, hi)
	z.LineTo(lo+r, hi)
	z.CubeTo(lo+c, hi, lo, hi-c, lo, hi-r)
	z.LineTo(lo, lo+r)
	z.CubeTo(lo, lo+c, lo+c, lo, lo+r, lo)
	z.ClosePath()
	z.Draw(dst, b, image.NewUniform(fill), image.Point{})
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
