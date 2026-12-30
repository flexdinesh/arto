package posts_test

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestCSVSharedFixtures(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../ui/testdata/csv-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Name, Source string
		Records      [][]string
		Formula      int
		Error        *struct {
			Code                string
			Line, Record, Field int
		}
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			t.Parallel()
			source := func() io.Reader { return iotest.OneByteReader(strings.NewReader(f.Source)) }
			facts, err := posts.ValidateCSV(t.Context(), source())
			if f.Error != nil {
				var rejection *posts.FileRejection
				if !errors.As(err, &rejection) {
					t.Fatalf("expected %v, got %v", f.Error, err)
				}
				location := rejection.Finding
				if location.Code != f.Error.Code || location.Line != f.Error.Line ||
					location.Record != f.Error.Record || location.CSVField != f.Error.Field {
					t.Fatalf("location: %+v, want %+v", location, f.Error)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			width, ragged := 0, 0
			for _, record := range f.Records {
				width = max(width, len(record))
			}
			for _, record := range f.Records {
				if len(record) != width {
					ragged++
				}
			}
			wantStats := posts.CSVStats{HasHeader: true, Records: len(f.Records), Rows: len(f.Records) - 1,
				MaxColumns: width, RaggedRecords: ragged, FormulaCells: f.Formula}
			if facts.CSV == nil || facts.CSV.CSVStats != wantStats {
				t.Fatalf("CSV index %+v, want %+v", facts.CSV, wantStats)
			}
			scan := posts.NewCSVScanner(t.Context(), source(), posts.CSVCursor{}, int64(len(f.Source)))
			var records [][]string
			var record []string
			var cell strings.Builder
			for {
				part, err := scan.Next(1, 1)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if next, err := posts.ParseCSVCursor(part.Next.String()); err != nil || next != part.Next {
					t.Fatalf("cursor round trip: %+v, want %+v (%v)", next, part.Next, err)
				}
				cell.WriteString(part.Value)
				if part.FieldEnd {
					record = append(record, cell.String())
					cell.Reset()
				}
				if part.RecordEnd {
					records = append(records, record)
					record = nil
				}
			}
			if !reflect.DeepEqual(records, f.Records) {
				t.Fatalf("records %q, want %q", records, f.Records)
			}
		})
	}
}

func TestCSVInvalidUTF8AndByteLimit(t *testing.T) {
	t.Parallel()
	_, err := posts.ValidateCSV(t.Context(), strings.NewReader("x\r\n1,\xff"))
	requireFileFinding(t, err, "invalid_utf8", 5)
	tall := strings.Repeat("1\n", posts.MaxTextFileBytes/2)
	facts, err := posts.ValidateCSV(t.Context(), strings.NewReader(tall))
	if err != nil || facts.CSV == nil || facts.CSV.Records != posts.MaxTextFileBytes/2 || len(facts.Checkpoints) != 399 {
		t.Fatalf("tall CSV: %+v, %v", facts.Stats, err)
	}
	_, err = posts.ValidateCSV(t.Context(), io.MultiReader(strings.NewReader(tall), strings.NewReader("a")))
	requireFileFinding(t, err, "file_limit", posts.MaxTextFileBytes)
}

func TestCSVSparseFieldsAndPhysicalLines(t *testing.T) {
	t.Parallel()
	large := strings.Repeat("é\r\n", 40_000)
	commas := strings.Repeat(",", 70_000)
	source := "id,content\r\n007,\"" + large + "\"" + commas + "end\r\n009,final"
	facts, err := posts.ValidateCSV(t.Context(), strings.NewReader(source))
	uploadErrorIs(t, err, nil)
	idx := facts.CSV
	if idx == nil || idx.MaxColumns != 70_002 || idx.Records != 3 || len(facts.Checkpoints) < 3 {
		t.Fatalf("index: %+v", idx)
	}
	start := idx.Start(2, 2)
	safe := idx.StartOfField(2, 2)
	if start.Record != 2 || start.Field != 2 || start.Line <= 2 || safe.Offset != 0 || start.Offset < 1 {
		t.Fatalf("resume %+v, start %+v", start, safe)
	}
	if roundtrip, err := posts.ParseCSVCursor(start.String()); err != nil || roundtrip != start {
		t.Fatalf("cursor round trip: %+v, want %+v", roundtrip, start)
	}
	if idx.AtOffset(start.Offset) != start {
		t.Fatal("byte cursor lookup lost exact checkpoint")
	}
	traversal := posts.NewCSVScanner(t.Context(), strings.NewReader(source[start.Offset:]), start, int64(len(source)))
	chunk, err := traversal.Next(7, 5)
	uploadErrorIs(t, err, nil)
	if chunk.FieldEnd || chunk.From != start || chunk.Next.Offset <= start.Offset {
		t.Fatalf("partial cell: %+v", chunk)
	}
	target := idx.StartOfField(2, idx.MaxColumns)
	if target.Record != 2 || target.Field <= 2 {
		t.Fatalf("wide record checkpoint: %+v", target)
	}
	traversal = posts.NewCSVScanner(t.Context(), strings.NewReader(source[target.Offset:]), target, int64(len(source)))
	for traversal.Cursor().Field < idx.MaxColumns {
		_, err := traversal.Next(64<<10, 0)
		uploadErrorIs(t, err, nil)
	}
	last, err := traversal.Next(64<<10, 10)
	uploadErrorIs(t, err, nil)
	if last.Value != "end" || !last.RecordEnd || last.Next.Line != 40_003 || last.Next.Record != 3 {
		t.Fatalf("last field: %+v", last)
	}
	truncated := posts.NewCSVScanner(t.Context(), strings.NewReader("id"), posts.CSVCursor{}, int64(len(source)))
	if _, err := truncated.Next(1024, 0); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short range: %v", err)
	}
}

