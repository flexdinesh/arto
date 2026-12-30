package artifactimage_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/artifactimage"
	"github.com/flexdinesh/arto/internal/svgimage"
)

const webpFixture = "UklGRh4AAABXRUJQVlA4TBEAAAAvAUAAEA8Q8x8DGIwJiOh/BAA="

func TestRasterDerivativesAndByteLimit(t *testing.T) {
	t.Parallel()
	pixels := image.NewNRGBA(image.Rect(0, 0, 2000, 1000))
	for y := range 500 {
		for x := range 1000 {
			pixels.SetNRGBA(x, y, color.NRGBA{R: 245, A: 128})
		}
	}
	src := pngSource(t, pixels)
	src = insert(src, 33, pngChunk("tEXt", []byte("Comment\x00private image metadata")))
	got := parse(t, src, true)
	if got.MIME != "image/png" || got.Width != 2000 || got.Height != 1000 || got.Frames != 1 || got.Animated {
		t.Fatalf("PNG facts = %q %dx%d frames=%d animated=%v", got.MIME, got.Width, got.Height, got.Frames, got.Animated)
	}

	for _, tc := range []struct {
		name string
		a    artifactimage.Asset
		size image.Point
	}{
		{"detail", got.Detail, image.Pt(2000, 1000)},
		{"preview", got.Preview, image.Pt(1600, 800)},
		{"thumbnail", got.Thumbnail, image.Pt(480, 240)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.a.MIME != "image/png" || bytes.Contains(tc.a.Data, []byte("private image metadata")) {
				t.Fatalf("display MIME = %q or metadata retained", tc.a.MIME)
			}
			decoded := decodeAsset(t, tc.a)
			if decoded.Bounds().Size() != tc.size {
				t.Fatalf("bounds = %v, want %v", decoded.Bounds(), tc.size)
			}
			assertAlpha(t, decoded, image.Pt(2, 2), 128)
			assertAlpha(t, decoded, tc.size.Sub(image.Pt(2, 2)), 0)
		})
	}

	tiny := pngSource(t, image.NewGray(image.Rect(0, 0, 1, 1)))
	comment := make([]byte, artifactimage.MaxBytes-len(tiny)-12)
	copy(comment, "Comment\x00")
	for i := len("Comment\x00"); i < len(comment); i++ {
		comment[i] = 'x'
	}
	atLimit := insert(tiny, 33, pngChunk("tEXt", comment))
	valid := parse(t, atLimit, false)
	if valid.Width != 1 || valid.Height != 1 || valid.Detail.Data != nil || valid.Preview.Data != nil || valid.Thumbnail.Data != nil {
		t.Fatalf("validation facts = %+v", valid)
	}
	reject(t, append(atLimit, 'x'), "file_limit")
}

