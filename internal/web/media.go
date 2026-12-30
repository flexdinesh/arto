package web

import (
	"errors"
	"net/http"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
)

// deleteMedia is idempotent like deletePost.
func (h *Handler) deleteMedia(w http.ResponseWriter, r *http.Request, a posts.Actor, m identity.Membership) {
	id := r.PathValue("id")
	if !validID(id) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	// The notice names the image; Delete reports a missing one.
	img, err := h.media.Get(r.Context(), mediaOwner(a), id)
	if err == nil {
		err = h.media.Delete(r.Context(), mediaOwner(a), id)
	}
	if errors.Is(err, media.ErrNotFound) {
		h.setFlash(w, flash{Code: noticeMediaGone, ID: id})
		redirect(w, r, h.homePath(&m)+"media")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.setFlash(w, flash{Code: noticeMediaDelete, ID: id, Title: img.Title()})
	redirect(w, r, h.homePath(&m)+"media")
}

func (h *Handler) mediaList(w http.ResponseWriter, r *http.Request, a posts.Actor, m identity.Membership) {
	b := h.documentBase("Media", "")
	b.Flash = h.takeFlash(w, r)
	h.renderReact(w, r, b)
}

// plainMediaView serves /media/{id}/view like the other plain pages.
func (h *Handler) plainMediaView(w http.ResponseWriter, r *http.Request, userID string) {
	id := r.PathValue("id")
	if !validID(id) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	h.plainPage("media/"+id+"/view", h.mediaView)(w, r, userID)
}

// mediaView is one image at full size with its details.
func (h *Handler) mediaView(w http.ResponseWriter, r *http.Request, a posts.Actor, m identity.Membership) {
	id := r.PathValue("id")
	if !validID(id) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	img, err := h.media.Entry(r.Context(), mediaOwner(a), id)
	if errors.Is(err, media.ErrNotFound) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	b := h.documentBase(img.Title(), "")
	b.Flash = h.takeFlash(w, r)
	h.renderReact(w, r, b)
}

// mediaOwner is the actor's media library.
func mediaOwner(a posts.Actor) media.Owner { return media.Owner{TeamID: a.TeamID, UserID: a.UserID} }
