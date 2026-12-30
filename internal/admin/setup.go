package admin

import (
	"errors"
	"net/http"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
)

const msgEmailTaken = "An account with this email already exists."

// fieldLabels names identity's validation fields in messages.
var fieldLabels = map[string]string{
	"email":        "Email",
	"display_name": "Display name",
	"password":     "Password",
	"team_name":    "Team name",
	"team_slug":    "Team slug",
}

// formErrors holds inline field errors (by form field name) and a form-level
// alert.
type formErrors struct {
	Fields map[string]string
	Alert  string
}

func fieldError(field, msg string) formErrors {
	return formErrors{Fields: map[string]string{field: msg}}
}

// validationErrors converts a *identity.ValidationError into an inline error
// on one of fields; a field the form does not show becomes the alert.
func validationErrors(ve *identity.ValidationError, fields ...string) formErrors {
	label, ok := fieldLabels[ve.Field]
	if !ok {
		label = capitalize(ve.Field)
	}
	msg := label + " " + ve.Message + "."
	for _, f := range fields {
		if f == ve.Field {
			return fieldError(f, msg)
		}
	}
	return formErrors{Alert: msg}
}

// signIn starts a session for userID and sets its cookie, ending the
// session the request arrived with (if any) first.
func (h *Handler) signIn(w http.ResponseWriter, r *http.Request, userID string) error {
	ctx := r.Context()
	if old := authn.SessionToken(ctx); old != "" {
		if err := h.identity.EndSession(ctx, old); err != nil {
			return err
		}
	}
	s, err := h.identity.StartSession(ctx, userID, r.UserAgent())
	if err != nil {
		return err
	}
	h.auth.SetSession(w, s)
	return nil
}

// ---------- first-run setup ----------

type setupPage struct {
	chrome
	formErrors
	Email       string
	DisplayName string
	TeamName    string
	TeamSlug    string
	// Token is the setup token from the setup URL logged at startup,
	// carried in a hidden field.
	Token string
}

// setupOpen reports whether /setup may be used with token: no account
// exists yet and token is the current, unexpired setup token. Anything else
// is a 404.
func (h *Handler) setupOpen(w http.ResponseWriter, r *http.Request, token string) bool {
	need, err := h.identity.NeedsSetup(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return false
	}
	valid := false
	if need {
		if valid, err = h.identity.SetupTokenValid(r.Context(), token); err != nil {
			h.fail(w, r, err)
			return false
		}
	}
	if !valid {
		h.renderNotFound(w, r)
		return false
	}
	return true
}

func (h *Handler) setupTitle() string { return "Set up " + h.site.Name }

func (h *Handler) setupForm(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if !h.setupOpen(w, r, token) {
		return
	}
	h.render(w, r, http.StatusOK, "setup", setupPage{chrome: h.chrome(h.setupTitle()), Token: token})
}

// setup creates the first admin (with a default persona, through
// onboarding) and the installation team they administer, signs them in and
// opens the admin overview.
func (h *Handler) setup(w http.ResponseWriter, r *http.Request) {
	in := identity.SetupInput{
		Email:       r.PostForm.Get("email"),
		DisplayName: r.PostForm.Get("display_name"),
		Password:    r.PostForm.Get("password"),
		SetupToken:  r.PostForm.Get("token"),
		TeamName:    r.PostForm.Get("team_name"),
		TeamSlug:    r.PostForm.Get("team_slug"),
	}
	if !h.setupOpen(w, r, in.SetupToken) {
		return
	}
	u, err := h.onboard.Setup(r.Context(), in)
	if err == nil {
		if err := h.signIn(w, r, u.ID); err != nil {
			h.fail(w, r, err)
			return
		}
		h.setFlash(w, flash{Code: noticeSetupDone})
		redirect(w, r, "/admin")
		return
	}
	page := setupPage{chrome: h.chrome(h.setupTitle()), Email: in.Email, DisplayName: in.DisplayName,
		TeamName: in.TeamName, TeamSlug: in.TeamSlug, Token: in.SetupToken}
	switch ve, isVE := errors.AsType[*identity.ValidationError](err); {
	case isVE:
		page.formErrors = validationErrors(ve, "email", "display_name", "password", "team_name", "team_slug")
		h.render(w, r, http.StatusUnprocessableEntity, "setup", page)
	case errors.Is(err, identity.ErrEmailTaken):
		page.formErrors = fieldError("email", msgEmailTaken)
		h.render(w, r, http.StatusUnprocessableEntity, "setup", page)
	case errors.Is(err, identity.ErrSetupToken), errors.Is(err, identity.ErrSetupDone):
		h.renderNotFound(w, r)
	default:
		h.fail(w, r, err)
	}
}