func TestJPEGNormalizesAllEXIFOrientations(t *testing.T) {
	t.Parallel()
	pixels := image.NewGray(image.Rect(0, 0, 48, 32))
	for y := range 32 {
		for x := range 48 {
			quadrant := x/24 + 2*(y/16)
			pixels.SetGray(x, y, color.Gray{Y: uint8(20 + 65*quadrant)})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, pixels, nil); err != nil {
		t.Fatal(err)
	}
	for i, corners := range [][4]int{
		{20, 85, 150, 215},
		{85, 20, 215, 150},
		{215, 150, 85, 20},
		{150, 215, 20, 85},
		{20, 150, 85, 215},
		{150, 20, 215, 85},
		{215, 85, 150, 20},
		{85, 215, 20, 150},
	} {
		orientation := i + 1
		var order binary.ByteOrder = binary.BigEndian
		marker := "MM"
		if i%2 == 0 {
			order = binary.LittleEndian
			marker = "II"
		}
		exif := append([]byte("Exif\x00\x00"+marker), make([]byte, 24)...)
		order.PutUint16(exif[8:], 42)
		order.PutUint32(exif[10:], 8)
		order.PutUint16(exif[14:], 1)
		order.PutUint16(exif[16:], 0x0112)
		order.PutUint16(exif[18:], 3)
		order.PutUint32(exif[20:], 1)
		order.PutUint16(exif[24:], uint16(orientation))
		app1 := append([]byte{0xff, 0xe1, 0, byte(len(exif) + 2)}, exif...)
		src := insert(buf.Bytes(), 2, app1)
		got := parse(t, src, true)
		w, h := 48, 32
		if orientation >= 5 {
			w, h = h, w
		}
		if got.Width != w || got.Height != h || got.MIME != "image/jpeg" || got.Detail.MIME != "image/jpeg" {
			t.Fatalf("orientation %d yielded %dx%d %s %s", orientation, got.Width, got.Height, got.MIME, got.Detail.MIME)
		}
		if bytes.Contains(got.Detail.Data, []byte("Exif\x00\x00")) {
			t.Fatalf("orientation %d retained EXIF", orientation)
		}
		decoded := decodeAsset(t, got.Detail)
		if decoded.Bounds().Size() != image.Pt(w, h) {
			t.Fatalf("orientation %d detail bounds = %v", orientation, decoded.Bounds())
		}
		for j, p := range []image.Point{{X: 5, Y: 5}, {X: w - 6, Y: 5}, {X: 5, Y: h - 6}, {X: w - 6, Y: h - 6}} {
			gray := int(color.GrayModel.Convert(decoded.At(p.X, p.Y)).(color.Gray).Y)
			if gray < corners[j]-4 || gray > corners[j]+4 {
				t.Fatalf("orientation %d corner %d = %d, want %d", orientation, j, gray, corners[j])
			}
		}
	}
	reject(t, buf.Bytes()[:buf.Len()-2], "invalid_image")
}

func TestStaticWebPDerivesAlphaPNG(t *testing.T) {
	t.Parallel()
	src := webpBytes(t)
	got := parse(t, src, true)
	if got.MIME != "image/webp" || got.Width != 2 || got.Height != 2 || got.Animated || got.Frames != 1 {
		t.Fatalf("WebP facts = %q %dx%d frames=%d animated=%v", got.MIME, got.Width, got.Height, got.Frames, got.Animated)
	}
	decoded := decodeAsset(t, got.Detail)
	if got.Detail.MIME != "image/png" || decoded.Bounds().Size() != image.Pt(2, 2) {
		t.Fatalf("detail = %s %v", got.Detail.MIME, decoded.Bounds())
	}
	assertAlpha(t, decoded, image.Point{}, 128)
	assertAlpha(t, decoded, image.Pt(1, 1), 0)
	reject(t, src[:len(src)-2], "invalid_image")
}

func TestGIFAnimationPreservesFrameSemantics(t *testing.T) {
	t.Parallel()
	transparent := color.RGBA{}
	red := color.RGBA{R: 255, A: 255}
	blue := color.RGBA{B: 255, A: 255}
	palette := color.Palette{transparent, red, blue}
	first := image.NewPaletted(image.Rect(1, 1, 3, 3), palette)
	first.SetColorIndex(1, 1, 1)
	second := image.NewPaletted(image.Rect(0, 1, 2, 3), palette)
	second.SetColorIndex(1, 2, 2)
	source := gif.GIF{
		Image:           []*image.Paletted{first, second},
		Delay:           []int{4, 25},
		Disposal:        []byte{gif.DisposalBackground, gif.DisposalPrevious},
		LoopCount:       3,
		Config:          image.Config{Width: 3, Height: 4, ColorModel: color.Palette{red, blue}},
		BackgroundIndex: 1,
	}
	src := gifSource(t, source)
	comment := []byte("private GIF comment")
	src = insert(src, len(src)-1, append(append([]byte{0x21, 0xfe, byte(len(comment))}, comment...), 0))
	got := parse(t, src, true)
	if got.MIME != "image/gif" || got.Width != 3 || got.Height != 4 || !got.Animated || got.Frames != 2 {
		t.Fatalf("GIF facts = %q %dx%d frames=%d animated=%v", got.MIME, got.Width, got.Height, got.Frames, got.Animated)
	}
	if got.Animation.MIME != "image/gif" || bytes.Contains(got.Animation.Data, comment) {
		t.Fatalf("animation MIME = %q or comment retained", got.Animation.MIME)
	}
	animation, err := gif.DecodeAll(bytes.NewReader(got.Animation.Data))
	if err != nil {
		t.Fatal(err)
	}
	if animation.LoopCount != source.LoopCount || animation.BackgroundIndex != source.BackgroundIndex ||
		!slices.Equal(animation.Delay, source.Delay) || !slices.Equal(animation.Disposal, source.Disposal) ||
		len(animation.Image) != len(source.Image) {
		t.Fatalf("animation semantics = %+v", animation)
	}
	for i, frame := range animation.Image {
		want := source.Image[i]
		if frame.Bounds() != want.Bounds() {
			t.Fatalf("frame %d bounds = %v, want %v", i, frame.Bounds(), want.Bounds())
		}
		bounds := frame.Bounds()
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				if frame.At(x, y) != want.At(x, y) {
					t.Fatalf("frame %d pixel (%d,%d) = %v, want %v", i, x, y, frame.At(x, y), want.At(x, y))
				}
			}
		}
	}
	poster := decodeAsset(t, got.Detail)
	if poster.Bounds().Size() != image.Pt(3, 4) {
		t.Fatalf("poster bounds = %v", poster.Bounds())
	}
	assertAlpha(t, poster, image.Pt(0, 0), 0)
	assertAlpha(t, poster, image.Pt(1, 1), 255)
	assertAlpha(t, poster, image.Pt(2, 2), 0)
	reject(t, src[:len(src)-1], "invalid_image")
}

