package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

// Only the current post's navigation and display title accompany a snapshot.
// Neither the current source nor a historical HTML document is rendered here.
type spaHistory struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Path    string    `json:"path"`
	Home    string    `json:"home"`
	Version int       `json:"version"`
	Total   int       `json:"total"`
	Format  string    `json:"format"`
	Saved   time.Time `json:"saved"`
	Note    string    `json:"note"`
	Via     string    `json:"via"`
	Newer   string    `json:"newer"`
	Older   string    `json:"older"`
}

type spaRevision struct {
	spaHistory
	Persona    string             `json:"persona"`
	Snapshot   []spaSnapshotField `json:"snapshot"`
	Body       string             `json:"body"`
	HTMLSource string             `json:"htmlSource"`
	File       *spaHistoryFile    `json:"file,omitempty"`
}

type spaSnapshotField struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type spaRevisionDiff struct {
	spaHistory
	Fields []fieldChange `json:"fields"`
	Body   *spaLineDiff  `json:"body,omitempty"`
	HTML   *spaLineDiff  `json:"html,omitempty"`
	File   *spaFileDiff  `json:"file,omitempty"`
}

type spaLineDiff struct {
	Added   int       `json:"added"`
	Removed int       `json:"removed"`
	Rows    []diffRow `json:"rows"`
}

type spaFileDiff struct {
	spaLineDiff
	Before    spaHistoryFile `json:"before"`
	After     spaHistoryFile `json:"after"`
	Large     bool           `json:"large"`
	Unchanged bool           `json:"unchanged"`
	Previous  string         `json:"previous"`
	Next      string         `json:"next"`
}

type spaHistoryFile struct {
	Version      int             `json:"version"`
	Name         string          `json:"name"`
	SizeBytes    int64           `json:"sizeBytes"`
	SHA256       string          `json:"sha256"`
	Lines        int             `json:"lines"`
	DownloadURL  string          `json:"downloadUrl"`
	FormulaCells int             `json:"formulaCells"`
	Records      int             `json:"records"`
	Root         string          `json:"root"`
	Depth        int             `json:"depth"`
	Image        *spaImage       `json:"image,omitempty"`
	MIME         string          `json:"mime"`
	Frames       int             `json:"frames"`
	Reader       *spaFile        `json:"reader,omitempty"`
	Page         *spaHistoryPage `json:"page,omitempty"`
	Cell         *spaHistoryCell `json:"cell,omitempty"`
}

type spaHistoryCell struct {
	Record    int    `json:"record"`
	Column    string `json:"column"`
	Text      string `json:"text"`
	Missing   bool   `json:"missing"`
	Continued bool   `json:"continued"`
	Next      string `json:"next"`
}

type spaHistoryPage struct {
	Rows             []fileRow `json:"rows"`
	Previous         string    `json:"previous"`
	Next             string    `json:"next"`
	StartsInsideLine bool      `json:"startsInsideLine"`
	Continues        bool      `json:"continues"`
	Message          string    `json:"message"`
	Reload           string    `json:"reload"`
}

func historySource(via string) string {
	switch {
	case strings.HasPrefix(via, "pat:"):
		return "Legacy agent"
	case strings.HasPrefix(via, "oauth:"):
		return "OAuth agent"
	default:
		return via
	}
}

func (h *Handler) historyHeader(r *http.Request, p posts.Post, rev posts.Revision, total int, newer, older string) spaHistory {
	return spaHistory{ID: p.ID, Title: label(p), Path: postURL(p), Home: h.postHome(r, p),
		Version: rev.Version, Total: total, Format: formatName(rev.Format), Saved: rev.CreatedAt,
		Note: capitalize(rev.EditNote), Via: historySource(rev.Via), Newer: newer, Older: older}
}

func (h *Handler) spaRevision(w http.ResponseWriter, r *http.Request, u identity.User) {
	data, status, err := h.revisionData(r, u.ID)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	if status == 0 {
		return
	}
	if status != http.StatusOK {
		spaReject(w, status)
		return
	}
	p, rev := data.Post, data.Revision
	out := spaRevision{spaHistory: h.historyHeader(r, p, rev, data.Total, data.NewerURL, data.OlderURL),
		Persona: p.Persona.Name, Body: rev.BodyMarkdown, HTMLSource: rev.ArtifactHTML}
	// Apply the same visibility, legacy metadata and local-mode rules as the diff.
	for _, field := range fieldChanges(rev, rev, h.local(), h.teamsOn()) {
		if field.Unavailable {
			continue
		}
		value := field.Now
		if value == "" {
			value = field.EmptyText
		}
		if field.Label == "Visibility" && rev.Visibility == posts.VisibilityLink {
			value = accessLabel(string(rev.Visibility))
		}
		out.Snapshot = append(out.Snapshot, spaSnapshotField{Label: field.Label, Value: value})
	}
	if rev.Format.IsReadableFile() {
		f := historyFile(p.ID, fileSnapshot{Version: rev.Version, Descriptor: data.File.Descriptor, DownloadURL: data.File.OriginalURL, Alt: rev.AltText}, data.File)
		out.File = &f
	}
	_ = json.NewEncoder(w).Encode(out)
}

