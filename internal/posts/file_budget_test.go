package posts_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

// Reuse one block so generating tens of MiB does not dominate validation
// allocations. The exact-cap payload ends in data a reader can find.
type repeatedBytes struct {
	block string
}

func (r repeatedBytes) Read(p []byte) (int, error) {
	for off := 0; off < len(p); {
		off += copy(p[off:], r.block)
	}
	return len(p), nil
}

func atTextLimit(prefix, suffix string) io.Reader {
	return io.MultiReader(strings.NewReader(prefix), io.LimitReader(repeatedBytes{strings.Repeat("x", 32<<10)},
		posts.MaxTextFileBytes-int64(len(prefix)+len(suffix))), strings.NewReader(suffix))
}

func imageAtLimit(t testing.TB) []byte {
	t.Helper()
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	// PNG tEXt is an ancillary chunk. The exact boundary round-trips a
	// small image with a large metadata field while keeping pixel work fixed.
	const ihdrEnd = 33
	length := posts.MaxImageFileBytes - pngBytes.Len() - 12
	out := make([]byte, 0, posts.MaxImageFileBytes+1)
	out = append(out, pngBytes.Bytes()[:ihdrEnd]...)
	out = binary.BigEndian.AppendUint32(out, uint32(length))
	out = append(out, "tEXtComment\x00"...)
	for len(out) < ihdrEnd+8+length {
		out = append(out, 'x')
	}
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[ihdrEnd+4:]))
	return append(out, pngBytes.Bytes()[ihdrEnd:]...)
}

func fileSizeProbes() []struct {
	format         posts.Format
	prefix, suffix string
} {
	return []struct {
		format         posts.Format
		prefix, suffix string
	}{
		{posts.FormatTXT, "", "\nlast row"},
		{posts.FormatLog, "INFO start\nERROR ", "\nWARN last row"},
		{posts.FormatCSV, "id,note\r\n1,\"", "late match\"\r\n"},
		{posts.FormatJSON, strings.Repeat("[", 256) + `"`, `late match"` + strings.Repeat("]", 256)},
	}
}

func TestFileValidationSizeBudget(t *testing.T) {
	for _, f := range fileSizeProbes() {
		t.Run(string(f.format), func(t *testing.T) {
			validate := f.format.FileValidator()
			facts, err := validate(t.Context(), atTextLimit(f.prefix, f.suffix))
			if err != nil {
				t.Fatal(err)
			}
			if len(facts.Checkpoints) > 400 {
				t.Fatalf("source index grew to %d checkpoints", len(facts.Checkpoints))
			}
			switch f.format {
			case posts.FormatTXT:
				if facts.Stats.Lines == nil || *facts.Stats.Lines != 2 {
					t.Fatalf("TXT line facts = %+v", facts.Stats)
				}
			case posts.FormatLog:
				if facts.Stats.LevelCounts["error"] != 1 || facts.Stats.LevelCounts["warn"] != 1 {
					t.Fatalf("log levels = %v", facts.Stats.LevelCounts)
				}
			case posts.FormatCSV:
				if facts.CSV == nil || facts.CSV.Records != 2 || facts.CSV.MaxColumns != 2 {
					t.Fatalf("CSV index = %+v", facts.CSV)
				}
			case posts.FormatJSON:
				if facts.JSON == nil || facts.JSON.Depth != 256 || facts.JSON.Root.End != posts.MaxTextFileBytes {
					t.Fatalf("JSON index = %+v", facts.JSON)
				}
			}
			_, err = validate(t.Context(), io.MultiReader(atTextLimit(f.prefix, f.suffix), strings.NewReader(" ")))
			requireFileFinding(t, err, "file_limit", posts.MaxTextFileBytes)
		})
	}
	t.Run("image", func(t *testing.T) {
		source := imageAtLimit(t)
		if len(source) != posts.MaxImageFileBytes {
			t.Fatalf("image fixture has %d bytes", len(source))
		}
		facts, err := posts.ValidateImage(t.Context(), bytes.NewReader(source))
		if err != nil || facts.MIME != "image/png" || facts.Stats.Width == nil || *facts.Stats.Width != 1 {
			t.Fatalf("image facts = %+v, %v", facts.Stats, err)
		}
		_, err = posts.ValidateImage(t.Context(), bytes.NewReader(append(source, 'x')))
		requireFileFinding(t, err, "file_limit", posts.MaxImageFileBytes)
	})
}

func BenchmarkFileValidationSizeBudget(b *testing.B) {
	for _, f := range fileSizeProbes() {
		b.Run(string(f.format), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(posts.MaxTextFileBytes)
			validate := f.format.FileValidator()
			for b.Loop() {
				if _, err := validate(b.Context(), atTextLimit(f.prefix, f.suffix)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	b.Run("image", func(b *testing.B) {
		source := imageAtLimit(b)
		b.ReportAllocs()
		b.SetBytes(posts.MaxImageFileBytes)
		for b.Loop() {
			if _, err := posts.ValidateImage(b.Context(), bytes.NewReader(source)); err != nil {
				b.Fatal(err)
			}
		}
	})
}
