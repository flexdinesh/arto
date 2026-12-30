package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/flexdinesh/arto/internal/svgimage"
)

// HTTP serves stored images at GET /media/{id}.{ext} to anyone with the URL,
// so link posts can show their images.
type HTTP struct {
	svc    *Service
	logger *slog.Logger
}

// NewHTTP returns the media handler.
func NewHTTP(svc *Service, logger *slog.Logger) *HTTP {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &HTTP{svc: svc, logger: logger}
}

// Register mounts the handler on mux.
func (h *HTTP) Register(mux *http.ServeMux) {
	mux.Handle("GET /media/{file}", h.serve(h.svc.OpenPublic, "public, max-age=31536000, immutable"))
}

// RegisterLocal serves images belonging to the installation owner in its
// team.
func (h *HTTP) RegisterLocal(mux *http.ServeMux, o Owner) {
	open := func(ctx context.Context, id string) (Image, io.ReadSeekCloser, error) {
		return h.svc.Open(ctx, o, id)
	}
	mux.Handle("GET /media/{file}", h.serve(open, "private, no-store"))
}

var idRe = regexp.MustCompile(`^[0-9a-f]{24}$`)

// opener returns an image's metadata and content; the caller closes it.
type opener func(context.Context, string) (Image, io.ReadSeekCloser, error)

func (h *HTTP) serve(open opener, cache string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.serveImage(w, r, open, cache)
	}
}

func (h *HTTP) serveImage(w http.ResponseWriter, r *http.Request, open opener, cache string) {
	id, ext, ok := strings.Cut(r.PathValue("file"), ".")
	if !ok || !idRe.MatchString(id) || extTypes[ext] == "" {
		http.NotFound(w, r)
		return
	}
	img, content, err := open(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "serve media", "id", id, "err", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	defer content.Close()
	if img.Ext != ext {
		http.NotFound(w, r)
		return
	}
	hdr := w.Header()
	hdr.Set("Content-Type", img.ContentType)
	etag := img.ID
	var body io.ReadSeeker = content
	if img.Ext == "svg" && r.URL.Query().Get("motion") == "reduce" {
		data, err := io.ReadAll(io.LimitReader(content, h.svc.maxBytes+1))
		if err != nil {
			h.logger.ErrorContext(r.Context(), "read SVG", "id", id, "err", err)
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		parsed, err := svgimage.Parse(data)
		if err != nil {
			h.logger.ErrorContext(r.Context(), "render static SVG", "id", id, "err", err)
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		body = bytes.NewReader(parsed.Static)
		etag += "-static-v1"
	}
	hdr.Set("ETag", `"`+etag+`"`)
	hdr.Set("Cache-Control", cache)
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	// ServeContent handles If-None-Match (304), HEAD and Range.
	http.ServeContent(w, r, "", img.CreatedAt, body)
}
