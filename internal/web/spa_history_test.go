package web

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestSPAHistory(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, e *testkit.Env) {
		admin := e.Admin(t, "admin@example.com", "Admin")
		author := e.Member(t, admin, "author@example.com", "Author")
		team := e.SharedTeam(t, admin, "Notes", author)
		actor := posts.Actor{UserID: author.ID, TeamID: team.ID}
		html := "<!doctype html>\n<html><head><title>Old</title></head><body><script>alert(1)</script></body></html>"
		p := e.Post(t, posts.CreateInput{Actor: actor, Persona: e.Persona(t, author.ID, "writer", "Writer").Handle,
			Format: posts.FormatHTML, Status: posts.StatusPublished, Visibility: posts.VisibilityLink, Title: "First", BodyMarkdown: "About", ArtifactHTML: html})
		title, changed := "Second", strings.Replace(html, "Old", "New", 1)
		current, err := e.Posts.Update(t.Context(), posts.UpdateInput{Actor: actor, ID: p.ID, ExpectedVersion: 1, Title: &title, ArtifactHTML: &changed})
		if err != nil {
			t.Fatal(err)
		}
		h := spaTestHandler(e, author)
		token, other := e.Session(t, author.ID), e.Session(t, admin.ID)
		root := spaAPI + "artifacts/" + p.ID + "/revisions/"
		for _, suffix := range []string{"", "/diff"} {
			spaGet(t, h, "", root+"2"+suffix, 401, nil)
			spaGet(t, h, other, root+"2"+suffix, 404, nil)
			spaGet(t, h, token, root+"01"+suffix, 404, nil)
			spaGet(t, h, token, root+"3"+suffix, 404, nil)
			for _, session := range []string{token, other} {
				r := httptest.NewRequest(http.MethodGet, revisionURL(p.ID, 2)+suffix, nil)
				r.AddCookie(&http.Cookie{Name: "arto_session", Value: session})
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if session == token {
					if w.Code != 200 || !strings.Contains(w.Body.String(), `id="root"`) || strings.Contains(w.Body.String(), "<script>alert(") {
						t.Fatalf("revision document %s: %d", suffix, w.Code)
					}
				} else if w.Code != 404 {
					t.Fatalf("non-author document %s: %d", suffix, w.Code)
				}
			}
		}
		var first spaRevision
		wire := spaGet(t, h, token, root+"1", 200, &first)
		if len(first.Snapshot) == 0 || first.Path != postURL(current) || first.Home != "/t/notes/" || first.HTMLSource != html || strings.Contains(wire, "<script>") || first.Snapshot[0].Value != "First" || first.Newer != revisionURL(p.ID, 2) || first.Older != "" {
			t.Fatalf("wrong snapshot: %+v", first)
		}
		var diff spaRevisionDiff
		spaGet(t, h, token, root+"1/diff", 200, &diff)
		if diff.Version != 1 || diff.Body != nil || diff.HTML != nil || diff.File != nil || len(diff.Fields) != 0 {
			t.Fatal("first revision has a predecessor")
		}
		spaGet(t, h, token, root+"2/diff", 200, &diff)
		if diff.Body == nil || diff.Body.Added != 0 || diff.HTML == nil || diff.HTML.Added != 1 || diff.HTML.Removed != 1 || diff.Older != "" || len(diff.Fields) == 0 || !diff.Fields[0].Changed || diff.Fields[0].Was != "First" || diff.Fields[0].Now != "Second" {
			t.Fatalf("wrong changes: %+v", diff)
		}
	})
}