func TestRejectsUnsupportedAnimationAndBounds(t *testing.T) {
	t.Parallel()
	pngSrc := pngSource(t, image.NewGray(image.Rect(0, 0, 1, 1)))
	reject(t, insert(pngSrc, 33, pngChunk("acTL", []byte{0, 0, 0, 2, 0, 0, 0, 0})), "animated_png")
	reject(t, pngSrc[:len(pngSrc)-1], "invalid_image")
	for _, dims := range []image.Point{{X: 16385, Y: 1}, {X: 8000, Y: 4001}} {
		header := bytes.Clone(pngSrc[16:29])
		binary.BigEndian.PutUint32(header[:4], uint32(dims.X))
		binary.BigEndian.PutUint32(header[4:8], uint32(dims.Y))
		oversized := append(slices.Clone(pngSrc[:8]), pngChunk("IHDR", header)...)
		oversized = append(oversized, pngSrc[33:]...)
		reject(t, oversized, "image_dimensions")
	}

	webp := webpBytes(t)
	extended := []byte{'V', 'P', '8', 'X', 10, 0, 0, 0, 2, 0, 0, 0, 1, 0, 0, 1, 0, 0}
	for _, chunks := range [][]byte{
		insert(webp, 12, extended),
		append(bytes.Clone(webp), []byte{'A', 'N', 'M', 'F', 0, 0, 0, 0}...),
	} {
		binary.LittleEndian.PutUint32(chunks[4:8], uint32(len(chunks)-8))
		reject(t, chunks, "animated_webp")
	}

	palette := color.Palette{color.Black, color.White}
	frame := image.NewPaletted(image.Rect(0, 0, 1, 1), palette)
	for _, tc := range []struct{ w, h, frames int }{
		{1, 1, 201},
		{8000, 4000, 3},
	} {
		images := make([]*image.Paletted, tc.frames)
		for i := range images {
			images[i] = frame
		}
		encoded := gifSource(t, gif.GIF{
			Image:     images,
			LoopCount: -1,
			Delay:     make([]int, tc.frames),
			Config:    image.Config{Width: tc.w, Height: tc.h, ColorModel: palette},
		})
		// Damage the first frame's LZW code size. The limit should be
		// reported before attempting to decode even the first frame.
		encoded[29] = 1
		reject(t, encoded, "gif_frame_limit")
	}
	images := make([]*image.Paletted, 200)
	for i := range images {
		images[i] = frame
	}
	atFrameLimit := gifSource(t, gif.GIF{Image: images, Delay: make([]int, len(images))})
	if got := parse(t, atFrameLimit, false); got.Frames != 200 || !got.Animated {
		t.Fatalf("at GIF frame limit: frames=%d animated=%v", got.Frames, got.Animated)
	}
	reject(t, []byte("https://example.test/private"), "unsupported_image")
}

