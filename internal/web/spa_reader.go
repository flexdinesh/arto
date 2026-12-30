package web

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/flexdinesh/arto/internal/design"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

type spaReader struct {
	DownloadURL string    `json:"downloadUrl"`
	HasSource   bool      `json:"hasSource"`
	CanCopy     bool      `json:"canCopy"`
	File        *spaFile  `json:"file,omitempty"`
	Image       *spaImage `json:"image,omitempty"`
	// Screens lists what a design preview shows, one sandboxed document each.
	Screens []design.Screen `json:"screens,omitempty"`
}

type spaImage struct {
	Name     string `json:"name"`
	Alt      string `json:"alt"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Animated bool   `json:"animated"`
	Path     string `json:"path"`
}

type spaFile struct {
	Format      posts.Format `json:"format"`
	Name        string       `json:"name"`
	SizeBytes   int64        `json:"sizeBytes"`
	Lines       int          `json:"lines"`
	OriginalURL string       `json:"originalUrl"`
	PageURL     string       `json:"pageUrl"`
	WorkerURL   string       `json:"workerUrl"`

	// Keep zero values for fields belonging to this format only.
	LevelsURL     *string               `json:"levelsUrl,omitempty"`
	LogCounts     *posts.LogLevelCounts `json:"logCounts,omitempty"`
	Sheet         *spaCSVSheet          `json:"sheet,omitempty"`
	HasHeader     *bool                 `json:"hasHeader,omitempty"`
	RaggedRecords *int                  `json:"raggedRecords,omitempty"`
	FormulaCells  *int                  `json:"formulaCells,omitempty"`
	Depth         *int                  `json:"depth,omitempty"`
	Initial       *jsonView             `json:"initial,omitempty"`
}

// p comes from readablePost. Only the bounded CSV and JSON previews need blob I/O.
func (h *Handler) spaReader(r *http.Request, p posts.Post, userID string) (spaReader, error) {
	v := postView{Post: p}
	out := spaReader{
		DownloadURL: v.DownloadURL(), HasSource: hasSourceView(p.Format), CanCopy: v.CopyFileURL() != "",
		Screens: p.Screens(),
	}
	if !p.Format.IsReadableFile() {
		return out, nil
	}
	if version := r.URL.Query().Get("file_version"); version != "" && version != strconv.Itoa(p.Version) {
		return spaReader{}, posts.ErrConflict
	}
	f := p.File
	if f == nil {
		return spaReader{}, posts.ErrNotFound
	}
	if p.Format == posts.FormatImage {
		if f.Image == nil {
			return spaReader{}, posts.ErrNotFound
		}
		out.Image = &spaImage{
			Name: f.Name, Alt: p.AltText, Width: f.Width, Height: f.Height,
			Animated: f.Image.Animated, Path: storedImagePath(p.ID, p.Version, false),
		}
		return out, nil
	}
	endpoint := storedFilePath(p.ID, p.Version, false)
	file := &spaFile{
		Format: p.Format, Name: f.Name, SizeBytes: f.SizeBytes, Lines: f.Lines,
		OriginalURL: out.DownloadURL, PageURL: endpoint + "/page",
	}
	switch p.Format {
	case posts.FormatTXT, posts.FormatLog:
		file.WorkerURL = ui.AssetURL("js/file-worker.js")
		levels := ""
		if p.Format == posts.FormatLog {
			levels = endpoint + "/levels"
			file.LogCounts = f.LogCounts
		}
		file.LevelsURL = &levels
	case posts.FormatCSV:
		if f.CSV == nil {
			return spaReader{}, posts.ErrFileStorage
		}
		sheet, err := h.spaCSVPreview(r, p)
		if err != nil {
			return spaReader{}, err
		}
		file.Sheet = sheet
		file.WorkerURL = ui.AssetURL("js/csv-worker.js")
		file.HasHeader = &f.CSV.HasHeader
		file.RaggedRecords = &f.CSV.RaggedRecords
		file.FormulaCells = &f.CSV.FormulaCells
	case posts.FormatJSON:
		d, reader, err := h.posts.OpenReadableFile(r.Context(), userID, p.ID, p.Version)
		if err != nil {
			return spaReader{}, err
		}
		defer reader.Close()
		initial, err := readJSONPreview(reader, d)
		if err != nil {
			return spaReader{}, err
		}
		file.WorkerURL = ui.AssetURL("js/json-worker.js")
		file.Depth, file.Initial = &d.JSON.Depth, &initial
	}
	out.File = file
	return out, nil
}

type spaSource struct {
	StartsInsideLine bool            `json:"startsInsideLine"`
	Continues        bool            `json:"continues"`
	Facts            string          `json:"facts"`
	Lines            []spaSourceLine `json:"lines"`
	Previous         string          `json:"previous"`
	Next             string          `json:"next"`
}

type spaSourceLine struct {
	Number int    `json:"number"`
	HTML   string `json:"html"`
}

func (h *Handler) spaSource(w http.ResponseWriter, r *http.Request, u identity.User) {
	id := linkpreview.PostIDFromPathSegment(r.PathValue("id"))
	rd, _, err := h.readablePost(r, id)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	p := rd.Post
	if !hasSourceView(p.Format) {
		spaReject(w, http.StatusNotFound)
		return
	}
	v := postView{base: base{User: u}, Post: p}
	var out spaSource
	if p.Format.IsReadableFile() {
		file := h.currentFileView(r, v, true)
		if file.Status == 0 {
			return
		}
		if file.Status != http.StatusOK {
			spaReject(w, file.Status)
			return
		}
		v.Source = fileSourceLines(p.Format, file.filePage)
		out.StartsInsideLine, out.Continues = file.StartsInsideLine, file.Continues
		query := func(pos *fileCursor) string {
			if pos == nil {
				return ""
			}
			q := cloneFileQuery(file.Params)
			pos.addQuery(q, "")
			return q.Encode()
		}
		out.Previous, out.Next = query(file.Previous), query(file.Next)
	} else {
		text := p.BodyMarkdown
		if p.HasDocument() {
			text = p.ArtifactHTML
		}
		v.Source = sourceLines(p.Format, text)
	}
	out.Facts = v.SourceFacts()
	out.Lines = make([]spaSourceLine, len(v.Source))
	for i, line := range v.Source {
		out.Lines[i] = spaSourceLine{Number: line.Number, HTML: string(line.HTML)}
	}
	_ = json.NewEncoder(w).Encode(out)
}
