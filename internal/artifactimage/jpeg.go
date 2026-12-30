package artifactimage

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
)

// JPEG Decode interprets pixel data without EXIF. Read the TIFF orientation
// entry from an APP1 segment before the first scan.
func jpegOrientation(src []byte) int {
	for data := src[2:]; len(data) >= 2 && data[0] == 0xff; {
		for len(data) > 0 && data[0] == 0xff {
			data = data[1:]
		}
		if len(data) < 3 || data[0] == 0xda || data[0] == 0xd9 {
			break
		}
		size := int(binary.BigEndian.Uint16(data[1:3]))
		if size < 2 || size >= len(data) {
			break
		}
		if data[0] == 0xe1 && bytes.HasPrefix(data[3:1+size], []byte("Exif\x00\x00")) {
			if orientation := tiffOrientation(data[9 : 1+size]); orientation != 0 {
				return orientation
			}
		}
		data = data[1+size:]
	}
	return 1
}

func tiffOrientation(data []byte) int {
	if len(data) < 8 {
		return 0
	}
	var order binary.ByteOrder
	switch string(data[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0
	}
	if order.Uint16(data[2:4]) != 42 {
		return 0
	}
	offset := uint64(order.Uint32(data[4:8]))
	if offset < 8 || offset+2 > uint64(len(data)) {
		return 0
	}
	count := int(order.Uint16(data[offset : offset+2]))
	data = data[offset+2:]
	if count > len(data)/12 {
		return 0
	}
	for range count {
		if order.Uint16(data[:2]) == 0x0112 && order.Uint16(data[2:4]) == 3 && order.Uint32(data[4:8]) == 1 {
			orientation := int(order.Uint16(data[8:10]))
			if orientation >= 1 && orientation <= 8 {
				return orientation
			}
		}
		data = data[12:]
	}
	return 0
}

type orientedJPEG struct {
	image.Image
	size        image.Point
	orientation int
}

func (m orientedJPEG) Bounds() image.Rectangle { return image.Rectangle{Max: m.size} }

func (m orientedJPEG) At(x, y int) color.Color {
	b := m.Image.Bounds()
	w, h := b.Dx()-1, b.Dy()-1
	switch m.orientation {
	case 2:
		x = w - x
	case 3:
		x, y = w-x, h-y
	case 4:
		y = h - y
	case 5:
		x, y = y, x
	case 6:
		x, y = y, h-x
	case 7:
		x, y = w-y, h-x
	case 8:
		x, y = w-y, x
	}
	return m.Image.At(x+b.Min.X, y+b.Min.Y)
}
