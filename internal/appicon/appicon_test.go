package appicon

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
)

func decode(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func at(img image.Image, x, y int) color.NRGBA {
	c, _ := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	return c
}

func hex(t *testing.T, s string) color.NRGBA {
	t.Helper()
	c, err := Hex(s)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDesktopIconsDifferByIdentity(t *testing.T) {
	t.Parallel()
	extended(t)
	for _, tc := range []struct {
		identity           string
		ground, stem, bowl string
	}{
		{"arto", StableGround, StableStem, StableBowl},
		{"arto-dev", DevGround, DevMark, DevMark},
	} {
		pngData, _, err := Desktop(tc.identity)
		if err != nil {
			t.Fatalf("%s: %v", tc.identity, err)
		}
		img := decode(t, pngData)
		if b := img.Bounds(); b.Dx() != 1024 || b.Dy() != 1024 {
			t.Fatalf("%s: %v, want 1024x1024", tc.identity, b)
		}
		// A full-bleed, unrounded tile: every corner is opaque ground.
		for _, p := range []image.Point{{0, 0}, {1023, 0}, {0, 1023}, {1023, 1023}} {
			if got := at(img, p.X, p.Y); got != hex(t, tc.ground) {
				t.Errorf("%s: corner %v is %v, want ground %s", tc.identity, p, got, tc.ground)
			}
		}
		k := tileMark * 1024 / 22
		grid := func(u float64) int { return int(512 + (u-16)*k) }
		if got := at(img, grid(27), grid(16)); got != hex(t, tc.stem) {
			t.Errorf("%s: stem %v, want %s", tc.identity, got, tc.stem)
		}
		if got := at(img, grid(13), grid(16)); got != hex(t, tc.bowl) {
			t.Errorf("%s: bowl %v, want %s", tc.identity, got, tc.bowl)
		}
	}
	stable, _, err := Desktop("arto")
	if err != nil {
		t.Fatal(err)
	}
	dev, _, err := Desktop("arto-dev")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(stable, dev) {
		t.Fatal("stable and dev desktop icons are identical")
	}
}

func TestDesktopRejectsUnknownIdentity(t *testing.T) {
	t.Parallel()
	for _, identity := range []string{"", "arto-test", "Arto"} {
		if _, _, err := Desktop(identity); err == nil {
			t.Errorf("Desktop(%q) succeeded", identity)
		}
	}
}

func TestDesktopIsDeterministic(t *testing.T) {
	t.Parallel()
	extended(t)
	p1, i1, err := Desktop("arto-dev")
	if err != nil {
		t.Fatal(err)
	}
	p2, i2, err := Desktop("arto-dev")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(p1, p2) || !bytes.Equal(i1, i2) {
		t.Fatal("desktop icon bytes differ between renders")
	}
}

// ICNS: "icns", total length, then entries of type, length and a PNG of
// the size the type names.
func TestICNSHoldsPNGEntriesAtTheirSizes(t *testing.T) {
	t.Parallel()
	extended(t)
	_, icns, err := Desktop("arto")
	if err != nil {
		t.Fatal(err)
	}
	if string(icns[:4]) != "icns" || int(binary.BigEndian.Uint32(icns[4:8])) != len(icns) {
		t.Fatalf("bad ICNS header %q %d (len %d)", icns[:4], binary.BigEndian.Uint32(icns[4:8]), len(icns))
	}
	want := map[string]int{}
	for _, ty := range icnsTypes {
		want[ty.kind] = ty.size
	}
	seen := map[string]bool{}
	for rest := icns[8:]; len(rest) > 0; {
		if len(rest) < 8 {
			t.Fatalf("truncated entry header (%d bytes)", len(rest))
		}
		kind, n := string(rest[:4]), int(binary.BigEndian.Uint32(rest[4:8]))
		if n < 8 || n > len(rest) {
			t.Fatalf("%s: length %d of %d", kind, n, len(rest))
		}
		size, ok := want[kind]
		if !ok || seen[kind] {
			t.Fatalf("unexpected or repeated entry %q", kind)
		}
		seen[kind] = true
		b := decode(t, rest[8:n]).Bounds()
		if b.Dx() != size || b.Dy() != size {
			t.Errorf("%s: %v, want %dx%d", kind, b, size, size)
		}
		rest = rest[n:]
	}
	if len(seen) != len(want) {
		t.Errorf("entries %v, want %v", seen, want)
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
