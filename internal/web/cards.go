package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/markdown"
	"github.com/flexdinesh/arto/internal/ogimage"
	"github.com/flexdinesh/arto/internal/posts"
)

// siteCardCache lets shared caches keep the site card: it names only the
// site, never a post.
const siteCardCache = "public, max-age=3600"

// A post's card is privateCache (no-store) and carries no validator (no
// ETag or Last-Modified), so every GET, HEAD or conditional request reaches
// posts.GetPublic before any image: a post made private, unpublished or
// whose owner is disabled loses its card at once. Copies fetched earlier
// stay where they were stored: in unfurlers' own caches, and in shared
// caches for the old one-hour max-age of responses sent before this policy.

// preview is the site as link previews describe it.
func (h *Handler) preview() linkpreview.Site {
	return linkpreview.Site{Name: h.site.Name, Description: h.site.Description, BaseURL: h.site.BaseURL}
}

// registerCards mounts the link preview card images. Each request checks
// again that its post is published with visibility link; anything else is a plain 404.
func (h *Handler) registerCards(mux *http.ServeMux) {
	mux.Handle("GET "+linkpreview.SiteCardPath, secure(http.HandlerFunc(h.siteCard)))
	mux.Handle("GET /og/p/{file}", secure(http.HandlerFunc(h.postCard)))
}

const thumbPrefix = "/_/thumbs/"

// nativeThumbPath is empty when the format has no picture of its own. It needs
// only metadata: a diagram that did not compile answers 404 and the library
// draws its stand-in.
func (h *Handler) nativeThumbPath(p posts.Post) string {
	switch {
	case p.Format == posts.FormatImage && p.File != nil:
		return storedImagePath(p.ID, p.Version, false) + "/thumbnail"
	case p.IsMermaid():
		return fmt.Sprintf("%s%s.svg?v=%d-%d", thumbPrefix, p.ID, p.Version, markdown.Version)
	}
	return ""
}

func mermaidThumbnail(p posts.Post) string {
	// Use the stored diagram without the surrounding reader markup. Each
	// image has its own document, so diagrams can reuse marker IDs.
	start, end := strings.Index(p.BodyHTML, "<svg "), strings.LastIndex(p.BodyHTML, "</svg>")
	if start < 0 || end < start {
		return ""
	}
	return p.BodyHTML[start : end+len("</svg>")]
}

// thumb checks current readership, including for drafts, before serving
// either a native thumbnail or a generated card.
func (h *Handler) thumb(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", privateCache)
	id, kind, _ := strings.Cut(r.PathValue("file"), ".")
	u, signedIn := authn.User(r.Context())
	if !signedIn || !validID(id) || (kind != "png" && kind != "svg") {
		cardNotFound(w)
		return
	}
	p, err := h.posts.GetReadable(r.Context(), u.ID, id)
	if err != nil {
		h.cardFail(w, r, err)
		return
	}
	switch kind {
	case "svg":
		if p.IsMermaid() {
			if svg := mermaidThumbnail(p); svg != "" {
				w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
				writeCard(w, r, "image/svg+xml", []byte(svg))
				return
			}
		}
	case "png":
		h.serveCard(w, r, linkpreview.PostCard(h.preview(), p, p.AuthorName))
		return
	}
	cardNotFound(w)
}

func (h *Handler) postCard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", privateCache)
	id, ok := linkpreview.CardName(r.PathValue("file"))
	if !ok || !validID(id) {
		cardNotFound(w)
		return
	}
	p, err := h.posts.GetPublic(r.Context(), id)
	if err != nil {
		h.cardFail(w, r, err)
		return
	}
	h.serveCard(w, r, linkpreview.PostCard(h.preview(), p, p.AuthorName))
}

// siteCard names only the site, so it is rendered once.
func (h *Handler) siteCard(w http.ResponseWriter, r *http.Request) {
	png, err := h.siteCardPNG()
	if err != nil {
		h.cardFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", siteCardCache)
	writeCard(w, r, "image/png", png)
}

func (h *Handler) serveCard(w http.ResponseWriter, r *http.Request, c ogimage.Card) {
	png, err := h.cards.render(c)
	if err != nil {
		h.cardFail(w, r, err)
		return
	}
	writeCard(w, r, "image/png", png)
}

func writeCard(w http.ResponseWriter, r *http.Request, contentType string, data []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func cardNotFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", privateCache)
	http.Error(w, "not found", http.StatusNotFound)
}

// cardFail answers a missing, private or hidden post with a
// plain 404 (an image request cannot follow a login redirect) and anything
// else with a logged 500.
func (h *Handler) cardFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, posts.ErrNotFound) {
		cardNotFound(w)
		return
	}
	h.logger.ErrorContext(r.Context(), "render card", "path", r.URL.Path, "err", err)
	w.Header().Set("Cache-Control", privateCache)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

// cardRenderer collapses concurrent requests for the same card into one
// render; nothing is kept once they are answered.
type cardRenderer struct {
	mu       sync.Mutex
	inflight map[ogimage.Card]*cardCall
}

type cardCall struct {
	done chan struct{}
	png  []byte
	err  error
}

func (c *cardRenderer) render(card ogimage.Card) ([]byte, error) {
	c.mu.Lock()
	if call, ok := c.inflight[card]; ok {
		c.mu.Unlock()
		<-call.done
		return call.png, call.err
	}
	if c.inflight == nil {
		c.inflight = map[ogimage.Card]*cardCall{}
	}
	call := &cardCall{done: make(chan struct{})}
	c.inflight[card] = call
	c.mu.Unlock()

	call.png, call.err = ogimage.Render(card)
	close(call.done)
	c.mu.Lock()
	delete(c.inflight, card)
	c.mu.Unlock()
	return call.png, call.err
}
