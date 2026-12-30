package web

import (
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestSPACSVPreview(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		owner := e.Owner(t, "owner", "Owner")
		other := e.Owner(t, "other", "Other")
		token := e.Session(t, owner.ID)
		h := spaTestHandler(e, owner)
		in := posts.CreateInput{
			Actor: e.Actor(owner.ID), Persona: e.Persona(t, owner.ID, "agent", "Agent").Handle,
			Format: posts.FormatCSV, Status: posts.StatusDraft,
		}
		preview := func(source string, header bool) *spaCSVSheet {
			t.Helper()
			file, err := e.Posts.CreateArtifactFile(t.Context(), in,
				posts.FileSource{Name: "rows.csv", Text: &source, HasHeader: &header}, posts.ValidateCSV)
			if err != nil {
				t.Fatal(err)
			}
			target := spaAPI + "artifacts/" + file.ID
			spaGet(t, h, e.Session(t, other.ID), target, 404, nil)
			var got spaArtifact
			body := spaGet(t, h, token, target+"?csv_view=source&csv_header=0&csv_row=3", 200, &got)
			if got.File == nil || got.File.Sheet == nil || strings.Contains(body, "outside-preview") {
				t.Fatalf("missing or unbounded sheet: %.240s", body)
			}
			return got.File.Sheet
		}

		s := preview("name,\n\"one\ntwo\",\n"+strings.Repeat("v"+strings.Repeat(",v", 11)+",outside-preview\n", 31)+"outside-preview", true)
		if !s.HasHeader || s.Total != 33 || s.Matched != 33 || s.Columns != 13 ||
			s.ColumnStart != 0 || s.RowStart != 0 || len(s.Headers) != 12 || len(s.Rows) != 32 {
			t.Fatalf("wrong sheet window or totals: %+v", s)
		}
		if s.Headers[0] == nil || s.Headers[0].Text != "name" || s.Headers[1] == nil || *s.Headers[1] != (spaCSVCell{}) || s.Headers[2] != nil {
			t.Fatal("lost empty or missing header")
		}
		first := s.Rows[0]
		if first.Record != 2 || len(first.Cells) != 12 || first.Cells[0] == nil || first.Cells[0].Text != "one\ntwo" ||
			first.Cells[1] == nil || *first.Cells[1] != (spaCSVCell{}) || first.Cells[2] != nil || s.Rows[31].Record != 33 {
			t.Fatal("lost logical records or ragged cells")
		}

		long := strings.Repeat("雪", 20<<10)
		s = preview(long+",outside-preview\noutside-preview", false)
		if s.HasHeader || s.Headers != nil || s.Total != 2 || len(s.Rows) != 1 || s.Rows[0].Record != 1 || len(s.Rows[0].Cells) != 2 {
			t.Fatal("expected a partial first record without a header")
		}
		left, right := s.Rows[0].Cells[0], s.Rows[0].Cells[1]
		if left == nil || !left.More || left.Pending || left.Text != long[:csvCellPreview] || right == nil || !right.Pending {
			t.Fatal("truncated and pending values must stay distinct")
		}
		s = preview(long+",outside-preview\noutside-preview", true)
		if s.Total != 1 || s.Rows == nil || len(s.Rows) != 0 || len(s.Headers) != 2 ||
			s.Headers[0] == nil || !s.Headers[0].More || s.Headers[1] == nil || !s.Headers[1].Pending {
			t.Fatal("expected a partial header and an empty row array before the first data record")
		}
		s = preview("only", true)
		if s.Total != 0 || s.Matched != 0 || s.Rows == nil || len(s.Rows) != 0 || len(s.Headers) != 1 {
			t.Fatal("header-only file should have no data rows")
		}
	})
}