func TestSVGHasIsolatedStaticAndAnimatedVariants(t *testing.T) {
	t.Parallel()
	src := []byte("<?xml version=\"1.0\"?><svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 90 60\">" +
		"<!-- private comment --><title>private title</title><desc>private description</desc>" +
		"<text x=\"1\" y=\"10\">Visible &amp; <tspan>rendered</tspan></text>" +
		"<circle cx=\"3\" r=\"2\"><animate attributeName=\"cx\" to=\"8\" dur=\"1s\"/></circle></svg>")
	got := parse(t, src, true)
	if got.MIME != "image/svg+xml" || !got.Animated || got.Frames != 0 || got.Width != 90 || got.Height != 60 {
		t.Fatalf("SVG facts = %q %dx%d frames=%d animated=%v", got.MIME, got.Width, got.Height, got.Frames, got.Animated)
	}
	for _, asset := range []artifactimage.Asset{got.Preview, got.Thumbnail, got.Detail, got.Animation} {
		if asset.MIME != "image/svg+xml" || bytes.Contains(asset.Data, []byte("private")) ||
			!bytes.Contains(asset.Data, []byte("Visible &amp; <tspan>rendered</tspan>")) {
			t.Fatalf("SVG variant = %s", asset.Data)
		}
		if _, err := svgimage.Parse(asset.Data); err != nil {
			t.Fatalf("invalid canonical SVG: %v", err)
		}
	}
	if bytes.Contains(got.Detail.Data, []byte("<animate")) || !bytes.Contains(got.Animation.Data, []byte("<animate")) {
		t.Fatalf("motion variants = %s / %s", got.Detail.Data, got.Animation.Data)
	}
	still := parse(t, []byte("<svg width=\"1\" height=\"1\"><circle r=\"1\"/></svg>"), true)
	if still.Frames != 0 || still.Animated || len(still.Animation.Data) != 0 {
		t.Fatalf("static SVG facts = frames=%d animated=%v", still.Frames, still.Animated)
	}
	for _, markup := range []string{
		"<svg width=\"1\" height=\"1\">",
		"<svg width=\"1\" height=\"1\"><use href=\"https://example.test/private\"/></svg>",
		"<svg width=\"1\" height=\"1\"><metadata><script>private</script></metadata></svg>",
		"<svg width=\"1\" height=\"1\"><metadata>private</metadata></svg>",
	} {
		err := reject(t, []byte(markup), "invalid_svg")
		if strings.Contains(err.Error(), "private") {
			t.Fatalf("diagnostic leaked source: %v", err)
		}
	}
}

func TestParseCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := artifactimage.Parse(ctx, webpBytes(t), true)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("parse error = %v", err)
	}
}

func parse(t *testing.T, b []byte, derive bool) artifactimage.Image {
	t.Helper()
	got, err := artifactimage.Parse(t.Context(), b, derive)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func reject(t *testing.T, b []byte, code string) error {
	t.Helper()
	var finding *artifactimage.Rejection
	for _, derive := range []bool{false, true} {
		_, err := artifactimage.Parse(t.Context(), b, derive)
		if !errors.As(err, &finding) || finding.Code != code || finding.Fix == "" {
			t.Fatalf("derive=%v rejection = %v, want %s", derive, err, code)
		}
	}
	return finding
}

func assertAlpha(t *testing.T, pixels image.Image, p image.Point, alpha uint8) {
	t.Helper()
	_, _, _, a := pixels.At(p.X, p.Y).RGBA()
	if a>>8 != uint32(alpha) {
		t.Fatalf("alpha at %v = %d, want %d", p, a>>8, alpha)
	}
}

func decodeAsset(t *testing.T, asset artifactimage.Asset) image.Image {
	t.Helper()
	pixels, _, err := image.Decode(bytes.NewReader(asset.Data))
	if err != nil {
		t.Fatal(err)
	}
	return pixels
}

func pngSource(t *testing.T, pixels image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, pixels); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pngChunk(kind string, data []byte) []byte {
	chunk := make([]byte, 12+len(data))
	binary.BigEndian.PutUint32(chunk, uint32(len(data)))
	copy(chunk[4:8], kind)
	copy(chunk[8:], data)
	binary.BigEndian.PutUint32(chunk[len(chunk)-4:], crc32.ChecksumIEEE(chunk[4:len(chunk)-4]))
	return chunk
}

func webpBytes(t *testing.T) []byte {
	t.Helper()
	src, err := base64.StdEncoding.DecodeString(webpFixture)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func gifSource(t *testing.T, source gif.GIF) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &source); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func insert(src []byte, at int, data []byte) []byte {
	return slices.Concat(src[:at], data, src[at:])
}