func linesChanged(added, removed int, rows []diffRow) spaLineDiff {
	if rows == nil {
		rows = []diffRow{}
	}
	return spaLineDiff{Added: added, Removed: removed, Rows: rows}
}

func (h *Handler) spaRevisionDiff(w http.ResponseWriter, r *http.Request, u identity.User) {
	data, err := h.diffData(r, u.ID)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	p, rev := data.Post, data.Revision
	out := spaRevisionDiff{spaHistory: h.historyHeader(r, p, rev, data.Total, data.NewerURL, data.OlderURL), Fields: data.Fields}
	if rev.Version == 1 {
		out.Fields = []fieldChange{}
	} else if c := data.File; c != nil {
		out.File = &spaFileDiff{spaLineDiff: linesChanged(c.Added, c.Removed, c.Rows),
			Before: historyFile(p.ID, c.Before, c.OldPage), After: historyFile(p.ID, c.After, c.NewPage),
			Large: c.Large, Unchanged: c.Unchanged, Previous: c.PreviousURL, Next: c.NextURL}
	} else {
		body := linesChanged(data.Added, data.Removed, data.Rows)
		out.Body = &body
		if rev.ArtifactHTML != "" || data.Previous.ArtifactHTML != "" {
			html := linesChanged(data.ArtifactAdded, data.ArtifactRemoved, data.ArtifactRows)
			out.HTML = &html
		}
	}
	_ = json.NewEncoder(w).Encode(out)
}

// A small inline comparison needs facts and downloads only. Large ones
// retain the two independent, server-validated cursors from compareFiles.
func historyFile(id string, s fileSnapshot, v fileView) spaHistoryFile {
	d := s.Descriptor
	out := spaHistoryFile{Version: s.Version, Name: d.Name, SizeBytes: d.SizeBytes, SHA256: d.SHA256, Lines: d.Lines, DownloadURL: s.DownloadURL, MIME: d.MIME}
	if d.Image != nil {
		out.Frames = d.Image.Frames
		out.Image = &spaImage{Name: d.Name, Alt: s.Alt, Width: d.Width, Height: d.Height, Animated: d.Image.Animated, Path: storedImagePath(id, s.Version, true)}
		return out
	}
	if d.CSV != nil {
		out.Records, out.FormulaCells = d.CSV.Records, d.CSV.FormulaCells
	}
	if d.JSON != nil {
		out.Root, out.Depth = d.JSON.Root.Type, d.JSON.Depth
	}
	if v.Status == 0 {
		return out
	}
	reader := &spaFile{Format: d.Format, Name: d.Name, SizeBytes: d.SizeBytes, Lines: d.Lines, OriginalURL: s.DownloadURL, PageURL: v.PageURL}
	switch {
	case v.Status != http.StatusOK:
		out.Page = &spaHistoryPage{Rows: []fileRow{}, Message: v.Message, Reload: v.ReloadURL}
	case v.prefix == "" && (d.Format == posts.FormatTXT || d.Format == posts.FormatLog):
		reader.WorkerURL = ui.AssetURL("js/file-worker.js")
		reader.LevelsURL = &v.LevelsURL
		if d.Format == posts.FormatLog {
			reader.LogCounts = &d.LogCounts
		}
		out.Reader = reader
	case v.CSV.Mode == "sheet":
		reader.WorkerURL = ui.AssetURL("js/csv-worker.js")
		reader.Sheet = spaSheet(v.CSV, d.CSV.MaxColumns)
		reader.HasHeader, reader.RaggedRecords, reader.FormulaCells = &v.CSV.HasHeader, &d.CSV.RaggedRecords, &d.CSV.FormulaCells
		out.Reader = reader
		if c := v.CSV.Inspector; c != nil {
			out.Cell = &spaHistoryCell{Record: c.Record, Column: c.Letter, Text: c.Text, Missing: c.Missing, Continued: c.Continued, Next: c.NextURL}
		}
	case v.JSONView == "tree":
		reader.WorkerURL = ui.AssetURL("js/json-worker.js")
		reader.Depth, reader.Initial = &d.JSON.Depth, &v.JSON
		out.Reader = reader
	default:
		rows := v.Rows
		if rows == nil {
			rows = []fileRow{}
		}
		out.Page = &spaHistoryPage{Rows: rows, Previous: v.PreviousURL, Next: v.NextURL, StartsInsideLine: v.StartsInsideLine, Continues: v.Continues}
	}
	return out
}
