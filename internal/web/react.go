package web

import (
	"net/http"

	"github.com/flexdinesh/arto/internal/ui"
)

func (h *Handler) renderReact(w http.ResponseWriter, r *http.Request, b base) {
	h.renderReactStatus(w, r, b, http.StatusOK)
}

func (h *Handler) renderReactStatus(w http.ResponseWriter, r *http.Request, b base, status int) {
	entry, err := ui.ReactEntry()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.render(w, r, status, "react", struct {
		base
		Entry ui.ReactAssets
	}{b, entry})
}
