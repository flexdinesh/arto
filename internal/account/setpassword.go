package account

import (
	"errors"
	"net/http"

	"github.com/flexdinesh/arto/internal/identity"
)

// ---------- set-password link ----------

// A set-password link is a one-time link an admin makes for a user (a
// forgotten password, or a password for a Google-only account). Using it
// sets the password, ends the user's other sessions and app connections and
// signs them in.

type setPasswordPage struct {
	chrome
	formErrors
	Email string
	Token string
}

func (h *Handler) linkInvalid(w http.ResponseWriter, r *http.Request) {
	h.renderMessage(w, r, http.StatusGone, "Link not valid",
		"This set-password link has already been used, has expired or was replaced by a newer one. Ask an admin for a new one.",
		"/login", "Log in")
}

// passwordLink loads the user a set-password link is for. ok is false when a
// response has been written instead.
func (h *Handler) passwordLink(w http.ResponseWriter, r *http.Request, token string) (identity.User, bool) {
	u, err := h.identity.PasswordLink(r.Context(), token)
	switch {
	case errors.Is(err, identity.ErrInviteInvalid), errors.Is(err, identity.ErrNotFound):
		h.linkInvalid(w, r)
		return identity.User{}, false
	case err != nil:
		h.fail(w, r, err)
		return identity.User{}, false
	case u.Disabled:
		h.accountDisabled(w, r)
		return identity.User{}, false
	}
	return u, true
}

func (h *Handler) setPasswordForm(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	u, ok := h.passwordLink(w, r, token)
	if !ok {
		return
	}
	h.render(w, r, http.StatusOK, "set-password", setPasswordPage{
		chrome: h.chrome("Set your password"), Email: u.Email, Token: token,
	})
}

func (h *Handler) setPassword(w http.ResponseWriter, r *http.Request) {
	token := r.PostForm.Get("token")
	u, ok := h.passwordLink(w, r, token)
	if !ok {
		return
	}
	_, err := h.identity.SetPasswordWithLink(r.Context(), token, r.PostForm.Get("password"))
	if err == nil {
		if err := h.signIn(w, r, u.ID); err != nil {
			h.fail(w, r, err)
			return
		}
		redirect(w, r, "/")
		return
	}
	switch ve, isVE := errors.AsType[*identity.ValidationError](err); {
	case isVE:
		h.render(w, r, http.StatusUnprocessableEntity, "set-password", setPasswordPage{
			chrome: h.chrome("Set your password"), Email: u.Email, Token: token,
			formErrors: validationErrors(ve, "password"),
		})
	case errors.Is(err, identity.ErrInviteInvalid), errors.Is(err, identity.ErrNotFound):
		h.linkInvalid(w, r)
	case errors.Is(err, identity.ErrDisabled):
		h.accountDisabled(w, r)
	default:
		h.fail(w, r, err)
	}
}
