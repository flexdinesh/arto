package web

import (
	"encoding/base64"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestSPASource(t *testing.T) {
	t.Parallel()
	testkit.EachDeployed(t, func(t *testing.T, e *testkit.Env) {
		owner := e.Owner(t, "owner", "Owner")
		other := e.Owner(t, "other", "Other")
		token := e.Session(t, owner.ID)
		input := posts.CreateInput{
			Actor: e.Actor(owner.ID), Persona: e.Persona(t, owner.ID, "agent", "Agent").Handle,
			Format: posts.FormatHTML, Status: posts.StatusDraft, BodyMarkdown: "About",
			ArtifactHTML: "<!doctype html>\n<html><head><title>Title</title></head><body><script>alert(1)</script></body></html>",
		}
		p := e.Post(t, input)
		handler := spaTestHandler(e, owner)
		get := func(session, id, query string, status int) spaSource {
			t.Helper()
			target := spaAPI + "artifacts/" + id + "/source?" + query
			var page spaSource
			if status == http.StatusOK {
				spaGet(t, handler, session, target, status, &page)
			} else {
				spaGet(t, handler, session, target, status, nil)
			}
			return page
		}
		otherToken := e.Session(t, other.ID)
		get(otherToken, p.ID, "", 404)
		page := get(token, strings.TrimPrefix(postURL(p), "/p/"), "", 200)
		tags := regexp.MustCompile(`</?span[^>]*>`)
		var lines []string
		for i, line := range page.Lines {
			text := tags.ReplaceAllString(line.HTML, "")
			if line.Number != i+1 || strings.Contains(text, "<") {
				t.Fatalf("unsafe or misnumbered source: %+v", line)
			}
			lines = append(lines, html.UnescapeString(text))
		}
		if strings.Join(lines, "\n") != p.ArtifactHTML || page.Previous != "" || page.Next != "" {
			t.Fatal("HTML source did not preserve the authored document")
		}

		csv := "value\n" + strings.Repeat("<script>\n", filePageRows) + "last"
		file, err := e.Posts.CreateArtifactFile(t.Context(), posts.CreateInput{
			Actor: input.Actor, Persona: input.Persona, Format: posts.FormatCSV, Status: posts.StatusDraft,
		}, posts.FileSource{Name: "rows.csv", Text: &csv}, posts.ValidateCSV)
		if err != nil {
			t.Fatal(err)
		}
		first := get(token, file.ID, "", 200)
		q, err := url.ParseQuery(first.Next)
		if err != nil || q.Get("file_version") != "1" || first.Previous != "" || len(first.Lines) != filePageRows ||
			first.Lines[1].HTML != "&lt;script&gt;" || first.Facts == "" {
			t.Fatalf("first source page: %q %q, %d lines", first.Next, first.Facts, len(first.Lines))
		}
		last := get(token, file.ID, first.Next, 200)
		if last.Next != "" || last.Previous == "" || last.Facts != first.Facts || len(last.Lines) != 2 ||
			last.Lines[1].Number != filePageRows+2 || last.Lines[1].HTML != "last" {
			t.Fatalf("last source page: %+v", last)
		}
		if back := get(token, file.ID, last.Previous, 200); !slices.Equal(first.Lines, back.Lines) {
			t.Fatal("previous cursor lost source lines")
		}
		get(token, file.ID, "line=0", 400)
		if _, err := e.Posts.UpdateArtifactFile(t.Context(), posts.UpdateInput{
			Actor: input.Actor, ID: file.ID, ExpectedVersion: file.Version,
		}, posts.FormatCSV, &posts.FileSource{Text: &csv}, posts.ValidateCSV); err != nil {
			t.Fatal(err)
		}
		get(token, file.ID, first.Next, 409)
		get(otherToken, file.ID, first.Next, 404)
	})
}

func TestSPAReaderFiles(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, e *testkit.Env) {
		owner := e.Owner(t, "owner", "Owner")
		persona := e.Persona(t, owner.ID, "agent", "Agent")
		ctx := t.Context()
		h := spaTestHandler(e, owner)
		for _, tc := range []struct {
			format             posts.Format
			name, text, worker string
		}{
			{posts.FormatTXT, "empty.txt", "", "file"},
			{posts.FormatLog, "events.log", "WARN: private-marker\n", "file"},
			{posts.FormatCSV, "table.csv", strings.Repeat("value,1\n", csvSheetRows) + "private-marker,2\n", "csv"},
			{posts.FormatJSON, "values.json", `[9007199254740993,"` + strings.Repeat("x", filePageBytes) + `private-marker"]`, "json"},
			{posts.FormatImage, "test.png", "", ""},
		} {
			t.Run(string(tc.format), func(t *testing.T) {
				in := posts.CreateInput{Actor: e.Actor(owner.ID), Persona: persona.Handle, Format: tc.format, Status: posts.StatusDraft}
				source := posts.FileSource{Name: tc.name, Text: &tc.text}
				if tc.format == posts.FormatCSV {
					header := false
					source.HasHeader = &header
				}
				if tc.format == posts.FormatImage {
					in.AltText = "Example"
					encoded := base64.StdEncoding.EncodeToString(testkit.PNG(t, 32, 16))
					source.Text, source.DataBase64 = nil, &encoded
				}
				c, err := e.Posts.CreateArtifactFile(ctx, in, source, tc.format.FileValidator())
				if err != nil {
					t.Fatal(err)
				}
				p, err := e.Posts.GetReadable(ctx, owner.ID, c.ID)
				if err != nil {
					t.Fatal(err)
				}
				// Direct documents must validate the same file positions and
				// version as the API.
				document := func(query string, status int) {
					t.Helper()
					r := httptest.NewRequest(http.MethodGet, postURL(p)+query, nil)
					w := httptest.NewRecorder()
					h.ServeHTTP(w, r)
					if w.Code != status || !strings.Contains(w.Body.String(), `id="root"`) ||
						w.Header().Get("Cache-Control") != privateCache {
						t.Fatalf("%s: expected React document %d, got %d %.160s", r.URL, status, w.Code, w.Body.String())
					}
				}
				document("", 200)
				document("?focus=1&from=q%3Dquery", 200)
				document("?file_version=2", 409)
				switch tc.format {
				case posts.FormatTXT, posts.FormatLog:
					document("?line=0", 400)
					document("?tail=1&file_version=1", 200)
				case posts.FormatJSON:
					document("?json_view=original", 200)
					document("?view=source&offset=999999", 400)
				case posts.FormatCSV:
					document("?csv_view=source&line=1&file_version=1", 200)
					document("?csv_view=sheet&csv_header=0&csv_row=0", 200)
				}
				target := spaAPI + "artifacts/" + p.ID
				var got spaArtifact
				body := spaGet(t, h, "", target+"?file_version=1", 200, &got)
				spaGet(t, h, "", target+"?file_version=2", 409, nil)
				if !got.HasSource {
					spaGet(t, h, "", target+"/source", 404, nil)
				}
				if strings.Contains(body, "private-marker") || strings.Contains(body, p.File.SHA256) {
					t.Fatal("reader exposed file contents or digest")
				}
				path := "/_/files/" + p.ID + "/1/"
				if got.Format != string(tc.format) || got.DownloadURL != path+"original" || got.HasSource != (tc.format == posts.FormatCSV || tc.format == posts.FormatJSON) ||
					got.CanCopy != (tc.format != posts.FormatImage) {
					t.Fatalf("reader controls: %+v", got)
				}
				r := httptest.NewRequest(http.MethodGet, got.DownloadURL, nil)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") ||
					(tc.format != posts.FormatImage && w.Body.String() != tc.text) {
					t.Fatal("download did not return the original attachment")
				}
				f := got.File
				if tc.format == posts.FormatImage {
					if f != nil || got.Image == nil || got.Image.Path != "/_/images/"+p.ID+"/1" || got.Image.Alt != in.AltText ||
						got.Image.Width != 32 || got.Image.Height != 16 || got.Image.Animated {
						t.Fatalf("image: %+v", got.Image)
					}
					return
				}
				if f == nil || got.Image != nil || f.Name != tc.name || f.SizeBytes != int64(len(tc.text)) ||
					f.OriginalURL != got.DownloadURL || f.PageURL != path+"page" || !strings.HasPrefix(f.WorkerURL, "/static/js/"+tc.worker+"-worker.js?v=") {
					t.Fatalf("file: %+v", f)
				}
				switch tc.format {
				case posts.FormatTXT:
					if f.LevelsURL == nil || *f.LevelsURL != "" || f.LogCounts != nil {
						t.Fatal("TXT received log controls")
					}
				case posts.FormatLog:
					if f.LevelsURL == nil || *f.LevelsURL != path+"levels" || f.LogCounts == nil || *f.LogCounts != (posts.LogLevelCounts{4: 1}) {
						t.Fatal("log levels missing or out of order")
					}
				case posts.FormatCSV:
					if f.Sheet == nil || f.LevelsURL != nil || f.HasHeader == nil || *f.HasHeader || f.FormulaCells == nil || *f.FormulaCells != 0 || f.RaggedRecords == nil || *f.RaggedRecords != 0 {
						t.Fatal("missing zero-valued CSV facts")
					}
				case posts.FormatJSON:
					if f.LevelsURL != nil || f.Depth == nil || *f.Depth != 1 || f.Initial == nil || len(f.Initial.Rows) != 2 ||
						f.Initial.Rows[0].Preview != "9007199254740993" || !f.Initial.Rows[1].Continues {
						t.Fatal("missing or lossy JSON preview")
					}
					var first, middle, last spaSource
					spaGet(t, h, "", target+"/source", 200, &first)
					spaGet(t, h, "", target+"/source?"+first.Next, 200, &middle)
					spaGet(t, h, "", target+"/source?"+middle.Next, 200, &last)
					if first.StartsInsideLine || !first.Continues || !middle.StartsInsideLine || !middle.Continues ||
						!last.StartsInsideLine || last.Continues {
						t.Fatal("source lost a split line across page boundaries")
					}
				}
			})
		}
	})
}

