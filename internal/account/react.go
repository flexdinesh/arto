package account

import (
	"encoding/json"
	"net/http"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/ui"
)

// renderReact serves an admitted settings page.
func (h *Handler) renderReact(w http.ResponseWriter, r *http.Request, title string) {
	h.renderResponse(w, r, http.StatusOK, title, nil)
}

// renderResponse is renderReact answering a form post: a refused form or a
// one-time link.
func (h *Handler) renderResponse(w http.ResponseWriter, r *http.Request, status int, title string, form *ui.FormResponse) {
	entry, err := ui.ReactEntry()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.render(w, r, status, "react", struct {
		Site  ui.Site
		Local bool
		Title string
		Entry ui.ReactAssets
		Form  *ui.FormResponse
	}{h.site, h.local, title + " · " + h.site.Name, entry, form})
}

func (h *Handler) spaGet(mux *http.ServeMux, path string, read func(http.ResponseWriter, *http.Request, identity.User)) {
	mux.Handle("GET "+path, h.wrap(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if !authn.SameOrigin(r) {
			spaReject(w, http.StatusForbidden)
			return
		}
		u, ok := authn.User(r.Context())
		if !ok {
			spaReject(w, http.StatusUnauthorized)
			return
		}
		if h.operatorOnly(r, u) {
			spaReject(w, http.StatusNotFound)
			return
		}
		read(w, r, u)
	}, maxFormBytes))
}

func (h *Handler) operatorOnly(r *http.Request, u identity.User) bool {
	if h.local || !u.IsAdmin() {
		return false
	}
	_, member := authn.Team(r.Context())
	return !member
}

func spaReject(w http.ResponseWriter, status int) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{http.StatusText(status)})
}
