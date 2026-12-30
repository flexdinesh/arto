package artifactimage

import "encoding/binary"

// A PNG decoder can display the APNG default image. Scan every chunk to
// catch animation even when it follows the still frame's IDAT.
func checkPNG(src []byte) error {
	data := src[8:]
	for len(data) >= 12 {
		size := uint64(binary.BigEndian.Uint32(data[:4]))
		if size > uint64(len(data)-12) {
			return invalidImage()
		}
		switch string(data[4:8]) {
		case "acTL", "fcTL", "fdAT":
			return reject("animated_png", "export the animation as GIF or a single frame as PNG")
		case "IEND":
			if size == 0 && len(data) == 12 {
				return nil
			}
			return invalidImage()
		case "IHDR", "PLTE", "IDAT":
		default:
			if data[4]&0x20 == 0 {
				return invalidImage()
			}
		}
		data = data[12+int(size):]
	}
	return invalidImage()
}

func checkWebP(src []byte) error {
	if uint64(binary.LittleEndian.Uint32(src[4:8])) != uint64(len(src)-8) {
		return invalidImage()
	}
	data := src[12:]
	hasImage := false
	for len(data) > 0 {
		if len(data) < 8 {
			return invalidImage()
		}
		size := uint64(binary.LittleEndian.Uint32(data[4:8]))
		padded := size + size%2
		if padded > uint64(len(data)-8) {
			return invalidImage()
		}
		switch string(data[:4]) {
		case "ANIM", "ANMF":
			return animatedWebP()
		case "VP8X":
			if size != 10 {
				return invalidImage()
			}
			if data[8]&0x02 != 0 {
				return animatedWebP()
			}
			if len(data) != len(src)-12 {
				return invalidImage()
			}
		case "VP8 ", "VP8L":
			if hasImage {
				return invalidImage()
			}
			hasImage = true
		}
		data = data[8+int(padded):]
	}
	if !hasImage {
		return invalidImage()
	}
	return nil
}

func animatedWebP() error {
	return reject("animated_webp", "export the animation as GIF or a single frame as WebP")
}
