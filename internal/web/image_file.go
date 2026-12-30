package web

import (
	"io"
	"net/http"
	"strconv"

	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

type imageView struct {
	Descriptor                               posts.FileDescriptor
	Alt, PreviewURL, DetailURL, AnimationURL string
	OriginalURL                              string
}

func newImageView(d posts.FileDescriptor, alt, id string, version int, history bool) imageView {
	path := storedImagePath(id, version, history)
	view := imageView{
		Descriptor: d, Alt: alt, OriginalURL: storedFilePath(id, version, history) + "/original",
		PreviewURL: path + "/preview", DetailURL: path + "/detail",
	}
	if d.Image != nil && d.Image.Animated {
		view.AnimationURL = path + "/animation"
	}
	return view
}

func storedImagePath(id string, version int, history bool) string {
	path := "/_/images/" + id + "/"
	if history {
		path += "revisions/"
	}
	return path + strconv.Itoa(version)
}

func (h *Handler) fillImageView(r *http.Request, view fileView, d posts.FileDescriptor, err error, alt, id string, version int, history bool) fileView {
	if err == nil && (d.Format != posts.FormatImage || d.Image == nil) {
		err = posts.ErrNotFound
	}
	if err != nil {
		view = h.fillFileView(r, view, d, nil, err, "")
		if view.Status == http.StatusServiceUnavailable {
			view.Message = "The image is temporarily unavailable. Try again."
		}
		return view
	}
	image := newImageView(d, alt, id, version, history)
	view.Descriptor, view.Image = d, &image
	return view
}

func (h *Handler) storedImage(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Cache-Control", privateCache)
	hd.Set("Content-Security-Policy", fileCSP)
	hd.Set("Cross-Origin-Resource-Policy", "same-origin")
	variant := r.PathValue("variant")
	switch variant {
	case "preview", "thumbnail", "detail", "animation":
	default:
		fragmentError(w, http.StatusNotFound)
		return
	}
	access, err := h.storedFileAccess(r)
	var mime string
	var size int64
	var reader io.ReadSeekCloser
	if err == nil {
		ctx := r.Context()
		if access.history {
			mime, size, reader, err = h.posts.OpenImageRevision(ctx, access.actor, access.id, access.version, variant)
		} else {
			mime, size, reader, err = h.posts.OpenReadableImage(ctx, access.userID, access.id, access.version, variant)
		}
	}
	if err != nil {
		if !ui.ClientGone(r, err) {
			fragmentError(w, h.fileStatus(r, err))
		}
		return
	}
	defer reader.Close()
	// Only the canonical image variants are eligible for inline rendering.
	switch mime {
	case "image/png", "image/jpeg", "image/webp", "image/gif", "image/svg+xml":
	default:
		fragmentError(w, http.StatusServiceUnavailable)
		return
	}
	hd.Set("Content-Type", mime)
	hd.Set("Content-Length", strconv.FormatInt(size, 10))
	if r.Method != http.MethodHead {
		if _, err := io.CopyN(w, reader, size); err != nil && !ui.ClientGone(r, err) {
			h.logger.WarnContext(r.Context(), "stream image preview", "variant", variant, "err", err)
		}
	}
}