func TestSPAHistoryFiles(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, e *testkit.Env) {
		owner := e.Owner(t, "owner", "Owner")
		h := spaTestHandler(e, owner)
		in := posts.CreateInput{Actor: e.Actor(owner.ID), Persona: e.Persona(t, owner.ID, "writer", "Writer").Handle, Format: posts.FormatTXT, Status: posts.StatusDraft}
		before := strings.Repeat("old\n", maxFileDiffLines+1)
		after := strings.Repeat("new\n", maxFileDiffLines+1)
		file, err := e.Posts.CreateArtifactFile(t.Context(), in, posts.FileSource{Name: "notes.txt", Text: &before}, posts.ValidateTXT)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = e.Posts.UpdateArtifactFile(t.Context(), posts.UpdateInput{Actor: in.Actor, ID: file.ID, ExpectedVersion: 1}, in.Format, &posts.FileSource{Text: &after}, posts.ValidateTXT); err != nil {
			t.Fatal(err)
		}
		root := spaAPI + "artifacts/" + file.ID + "/revisions/"
		spaGet(t, h, "", root+"1?line=0", 400, nil)
		var text spaRevision
		spaGet(t, h, "", root+"1", 200, &text)
		if text.File == nil || text.File.Reader == nil || text.File.Reader.PageURL != storedFilePath(file.ID, 1, true)+"/page" {
			t.Fatal("missing historical reader")
		}
		get := func(query string) *spaFileDiff {
			t.Helper()
			var diff spaRevisionDiff
			spaGet(t, h, "", root+"2/diff?"+query, 200, &diff)
			if diff.File == nil || !diff.File.Large || diff.File.Before.Page == nil || diff.File.After.Page == nil {
				t.Fatal("missing paged comparison")
			}
			return diff.File
		}
		d := get("before_line=5&after_line=8")
		next, err := url.Parse(d.Before.Page.Next)
		if err != nil || next.Path != diffURL(file.ID, 2) {
			t.Fatal("missing next cursor")
		}
		d = get(next.RawQuery)
		if len(d.Before.Page.Rows) == 0 || len(d.After.Page.Rows) == 0 {
			t.Fatal("empty comparison page")
		}
		old, newer := d.Before.Page.Rows[0], d.After.Page.Rows[0]
		if old.Line != 5+filePageRows || newer.Line != 8 || old.Text != "old" || newer.Text != "new" || d.Before.DownloadURL != storedFilePath(file.ID, 1, true)+"/original" || d.After.DownloadURL != storedFilePath(file.ID, 2, true)+"/original" {
			t.Fatalf("lost snapshot or cursor: %+v %+v", old, newer)
		}
		for _, tc := range []struct {
			format            posts.Format
			source, view, raw string
		}{
			{posts.FormatCSV, `a,b
1,2
`, "csv_header=1&csv_record=2&csv_field=2", "csv_view=source"},
			{posts.FormatJSON, `[
42
]`, "json_view=tree", "json_view=original"},
		} {
			in.Format = tc.format
			c, err := e.Posts.CreateArtifactFile(t.Context(), in, posts.FileSource{Name: "snapshot." + string(tc.format), Text: &tc.source}, in.Format.FileValidator())
			if err != nil {
				t.Fatal(err)
			}
			path := spaAPI + "artifacts/" + c.ID + "/revisions/1?"
			var structured, source spaRevision
			spaGet(t, h, "", path+tc.view, 200, &structured)
			spaGet(t, h, "", path+tc.raw+"&line=2", 200, &source)
			if structured.File == nil || structured.File.Reader == nil || source.File == nil || source.File.Page == nil || len(source.File.Page.Rows) == 0 || source.File.Page.Rows[0].Line != 2 {
				t.Fatalf("%s lost structured or original view", tc.format)
			}
			if tc.format == posts.FormatCSV && (structured.File.Cell == nil || structured.File.Cell.Text != "2" || structured.File.Reader.Sheet == nil) {
				t.Fatal("missing CSV cell")
			}
			if tc.format == posts.FormatJSON && structured.File.Reader.Initial == nil {
				t.Fatal("missing JSON tree")
			}
		}
		in.Format, in.AltText = posts.FormatImage, "Earlier"
		encoded := base64.StdEncoding.EncodeToString(testkit.PNG(t, 32, 16))
		image, err := e.Posts.CreateArtifactFile(t.Context(), in, posts.FileSource{Name: "test.png", DataBase64: &encoded}, in.Format.FileValidator())
		if err != nil {
			t.Fatal(err)
		}
		alt := "Later"
		if _, err = e.Posts.UpdateArtifactFile(t.Context(), posts.UpdateInput{Actor: in.Actor, ID: image.ID, ExpectedVersion: 1, AltText: &alt}, in.Format, nil, in.Format.FileValidator()); err != nil {
			t.Fatal(err)
		}
		var comparison spaRevisionDiff
		spaGet(t, h, "", spaAPI+"artifacts/"+image.ID+"/revisions/2/diff", 200, &comparison)
		c := comparison.File
		if c == nil || !c.Unchanged || c.Before.Image == nil || c.After.Image == nil || c.Before.Image.Path != storedImagePath(image.ID, 1, true) || c.Before.Image.Alt != "Earlier" || c.After.Image.Alt != "Later" {
			t.Fatal("image metadata did not follow revision")
		}
	})
}
