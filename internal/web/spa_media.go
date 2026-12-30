package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/posts"
)

// mediaUses is how many artifacts the viewer lists before "and N more".
const mediaUses = 8

type spaMediaImage struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Alt       string    `json:"alt"`
	Path      string    `json:"path"`
	Ext       string    `json:"ext"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	CreatedAt time.Time `json:"createdAt"`
}

type spaMedia struct {
	Items  []spaMediaImage `json:"items"`
	Total  int             `json:"total"`
	Offset int             `json:"offset"`
	Limit  int             `json:"limit"`
}

type spaMediaUse struct {
	Title  string `json:"title"`
	Path   string `json:"path"`
	Format string `json:"format"`
}

type spaMediaView struct {
	Image    spaMediaImage `json:"image"`
	Size     int64         `json:"size"`
	Position int           `json:"position"`
	Total    int           `json:"total"`
	Offset   int           `json:"offset"`
	Newer    string        `json:"newer"`
	Older    string        `json:"older"`
	Uses     []spaMediaUse `json:"uses"`
	UseTotal int           `json:"useTotal"`
}

func mediaImage(img media.Image) spaMediaImage {
	return spaMediaImage{
		ID: img.ID, Title: img.Title(), Alt: img.Alt, Path: img.Path(), Ext: img.Ext,
		Width: img.Width, Height: img.Height, CreatedAt: img.CreatedAt,
	}
}

func (h *Handler) spaMedia(w http.ResponseWriter, r *http.Request, a posts.Actor) {
	offset := parseOffset(r.URL.Query().Get("offset"))
	images, total, err := h.media.List(r.Context(), mediaOwner(a), offset, mediaPageSize)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	page := spaMedia{Items: make([]spaMediaImage, 0, len(images)), Total: total, Offset: offset, Limit: mediaPageSize}
	for _, img := range images {
		page.Items = append(page.Items, mediaImage(img))
	}
	_ = json.NewEncoder(w).Encode(page)
}

func (h *Handler) spaMediaView(w http.ResponseWriter, r *http.Request, a posts.Actor) {
	id := r.PathValue("id")
	if !validID(id) {
		spaReject(w, http.StatusNotFound)
		return
	}
	img, err := h.media.Entry(r.Context(), mediaOwner(a), id)
	if errors.Is(err, media.ErrNotFound) {
		spaReject(w, http.StatusNotFound)
		return
	}
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	uses, err := h.posts.UsingMedia(r.Context(), a, img.Path(), mediaUses)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	view := spaMediaView{
		Image: mediaImage(img.Image), Size: img.Size, Position: img.Position, Total: img.Total,
		Offset: (img.Position - 1) / mediaPageSize * mediaPageSize, Newer: img.Newer, Older: img.Older,
		Uses: make([]spaMediaUse, 0, len(uses.Posts)), UseTotal: uses.Total,
	}
	for _, p := range uses.Posts {
		view.Uses = append(view.Uses, spaMediaUse{Title: label(p), Path: postURL(p), Format: formatName(p.Format)})
	}
	_ = json.NewEncoder(w).Encode(view)
}
