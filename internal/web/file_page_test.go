package web

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

type countedFile struct {
	*strings.Reader
	bytes int64
}

func (f *countedFile) Read(p []byte) (int, error) {
	n, err := f.Reader.Read(p)
	f.bytes += int64(n)
	return n, err
}

func TestFilePageByteBudget(t *testing.T) {
	source := strings.Repeat("x", posts.MaxTextFileBytes-9) + "\r\nlastrow"
	facts, err := posts.ValidateTXT(t.Context(), strings.NewReader(source))
	if err != nil {
		t.Fatal(err)
	}
	d := posts.FileDescriptor{SizeBytes: int64(len(source)), Lines: *facts.Stats.Lines, Checkpoints: facts.Checkpoints}
	reader := &countedFile{Reader: strings.NewReader(source)}
	first, err := readFilePage(reader, d, fileCursor{Line: 1, Offset: -1})
	if err != nil || reader.bytes > fileRowBytes+fileReadBlock || len(first.Rows) != 1 || !first.Continues {
		t.Fatalf("wide first page read %d bytes, %d rows, continues=%t: %v", reader.bytes, len(first.Rows), first.Continues, err)
	}
	t.Logf("wide first page reads %d bytes and emits %d bytes in 1 row", reader.bytes, len(first.Rows[0].Text))
	reader.bytes = 0
	last, err := readFilePage(reader, d, fileCursor{Line: 2, Offset: -1})
	if err != nil || reader.bytes > 80<<10 || len(last.Rows) != 1 || last.Rows[0].Text != "lastrow" || last.Next != nil {
		t.Fatalf("late jump read %d bytes, page %+v: %v", reader.bytes, last, err)
	}
	t.Logf("last line jump reads %d bytes", reader.bytes)
}

func TestFilePageNavigationRestoresPriorBoundary(t *testing.T) {
	for _, source := range []string{
		strings.Repeat(strings.Repeat("x", 2000)+"\n", 12),
		"\uFEFF" + strings.Repeat("界", 18_000) + "\r\nlast",
		strings.Repeat("a\nb\r\n", 300),
	} {
		facts, err := posts.ValidateTXT(t.Context(), strings.NewReader(source))
		if err != nil {
			t.Fatal(err)
		}
		d := posts.FileDescriptor{SizeBytes: int64(len(source)), Lines: *facts.Stats.Lines, Checkpoints: facts.Checkpoints}
		page := func(at fileCursor) filePage {
			t.Helper()
			p, err := readFilePage(strings.NewReader(source), d, at)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		first := page(fileCursor{Line: 1, Offset: -1})
		second := page(*first.Next)
		previous := page(*second.Previous)
		if !reflect.DeepEqual(previous.Rows, first.Rows) || previous.Next.Offset != first.Next.Offset {
			t.Fatalf("backtracking changed a page starting at %d", first.Rows[0].Offset)
		}
	}
}

func BenchmarkTXTFirstPage(b *testing.B) {
	cases := map[string]string{
		"short_lines": strings.Repeat("open source log entry\r\n", 2000),
		"wide_line":   strings.Repeat("世", 20000),
	}
	for name, source := range cases {
		b.Run(name, func(b *testing.B) {
			facts, err := posts.ValidateTXT(context.Background(), strings.NewReader(source))
			if err != nil {
				b.Fatal(err)
			}
			d := posts.FileDescriptor{SizeBytes: int64(len(source)), Lines: *facts.Stats.Lines, Checkpoints: facts.Checkpoints}
			reader := &countedFile{Reader: strings.NewReader(source)}
			b.ReportAllocs()
			b.ResetTimer()
			var rendered int
			for i := 0; i < b.N; i++ {
				reader.Reset(source)
				page, err := readFilePage(reader, d, fileCursor{Line: 1, Offset: -1})
				if err != nil {
					b.Fatal(err)
				}
				for _, row := range page.Rows {
					rendered += len(row.Text)
				}
			}
			b.ReportMetric(float64(reader.bytes)/float64(b.N), "source-B/op")
			b.ReportMetric(float64(rendered)/float64(b.N), "text-B/op")
		})
	}
}

type canceledFile struct{ io.ReadSeeker }

func (canceledFile) Read([]byte) (int, error) { return 0, context.Canceled }

func TestFilePageStopsOnCanceledRead(t *testing.T) {
	p, err := readFilePage(canceledFile{strings.NewReader("ab")}, posts.FileDescriptor{
		SizeBytes: 2, Lines: 1,
	}, fileCursor{Line: 1, Offset: -1})
	if !errors.Is(err, context.Canceled) || len(p.Rows) > 0 {
		t.Fatalf("canceled read yielded %d rows and error %v", len(p.Rows), err)
	}
}
