package artifactimage

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
)

func parseGIF(ctx context.Context, src []byte, derive bool) (Image, error) {
	width, height, disposal, err := scanGIF(src)
	if err != nil {
		return Image{}, err
	}
	decoded, err := gif.DecodeAll(sourceReader{ctx, bytes.NewReader(src)})
	if err != nil {
		return Image{}, decodeError(ctx)
	}
	if err := ctx.Err(); err != nil {
		return Image{}, err
	}
	out := Image{MIME: mimeGIF, Width: width, Height: height, Frames: len(decoded.Image), Animated: len(decoded.Image) > 1}
	if !derive {
		return out, nil
	}

	if err := out.deriveStill(ctx, gifPoster(decoded)); err != nil {
		return Image{}, err
	}
	if out.Animated {
		// An omitted graphic control block defaults to zero disposal.
		// DecodeAll can carry forward the preceding frame's disposal.
		decoded.Disposal = disposal
		var buf bytes.Buffer
		if err := gif.EncodeAll(assetWriter{ctx, &buf}, decoded); err != nil {
			return Image{}, fmt.Errorf("encode GIF animation: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return Image{}, err
		}
		out.Animation = Asset{MIME: mimeGIF, Data: buf.Bytes()}
	}
	return out, nil
}

// scanGIF walks block boundaries without allocating any decoded frames.
func scanGIF(src []byte) (width, height int, disposal []byte, err error) {
	if len(src) < 13 {
		return 0, 0, nil, invalidImage()
	}
	width, height = gifUint16(src[6:8]), gifUint16(src[8:10])
	if err := checkSize(width, height); err != nil {
		return 0, 0, nil, err
	}
	globalColors := gifColors(src[10])
	if len(src)-13 < globalColors*3 {
		return 0, 0, nil, invalidImage()
	}

	data := src[13+3*globalColors:]
	var frameDisposal byte
	hasControl := false
	transparentIndex := -1
	for len(data) > 0 {
		switch data[0] {
		case 0x3b: // Trailer.
			if len(data) == 1 && len(disposal) > 0 && !hasControl {
				return width, height, disposal, nil
			}
			return 0, 0, nil, invalidImage()
		case 0x21: // Extension.
			if len(data) < 2 {
				return 0, 0, nil, invalidImage()
			}
			switch data[1] {
			case 0x01: // Plain text renders content the decoder cannot reproduce.
				return 0, 0, nil, reject("unsupported_gif", "export the GIF with its text rendered into the frames")
			case 0xf9: // Graphic control.
				if hasControl || len(data) < 8 || data[2] != 4 || data[7] != 0 {
					return 0, 0, nil, invalidImage()
				}
				hasControl = true
				flags := data[3]
				if flags&0x02 != 0 {
					return 0, 0, nil, reject("unsupported_gif", "export GIF frames that advance without user input")
				}
				frameDisposal = (flags >> 2) & 7
				transparentIndex = -1
				if flags&1 != 0 {
					transparentIndex = int(data[6])
				}
			case 0xfe, 0xff: // Comment or application extension.
			default:
				return 0, 0, nil, invalidImage()
			}
			data = skipGIFSubBlocks(data[2:])
		case 0x2c: // Image descriptor.
			frames := len(disposal) + 1
			if frames > maxGIFFrames || int64(width)*int64(height)*int64(frames) > maxGIFPixels {
				return 0, 0, nil, reject("gif_frame_limit", "reduce the GIF to 200 frames and at most 64000000 cumulative canvas pixels")
			}
			if len(data) < 10 {
				return 0, 0, nil, invalidImage()
			}
			x, y := gifUint16(data[1:3]), gifUint16(data[3:5])
			w, h := gifUint16(data[5:7]), gifUint16(data[7:9])
			if w == 0 || h == 0 || x+w > width || y+h > height {
				return 0, 0, nil, invalidImage()
			}
			localColors := gifColors(data[9])
			colors := localColors
			if colors == 0 {
				colors = globalColors
			}
			if colors == 0 || transparentIndex >= colors || len(data) < 11+3*localColors {
				return 0, 0, nil, invalidImage()
			}
			disposal = append(disposal, frameDisposal)
			frameDisposal = 0
			hasControl = false
			transparentIndex = -1
			data = skipGIFSubBlocks(data[11+3*localColors:])
		default:
			return 0, 0, nil, invalidImage()
		}
	}
	return 0, 0, nil, invalidImage()
}

func gifUint16(data []byte) int { return int(binary.LittleEndian.Uint16(data)) }

func gifColors(flags byte) int {
	if flags&0x80 == 0 {
		return 0
	}
	return 2 << (flags & 7)
}

// skipGIFSubBlocks skips length-prefixed chunks through a zero terminator.
// A nil result also leads to rejection when the trailer is missing.
func skipGIFSubBlocks(data []byte) []byte {
	for len(data) > 0 {
		n := int(data[0])
		if n == 0 {
			return data[1:]
		}
		if n >= len(data) {
			break
		}
		data = data[1+n:]
	}
	return nil
}

func gifPoster(g *gif.GIF) image.Image {
	first := g.Image[0]
	bounds := image.Rect(0, 0, g.Config.Width, g.Config.Height)
	if first.Bounds() == bounds {
		return first
	}
	canvas := image.NewNRGBA(bounds)
	transparent := false
	for _, c := range first.Palette {
		if _, _, _, alpha := c.RGBA(); alpha == 0 {
			transparent = true
			break
		}
	}
	if palette, ok := g.Config.ColorModel.(color.Palette); ok && int(g.BackgroundIndex) < len(palette) && !transparent {
		draw.Draw(canvas, bounds, image.NewUniform(palette[g.BackgroundIndex]), image.Point{}, draw.Src)
	}
	draw.Draw(canvas, first.Bounds(), first, first.Bounds().Min, draw.Over)
	return canvas
}
