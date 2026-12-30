package web

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

const fileCSP = "default-src 'none'; sandbox; frame-ancestors 'none'"

func storedFilePath(id string, version int, history bool) string {
	prefix := "/_/files/" + id + "/"
	if history {
		prefix += "revisions/"
	}
	return prefix + strconv.Itoa(version)
}

func (h *Handler) registerStoredFiles(mux *http.ServeMux) {
	for _, path := range []string{"/_/files/{id}/{version}", "/_/files/{id}/revisions/{revision}"} {
		mux.Handle("GET "+path+"/original", secure(h.storedFile(false)))
		mux.Handle("GET "+path+"/page", secure(h.storedFile(true)))
		mux.Handle("GET "+path+"/levels", secure(http.HandlerFunc(h.storedLogLevels)))
	}
	mux.Handle("GET /_/images/{id}/{version}/{variant}", secure(http.HandlerFunc(h.storedImage)))
	mux.Handle("GET /_/images/{id}/revisions/{revision}/{variant}", secure(http.HandlerFunc(h.storedImage)))
}

type fileAccess struct {
	id, userID string
	version    int
	history    bool
	actor      posts.Actor
}

func (h *Handler) storedFileAccess(r *http.Request) (fileAccess, error) {
	id := r.PathValue("id")
	u, signedIn := authn.User(r.Context())
	revision := r.PathValue("revision")
	history := revision != ""
	var actor posts.Actor
	if history {
		if !signedIn || !validID(id) {
			return fileAccess{}, posts.ErrNotFound
		}
		var err error
		_, actor, err = h.authored(r.Context(), u.ID, id)
		if err != nil {
			return fileAccess{}, err
		}
	} else {
		rd, _, err := h.readablePost(r, id)
		if err != nil {
			return fileAccess{}, err
		}
		if !rd.Post.Format.IsReadableFile() {
			return fileAccess{}, posts.ErrNotFound
		}
	}
	raw := r.PathValue("version")
	if history {
		raw = revision
	}
	version, err := strconv.Atoi(raw)
	if err != nil || version < 1 || strconv.Itoa(version) != raw {
		return fileAccess{}, posts.ErrNotFound
	}
	return fileAccess{id: id, userID: u.ID, version: version, history: history, actor: actor}, nil
}

func (h *Handler) openStoredFile(r *http.Request) (posts.FileDescriptor, io.ReadSeekCloser, error) {
	a, err := h.storedFileAccess(r)
	if err != nil {
		return posts.FileDescriptor{}, nil, err
	}
	if a.history {
		return h.posts.OpenFileRevision(r.Context(), a.actor, a.id, a.version)
	}
	return h.posts.OpenReadableFile(r.Context(), a.userID, a.id, a.version)
}

func (h *Handler) storedFile(page bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", privateCache)
		hd.Set("Content-Security-Policy", fileCSP)
		d, reader, err := h.openStoredFile(r)
		if err != nil {
			if !ui.ClientGone(r, err) {
				fragmentError(w, h.fileStatus(r, err))
			}
			return
		}
		defer reader.Close()
		if !d.Format.IsReadableFile() || (d.Format == posts.FormatImage && page) {
			fragmentError(w, http.StatusNotFound)
			return
		}
		if page {
			err := serveFilePage(w, r, d, reader)
			if err == nil {
				return
			}
			if !ui.ClientGone(r, err) {
				fragmentError(w, h.fileStatus(r, err))
			}
			return
		}
		serveFileOriginal(w, r, d, reader)
	}
}

func (h *Handler) fileStatus(r *http.Request, err error) int {
	switch {
	case errors.Is(err, posts.ErrConflict):
		return http.StatusConflict
	case errors.Is(err, errFileCursor):
		return http.StatusBadRequest
	case errors.Is(err, posts.ErrFileMissing), errors.Is(err, posts.ErrFileStorage):
		return http.StatusServiceUnavailable
	default:
		return h.statusOf(r, err)
	}
}

// File descriptors have already passed audience and version checks. Keep
// response headers protected even when ServeContent rejects a range.
func serveFileOriginal(w http.ResponseWriter, r *http.Request, d posts.FileDescriptor, reader io.ReadSeeker) {
	hd := w.Header()
	hd.Set("Accept-Ranges", "bytes")
	ranges := r.Header.Values("Range")
	invalid := len(ranges) > 1
	if len(ranges) == 1 {
		raw, _ := strings.CutPrefix(ranges[0], "bytes=")
		suffix, isSuffix := strings.CutPrefix(strings.TrimSpace(raw), "-")
		n, err := strconv.ParseInt(suffix, 10, 64)
		emptySuffix := isSuffix && err == nil && n == 0
		invalid = strings.Contains(ranges[0], ",") || d.SizeBytes == 0 || emptySuffix
	}
	if invalid {
		hd.Set("Content-Range", "bytes */"+strconv.FormatInt(d.SizeBytes, 10))
		fragmentError(w, http.StatusRequestedRangeNotSatisfiable)
		return
	}
	contentType := "text/plain; charset=utf-8"
	switch d.Format {
	case posts.FormatJSON:
		contentType = "application/json"
	case posts.FormatCSV:
		contentType = "text/csv; charset=utf-8"
	case posts.FormatImage:
		contentType = "application/octet-stream"
	}
	hd.Set("Content-Type", contentType)
	hd.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.Name}))
	version := r.PathValue("version")
	if rev := r.PathValue("revision"); rev != "" {
		version = rev
	}
	hd.Set("ETag", `"`+version+"-"+d.SHA256+`"`)
	http.ServeContent(fileResponse{w, d.SizeBytes}, r, d.Name, time.Time{}, reader)
}

type fileResponse struct {
	http.ResponseWriter
	size int64
}

func (w fileResponse) WriteHeader(status int) {
	hd := w.Header()
	hd.Set("Cache-Control", privateCache)
	if status >= 400 {
		hd.Del("Content-Disposition")
	}
	if status == http.StatusRequestedRangeNotSatisfiable {
		hd.Set("Content-Range", "bytes */"+strconv.FormatInt(w.size, 10))
	}
	w.ResponseWriter.WriteHeader(status)
}