func TestCSVVersionedMetadataAndStagedReplay(t *testing.T) {
	t.Parallel()
	testkit.EachEngine(t, func(t *testing.T, env *testkit.Env) {
		ctx := t.Context()
		u := env.Owner(t, "author", "Author")
		a := env.Actor(u.ID)
		env.Persona(t, u.ID, "writer", "Writer")
		s := env.Posts
		noHeader, header := false, true
		source := "name,value\r\n001,\"" + strings.Repeat("é", 40_000) + "\"\n2, =formula"
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
		start, err := s.BeginArtifactUpload(ctx, a, posts.FormatCSV, int64(len(source)), digest)
		uploadErrorIs(t, err, nil)
		chunk(t, s, a, start.ID, 0, source)
		input := posts.FileSource{Name: "sample.csv", UploadID: &start.ID, HasHeader: &noHeader}
		check := posts.CheckInput{Format: posts.FormatCSV}
		expect := posts.CSVStats{Records: 3, Rows: 3, MaxColumns: 2, FormulaCells: 1}
		receipt, err := s.CheckFile(ctx, a, check, input, posts.ValidateCSV)
		uploadErrorIs(t, err, nil)
		stats := posts.FileStats{
			HasHeader: &expect.HasHeader, Records: &expect.Records, Rows: &expect.Rows,
			MaxColumns: &expect.MaxColumns, RaggedRecords: &expect.RaggedRecords, FormulaCells: &expect.FormulaCells,
		}
		if receipt.SHA256 != digest || !reflect.DeepEqual(receipt.Stats, stats) ||
			len(receipt.Warnings) != 1 || receipt.Warnings[0].Code != "csv_formula_risk" {
			t.Fatalf("check receipt: %+v", receipt)
		}
		create := posts.CreateInput{Actor: a, Persona: "writer", Format: posts.FormatCSV}
		first, err := s.CreateArtifactFile(ctx, create, input, posts.ValidateCSV)
		uploadErrorIs(t, err, nil)
		if first.Validation == nil || first.Validation.SHA256 != digest || !reflect.DeepEqual(first.Validation.Stats, receipt.Stats) ||
			first.Metadata == nil || first.Metadata.File == nil || first.Metadata.File.CSV == nil ||
			*first.Metadata.File.CSV != expect {
			t.Fatalf("saved receipt: %+v", first)
		}
		replay, err := s.CreateArtifactFile(ctx, create, input, posts.ValidateCSV)
		uploadErrorIs(t, err, nil)
		if !reflect.DeepEqual(replay, first) {
			t.Fatalf("replay: %+v, want %+v", replay, first)
		}
		input.HasHeader = &header
		_, err = s.CreateArtifactFile(ctx, create, input, posts.ValidateCSV)
		uploadErrorIs(t, err, posts.ErrUploadConsumed)

		d := readFile(t, s, a, first.ID, first.Version, false, source)
		if d.CSV == nil || d.CSV.CSVStats != expect || len(d.Checkpoints) != 1 ||
			d.CSV.AtOffset(d.Checkpoints[0].Offset).Record != 2 {
			t.Fatalf("stored descriptor: %+v", d)
		}
		title := "Kept CSV"
		update := posts.UpdateInput{Actor: a, ID: first.ID, ExpectedVersion: first.Version, Title: &title}
		meta, err := s.UpdateArtifactFile(ctx, update, posts.FormatCSV, nil, nil)
		uploadErrorIs(t, err, nil)
		if preserved := readFile(t, s, a, meta.ID, meta.Version, false, source); !reflect.DeepEqual(preserved, d) {
			t.Fatalf("metadata-only update changed descriptor: %+v", preserved)
		}

		update.ExpectedVersion = meta.Version
		bad := "ok,\"unfinished"
		_, err = s.UpdateArtifactFile(ctx, update, posts.FormatCSV, &posts.FileSource{Text: &bad}, posts.ValidateCSV)
		requireFileFinding(t, err, "csv_unclosed_quote", int64(len(bad)))
		readFile(t, s, a, meta.ID, meta.Version, false, source)
		changed, err := s.UpdateArtifactFile(ctx, update, posts.FormatCSV, &posts.FileSource{Text: &source}, posts.ValidateCSV)
		uploadErrorIs(t, err, nil)
		after := readFile(t, s, a, changed.ID, changed.Version, false, source)
		if after.CSV == nil || !after.CSV.HasHeader || after.CSV.Rows != 2 || after.SHA256 != d.SHA256 {
			t.Fatalf("replacement descriptor: %+v", after)
		}
		if past := readFile(t, s, a, changed.ID, first.Version, true, source); !reflect.DeepEqual(past, d) {
			t.Fatalf("historical descriptor: %+v", past)
		}
		_, err = s.CheckFile(ctx, a, posts.CheckInput{Title: "TXT", Format: posts.FormatTXT},
			posts.FileSource{Text: &source, HasHeader: &header}, posts.ValidateTXT)
		requireFileFinding(t, err, "csv_header_format", -1)
		_, err = s.CheckFile(ctx, a, check, posts.FileSource{HasHeader: &header}, posts.ValidateCSV)
		requireFileFinding(t, err, "file_source", -1)
	})
}
