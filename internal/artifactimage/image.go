// Package artifactimage validates standalone image sources and derives display assets.
package artifactimage

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"

	"github.com/flexdinesh/arto/internal/svgimage"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	MaxBytes     = 5 << 20
	maxDimension = 16384
	maxPixels    = 32_000_000
	maxGIFFrames = 200
	maxGIFPixels = 64_000_000

	previewSize   = 1600
	thumbnailSize = 480

	mimePNG  = "image/png"
	mimeJPEG = "image/jpeg"
	mimeWebP = "image/webp"
	mimeGIF  = "image/gif"
	mimeSVG  = "image/svg+xml"
)

// Image describes the source in its display orientation. Frames is zero for
// SVG, which has no raster frame count.
type Image struct {
	MIME                  string
	Width, Height, Frames int
	Animated              bool
	Preview, Thumbnail    Asset
	Detail, Animation     Asset
}

// Asset holds server-generated display bytes. Data is immutable and can be
// shared by variants with identical output.
type Asset struct {
	MIME string
	Data []byte
}

// Rejection is safe to report to the caller.
type Rejection struct {
	Code, Fix string
	Offset    *int64
}

func (r *Rejection) Error() string { return r.Code + ": " + r.Fix }

func reject(code, fix string) error { return &Rejection{Code: code, Fix: fix} }

func invalidImage() error {
	return reject("invalid_image", "export a complete, valid image and try again")
}

func limitedImage() error {
	return reject("image_dimensions", "reduce the image to at most 16384 pixels per side and 32000000 total pixels")
}

// Parse verifies the complete source even when derive is false. Display
// assets are populated only when derive is true.
func Parse(ctx context.Context, src []byte, derive bool) (Image, error) {
	if err := ctx.Err(); err != nil {
		return Image{}, err
	}
	if len(src) > MaxBytes {
		limit := int64(MaxBytes)
		return Image{}, &Rejection{Code: "file_limit", Fix: "reduce the original to at most 5242880 bytes", Offset: &limit}
	}
	switch {
	case bytes.HasPrefix(src, []byte("\x89PNG\r\n\x1a\n")):
		if err := checkPNG(src); err != nil {
			return Image{}, err
		}
		return parseStill(ctx, src, derive, mimePNG, png.DecodeConfig, png.Decode)
	case bytes.HasPrefix(src, []byte("\xff\xd8")):
		return parseStill(ctx, src, derive, mimeJPEG, jpeg.DecodeConfig, jpeg.Decode)
	case len(src) >= 12 && string(src[:4]) == "RIFF" && string(src[8:12]) == "WEBP":
		if err := checkWebP(src); err != nil {
			return Image{}, err
		}
		return parseStill(ctx, src, derive, mimeWebP, webp.DecodeConfig, webp.Decode)
	case bytes.HasPrefix(src, []byte("GIF87a")), bytes.HasPrefix(src, []byte("GIF89a")):
		return parseGIF(ctx, src, derive)
	case bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))), []byte("<")):
		return parseSVG(ctx, bytes.TrimPrefix(src, []byte("\xef\xbb\xbf")), derive)
	default:
		return Image{}, reject("unsupported_image", "supply bytes for a PNG, JPEG, static WebP, GIF, or self-contained SVG image instead of a URL or unsupported file")
	}
}

func parseStill(ctx context.Context, src []byte, derive bool, mime string, config func(io.Reader) (image.Config, error), decode func(io.Reader) (image.Image, error)) (Image, error) {
	cfg, err := config(sourceReader{ctx, bytes.NewReader(src)})
	if err != nil {
		return Image{}, decodeError(ctx)
	}
	if err := checkSize(cfg.Width, cfg.Height); err != nil {
		return Image{}, err
	}
	pixels, err := decode(sourceReader{ctx, bytes.NewReader(src)})
	if err != nil {
		return Image{}, decodeError(ctx)
	}
	if pixels.Bounds().Size() != (image.Point{X: cfg.Width, Y: cfg.Height}) {
		return Image{}, invalidImage()
	}
	out := Image{MIME: mime, Width: cfg.Width, Height: cfg.Height, Frames: 1}
	if mime == mimeJPEG {
		orientation := jpegOrientation(src)
		if orientation >= 5 {
			out.Width, out.Height = out.Height, out.Width
		}
		if orientation > 1 {
			pixels = orientedJPEG{Image: pixels, size: image.Pt(out.Width, out.Height), orientation: orientation}
		}
	}
	if err := ctx.Err(); err != nil {
		return Image{}, err
	}
	if derive {
		if err := out.deriveStill(ctx, pixels); err != nil {
			return Image{}, err
		}
	}
	return out, nil
}

func parseSVG(ctx context.Context, src []byte, derive bool) (Image, error) {
	svg, err := svgimage.ParseWithoutMetadata(src)
	if err := ctx.Err(); err != nil {
		return Image{}, err
	}
	if err != nil {
		return Image{}, reject("invalid_svg", "export a self-contained SVG with supported elements and local references")
	}
	out := Image{
		MIME: mimeSVG, Width: svg.Width, Height: svg.Height,
		Animated: !bytes.Equal(svg.Static, svg.Animated),
	}
	if derive {
		out.Detail = Asset{MIME: mimeSVG, Data: svg.Static}
		out.Preview, out.Thumbnail = out.Detail, out.Detail
		if out.Animated {
			out.Animation = Asset{MIME: mimeSVG, Data: svg.Animated}
		}
	}
	return out, nil
}

func checkSize(w, h int) error {
	if w < 1 || h < 1 {
		return invalidImage()
	}
	if w > maxDimension || h > maxDimension || int64(w)*int64(h) > maxPixels {
		return limitedImage()
	}
	return nil
}

func decodeError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return invalidImage()
}

type sourceReader struct {
	ctx context.Context
	r   *bytes.Reader
}

func (r sourceReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (out *Image) deriveStill(ctx context.Context, pixels image.Image) error {
	mime := mimePNG
	if out.MIME == mimeJPEG {
		mime = mimeJPEG
	}
	var err error
	out.Detail, err = encodeStill(ctx, pixels, mime)
	if err != nil {
		return err
	}
	out.Preview, err = resized(ctx, pixels, out.Detail, previewSize)
	if err != nil {
		return err
	}
	out.Thumbnail, err = resized(ctx, pixels, out.Detail, thumbnailSize)
	return err
}

func resized(ctx context.Context, src image.Image, detail Asset, limit int) (Asset, error) {
	if err := ctx.Err(); err != nil {
		return Asset{}, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	side := max(w, h)
	if side <= limit {
		return detail, nil
	}
	w = max(1, (w*limit+side/2)/side)
	h = max(1, (h*limit+side/2)/side)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return encodeStill(ctx, dst, detail.MIME)
}

func encodeStill(ctx context.Context, src image.Image, mime string) (Asset, error) {
	var buf bytes.Buffer
	writer := assetWriter{ctx, &buf}
	var err error
	if mime == mimeJPEG {
		err = jpeg.Encode(writer, src, &jpeg.Options{Quality: 92})
	} else {
		err = png.Encode(writer, src)
	}
	if err != nil {
		return Asset{}, fmt.Errorf("encode image asset: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Asset{}, err
	}
	return Asset{MIME: mime, Data: buf.Bytes()}, nil
}

type assetWriter struct {
	ctx context.Context
	w   *bytes.Buffer
}

func (w assetWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.w.Write(p)
}
