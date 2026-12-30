package web_test

import (
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
)

func saveCSV(t *testing.T, f fixture, a posts.Actor, visibility posts.Visibility, status posts.Status, source string, header *bool) posts.FileCommit {
	t.Helper()
	c, err := f.svc.CreateArtifactFile(t.Context(), posts.CreateInput{
		Actor: a, Persona: "claude-ops", Format: posts.FormatCSV, Visibility: visibility, Status: status,
	}, posts.FileSource{Name: "synthetic-deployments.csv", Text: &source, HasHeader: header}, posts.ValidateCSV)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func csvPageLink(t *testing.T, body, label string) string {
	t.Helper()
	re := regexp.MustCompile(`href="([^"]+)"[^>]*>` + regexp.QuoteMeta(label) + `</a>`)
	match := re.FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("could not find %q link", label)
	}
	target, _, _ := strings.Cut(html.UnescapeString(match[1]), "#")
	return target
}

func TestCSVSheetAndSource(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.env.Actor(f.alice.id)
	original := "\uFEFFID,ID,,Note" + strings.Repeat(",extra", 8) + ",Last\r\n" +
		"00017,=123,,\"quoted, \"\"word\"\"\r\nsecond line\"\r\n" +
		strings.Repeat("row,2,3\r\n", 33) +
		"final-record,2,3" + strings.Repeat(",v", 9) + ",far-column"
	c := saveCSV(t, f, a, posts.VisibilityLink, posts.StatusPublished, original, nil)
	p, err := f.svc.Get(t.Context(), a, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := postPath(p)
	first := f.getAs(t, nil, path+"?panel=details")
	first.wantStatus(t, http.StatusOK)
	first.wantContains(t, "Columns A–L", "00017", "First record as header",
		"formula-like cells", "Next rows", "Next columns", "Empty", "Missing", "uneven number", "Saved header",
		"quoted, &#34;word&#34;")
	first.wantNotContains(t, "far-column", "final-record")
	if strings.Count(first.body, "<span class=\"csv-file__label\">ID</span>")+strings.Count(first.body, "<bdi class=\"csv-file__label\">ID</bdi>") != 2 {
		t.Fatal("duplicate headers were lost")
	}
	next := f.getAs(t, nil, csvPageLink(t, first.body, "Next rows"))
	next.wantStatus(t, http.StatusOK)
	next.wantContains(t, "final-record", "Previous rows")
	far := f.getAs(t, nil, csvPageLink(t, next.body, "Next columns"))
	far.wantStatus(t, http.StatusOK)
	far.wantContains(t, "far-column", "Columns M–M", "Previous columns")
	headerOff := f.getAs(t, nil, csvPageLink(t, first.body, "Show header as data"))
	headerOff.wantStatus(t, http.StatusOK)
	headerOff.wantContains(t, "No header", "36 data rows", "Use first record as header")
	f.getAs(t, nil, path).wantContains(t, "35 data rows", "First record as header")

	source := f.getAs(t, nil, path+"?view=source&file_version=1")
	source.wantStatus(t, http.StatusOK)
	source.wantContains(t, "CSV source", "\uFEFFID,ID,,Note", "far-column")
	source.wantNotContains(t, "Find in sheet")
	download := f.getAs(t, nil, fileRoute(c.ID, 1, false, "original"))
	download.wantStatus(t, http.StatusOK)
	if download.body != original {
		t.Fatal("download changed the original bytes")
	}
	page := fileRoute(c.ID, 1, false, "page") + "?offset=0"
	f.getAs(t, nil, page).wantContains(t, "\uFEFFID,ID,,Note")
	f.getAs(t, nil, path+"?csv_column=13&file_version=1").wantStatus(t, http.StatusBadRequest)
	f.getAs(t, nil, path+"?csv_continue=2.1.1.1.1&file_version=1").wantStatus(t, http.StatusBadRequest)

	updated := "id,count\n001,9.5"
	off := false
	if _, err := f.svc.UpdateArtifactFile(t.Context(), posts.UpdateInput{
		Actor: a, ID: c.ID, ExpectedVersion: 1,
	}, posts.FormatCSV, &posts.FileSource{Text: &updated, HasHeader: &off}, posts.ValidateCSV); err != nil {
		t.Fatal(err)
	}
	f.getAs(t, nil, csvPageLink(t, first.body, "Next rows")).wantContains(t, "Reload artifact")
	f.getAs(t, nil, fileRoute(c.ID, 1, false, "original")).wantStatus(t, http.StatusConflict)
	f.getAs(t, nil, path).wantContains(t, "2 data rows", "No header", "9.5")
}

func TestCSVOversizedCellAndWideSheetContinuation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.env.Actor(f.alice.id)
	original := "Heading,Second\r\n\"" + strings.Repeat("雪", 34_000) + "end-of-cell\",right-of-cell\r\n" +
		strings.Repeat(",", 110_000) + "far-right\r\nfinal"
	no := false
	c := saveCSV(t, f, a, posts.VisibilityLink, posts.StatusPublished, original, &no)
	p, err := f.svc.Get(t.Context(), a, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := postPath(p)
	first := f.getAs(t, nil, path)
	first.wantStatus(t, http.StatusOK)
	first.wantContains(t, "Continue sheet", "Continues")
	first.wantNotContains(t, "end-of-cell", "right-of-cell", "far-right")
	continued := first
	for i := 0; i < 6 && !strings.Contains(continued.body, "right-of-cell"); i++ {
		continued = f.getAs(t, nil, csvPageLink(t, continued.body, "Continue sheet"))
		continued.wantStatus(t, http.StatusOK)
	}
	continued.wantContains(t, "right-of-cell")

	inspectPath := path + "?csv_record=2&csv_field=1"
	inspection := f.getAs(t, nil, inspectPath)
	inspection.wantStatus(t, http.StatusOK)
	inspection.wantContains(t, "Record 2 · A", "Continue cell")
	inspection.wantNotContains(t, "end-of-cell")
	for i := 0; i < 28 && strings.Contains(inspection.body, "Continue cell"); i++ {
		inspection = f.getAs(t, nil, csvPageLink(t, inspection.body, "Continue cell"))
		inspection.wantStatus(t, http.StatusOK)
	}
	inspection.wantContains(t, "end-of-cell")
	inspection.wantNotContains(t, "Continue cell")
	f.getAs(t, nil, path+"?csv_row=2&csv_column="+strconv.Itoa(110_000)).wantContains(t, "far-right")
	f.getAs(t, nil, path+"?csv_view=source&tail=1").wantContains(t, "far-right", "final")
}

func TestCSVSheetContinuationBeforeFirstDataRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.env.Actor(f.alice.id)
	original := strings.Repeat("h", 60<<10) + "\r\nfirst-data-record"
	c := saveCSV(t, f, a, posts.VisibilityLink, posts.StatusPublished, original, nil)
	p, err := f.svc.Get(t.Context(), a, c.ID)
	if err != nil {
		t.Fatal(err)
	}

	first := f.getAs(t, nil, postPath(p))
	first.wantStatus(t, http.StatusOK)
	first.wantNotContains(t, "first-data-record")
	next := f.getAs(t, nil, csvPageLink(t, first.body, "Continue sheet"))
	next.wantStatus(t, http.StatusOK)
	next.wantContains(t, "first-data-record")
}
