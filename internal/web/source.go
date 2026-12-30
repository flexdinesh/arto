package web

import (
	"html/template"
	"net/http"
	"net/url"

	"github.com/flexdinesh/arto/internal/markdown"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

// maxCopyBytes is the readers' copy limit (js/file-reader.js and others).
const maxCopyBytes = 1 << 20

// sourceLine is one line of a source view: ui-source's rows.
type sourceLine struct {
	Number int
	HTML   template.HTML // escaped, with syntax spans
}

// hasSourceView reports whether a format is shown as something other than
// its text. TXT and log pages are their source; an image has none to read.
func hasSourceView(f posts.Format) bool {
	return f != posts.FormatTXT && f != posts.FormatLog && f != posts.FormatImage
}

// sourceRequested reads ?view=source and the addresses source views had
// before it: HTML artifacts' ?view=html, JSON's Original and CSV's Source.
func sourceRequested(q url.Values) bool {
	view := q.Get("view")
	return view == "source" || view == "html" || q.Get("json_view") == "original" || q.Get("csv_view") == "source"
}

// sourceLines splits a text artifact's source into highlighted lines.
func sourceLines(format posts.Format, source string) []sourceLine {
	lang := "markdown"
	switch format {
	case posts.FormatHTML, posts.FormatDesign:
		lang = "html"
	case posts.FormatMermaid:
		lang = ""
	}
	lines := markdown.SourceLines(lang, source)
	out := make([]sourceLine, len(lines))
	for i, line := range lines {
		out[i] = sourceLine{Number: i + 1, HTML: template.HTML(line)} // #nosec G203 -- escaped by markdown.SourceLines
	}
	return out
}

// fileSourceLines is a page of a stored file. JSON lines that are whole get
// colours; CSV pages may start inside a value, so they stay plain.
func fileSourceLines(format posts.Format, page filePage) []sourceLine {
	out := make([]sourceLine, len(page.Rows))
	for i, row := range page.Rows {
		lang := ""
		split := row.Continued || row.Partial ||
			i == 0 && page.StartsInsideLine ||
			i == len(page.Rows)-1 && page.Continues ||
			i+1 < len(page.Rows) && page.Rows[i+1].Continued
		if format == posts.FormatJSON && !split {
			lang = "json"
		}
		text := markdown.SourceLines(lang, row.Text)[0]
		out[i] = sourceLine{Number: row.Line, HTML: template.HTML(text)} // #nosec G203 -- escaped by markdown.SourceLines
	}
	return out
}

// sourcePage serves the source of an artifact the viewer can open. It is a
// page of its own without JavaScript; js/source-viewer.js shows its viewer
// over the artifact.
func (h *Handler) sourcePage(w http.ResponseWriter, r *http.Request, v postView) {
	v.Title = "Source · " + v.Title
	p := v.Post
	if !p.Format.IsReadableFile() {
		text := p.BodyMarkdown
		if p.HasDocument() {
			text = p.ArtifactHTML
		}
		v.Source = sourceLines(p.Format, text)
		h.render(w, r, http.StatusOK, "source", v)
		return
	}
	v.File = h.currentFileView(r, v, true)
	switch v.File.Status {
	case 0:
		return
	case http.StatusNotFound:
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	v.Source = fileSourceLines(p.Format, v.File.filePage)
	h.render(w, r, v.File.Status, "source", v)
}

// SourceFacts is the length and size of the whole source.
func (v postView) SourceFacts() string {
	lines, size := len(v.Source), int64(len(v.Post.BodyMarkdown))
	if v.Post.HasDocument() {
		size = int64(len(v.Post.ArtifactHTML))
	}
	if f := v.Post.File; f != nil {
		lines, size = f.Lines, f.SizeBytes
	}
	noun := "lines"
	if lines == 1 {
		noun = "line"
	}
	return thousands(lines) + " " + noun + " · " + ui.FileSize(size)
}
