package web

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

type fileView struct {
	Descriptor posts.FileDescriptor
	JSON       jsonView
	JSONView   string
	CSV        csvView
	Image      *imageView
	filePage
	OriginalURL, PageURL, ReloadURL string
	LevelsURL, StartURL, EndURL     string
	Action, PreviousURL, NextURL    string
	LineField, Message              string
	Status                          int
	Params                          url.Values
	prefix                          string
	// SourcePage is the artifact's source page, for js/json-reader.js.
	SourcePage string
	source     bool // the source page: JSON and CSV as the original text
}

func makeFileView(path, reload string, q url.Values, prefix, id string, version int, history bool) fileView {
	endpoint := storedFilePath(id, version, history)
	return fileView{
		Action: path, ReloadURL: reload, LineField: prefix + "line", prefix: prefix,
		OriginalURL: endpoint + "/original", PageURL: endpoint + "/page", Params: q, Status: http.StatusOK,
	}
}

func (f fileView) link(pos *fileCursor) string {
	if pos == nil {
		return ""
	}
	q := cloneFileQuery(f.Params)
	pos.addQuery(q, f.prefix)
	return f.Action + "?" + q.Encode() + "#file-" + f.LineField
}

func cloneFileQuery(q url.Values) url.Values {
	out := make(url.Values, len(q))
	for name, value := range q {
		out[name] = value
	}
	return out
}

func (h *Handler) fillFileView(r *http.Request, view fileView, d posts.FileDescriptor, reader io.ReadSeekCloser, err error, prefix string) fileView {
	view.Descriptor = d
	if d.Format == posts.FormatLog {
		view.LevelsURL = view.PageURL[:len(view.PageURL)-len("/page")] + "/levels"
		view.StartURL = view.link(&fileCursor{Line: 1, Offset: -1})
		view.EndURL = view.link(&fileCursor{Tail: true})
	}
	if reader != nil {
		defer reader.Close()
	}
	if err == nil {
		q := r.URL.Query()
		var target fileCursor
		if d.Format == posts.FormatJSON {
			view.JSONView = "tree"
			if view.source {
				view.JSONView = "original"
			} else if q.Get(prefix+"json_view") == "original" {
				view.JSONView = "original"
				view.Params = cloneFileQuery(view.Params)
				view.Params.Set(prefix+"json_view", "original")
			}
		}
		if d.Format == posts.FormatCSV {
			view.CSV, err = view.readCSVView(r.Context(), reader, q)
			if view.CSV.Mode == "source" && !view.source {
				view.Params = view.csvQuery("source", view.CSV.HasHeader)
			}
		}
		if err == nil && view.CSV.Mode != "sheet" {
			if view.JSONView == "tree" {
				view.JSON, err = readJSONPreview(reader, d)
			} else {
				target, err = parseFileCursor(q, prefix)
				if err == nil {
					view.filePage, err = readFilePage(reader, d, target)
				}
			}
		}
	}
	switch {
	case err == nil:
		view.PreviousURL, view.NextURL = view.link(view.Previous), view.link(view.Next)
		if d.Format == posts.FormatLog {
			for i := range view.Rows {
				view.Rows[i].Text = visibleLogText(view.Rows[i].Text)
			}
		}
	case ui.ClientGone(r, err):
		view.Status = 0
	case errors.Is(err, posts.ErrConflict):
		view.Status, view.Message = http.StatusConflict, "This file changed. Reload the artifact to read its current version."
	case errors.Is(err, posts.ErrNotFound):
		view.Status = http.StatusNotFound
	case errors.Is(err, errFileCursor):
		view.Status, view.Message = http.StatusBadRequest, "This source position is outside the file. Return to the first page or enter a valid line number."
		if d.Format == posts.FormatCSV {
			view.Message = "This position is outside the file. Return to the first page."
		}
	default:
		view.Status, view.Message = h.fileStatus(r, err), "The source is temporarily unavailable. Try again."
	}
	return view
}

// currentFileView is the current file on its artifact page or, with source,
// on its source page.
func (h *Handler) currentFileView(r *http.Request, v postView, source bool) fileView {
	p := v.Post
	q := url.Values{}
	if v.Focus {
		q.Set("focus", "1")
	}
	if v.Panel != "" {
		q.Set("panel", v.Panel)
	}
	if source {
		q.Set("view", "source")
	}
	if from := v.LibraryQuery(); from != "" {
		q.Set("from", from)
	}
	reload := v.Path
	if len(q) > 0 {
		reload += "?" + q.Encode()
	}
	q.Set("file_version", strconv.Itoa(p.Version))
	view := makeFileView(v.Path, reload, q, "", p.ID, p.Version, false)
	view.source = source
	if p.Format == posts.FormatJSON && !source {
		page := cloneFileQuery(q)
		page.Del("focus")
		page.Set("view", "source")
		view.SourcePage = v.Path + "?" + page.Encode()
	}
	if version := r.URL.Query().Get("file_version"); version != "" && version != strconv.Itoa(p.Version) {
		return h.fillFileView(r, view, posts.FileDescriptor{}, nil, posts.ErrConflict, "")
	}
	if p.Format == posts.FormatImage {
		d, err := h.posts.DescribeReadableFile(r.Context(), v.User.ID, p.ID, p.Version)
		return h.fillImageView(r, view, d, err, p.AltText, p.ID, p.Version, false)
	}
	d, reader, err := h.posts.OpenReadableFile(r.Context(), v.User.ID, p.ID, p.Version)
	return h.fillFileView(r, view, d, reader, err, "")
}

func (h *Handler) historyFileView(r *http.Request, actor posts.Actor, id string, version int, path string, params url.Values, prefix string) fileView {
	reload := path
	if len(params) > 0 {
		reload += "?" + params.Encode()
	}
	view := makeFileView(path, reload+"#file-"+prefix+"line", params, prefix, id, version, true)
	d, reader, err := h.posts.OpenFileRevision(r.Context(), actor, id, version)
	return h.fillFileView(r, view, d, reader, err, prefix)
}