func TestSPAMissingFile(t *testing.T) {
	t.Parallel()
	testkit.Each(t, func(t *testing.T, e *testkit.Env) {
		owner := e.Owner(t, "owner", "Owner")
		data := `{"a":1}`
		file, err := e.Posts.CreateArtifactFile(t.Context(), posts.CreateInput{
			Actor: e.Actor(owner.ID), Persona: e.Persona(t, owner.ID, "agent", "Agent").Handle,
			Format: posts.FormatJSON, Status: posts.StatusDraft,
		}, posts.FileSource{Name: "missing.json", Text: &data}, posts.ValidateJSON)
		if err != nil {
			t.Fatal(err)
		}
		for entry, err := range e.Blobs.List(t.Context(), "artifact-files/original/") {
			if err != nil {
				t.Fatal(err)
			}
			if err := e.Blobs.Delete(t.Context(), entry.Key); err != nil {
				t.Fatal(err)
			}
		}
		h := spaTestHandler(e, owner)
		p, err := e.Posts.GetReadable(t.Context(), owner.ID, file.ID)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, postURL(p), nil))
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("missing file document = %d", w.Code)
		}
		target := spaAPI + "artifacts/" + file.ID
		spaGet(t, h, "", target, 503, nil)
		spaGet(t, h, "", target+"/source", 503, nil)
	})
}
