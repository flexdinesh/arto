package admin

import (
	"net/http"

	"github.com/flexdinesh/arto/internal/identity"
)

// ---------- settings ----------

// updateSettings saves the toggle: an unchecked box is absent from the
// form, so it turns its setting off.
func (h *Handler) updateSettings(w http.ResponseWriter, r *http.Request) {
	v := identity.Settings{PasswordSignup: r.PostForm.Get("password_signup") == "on"}
	if h.identityError(w, r, h.identity.UpdateSettings(r.Context(), actor(r).ID, v)) {
		return
	}
	h.setFlash(w, flash{Code: noticeSettings})
	redirect(w, r, "/admin/settings")
}
