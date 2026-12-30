package account

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
)

func (h *Handler) registerPersonas(mux *http.ServeMux) {
	handle := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, h.wrap(fn, maxFormBytes)) }
	handle("GET /settings/personas", h.personas)
	mux.Handle("POST /settings/personas", h.wrap(h.createPersona, maxPersonaFormBytes))
	handle("GET /settings/personas/{handle}", h.editPersona)
	mux.Handle("POST /settings/personas/{handle}", h.wrap(h.updatePersona, maxPersonaFormBytes))
	handle("POST /settings/personas/{handle}/archive", h.archivePersona(true))
	handle("POST /settings/personas/{handle}/unarchive", h.archivePersona(false))
	handle("POST /settings/personas/{handle}/delete", h.deletePersona)
	for _, action := range []string{"archive", "unarchive", "delete"} {
		handle("GET /settings/personas/{handle}/"+action, methodNotAllowed("POST"))
	}
}

const (
	msgHandleTaken   = "You already have a persona with this handle."
	msgPersonaPosts  = "This persona has artifacts; archive it instead."
	msgConfirmDelete = "Tick the box to confirm."
)

// personaLabels names posts' persona validation fields in messages.
var personaLabels = map[string]string{"handle": "Handle", "name": "Name", "brief": "Brief"}

// personaErrors converts a *posts.ValidationError into an inline error on
// the handle, name or brief field, or a form-level alert otherwise.
func personaErrors(ve *posts.ValidationError) formErrors {
	label, ok := personaLabels[ve.Field]
	if !ok {
		return formErrors{Alert: "The persona couldn’t be saved: " + ve.Error() + "."}
	}
	msg := ve.Message
	if msg == "required" {
		msg = "is required"
	}
	return fieldError(ve.Field, label+" "+msg+".")
}

// personaPath is the edit page of the persona with handle.
func personaPath(handle string) string { return "/settings/personas/" + url.PathEscape(handle) }

func personaForm(r *http.Request) posts.PersonaInput {
	return posts.PersonaInput{
		Handle: r.PostForm.Get("handle"),
		Name:   r.PostForm.Get("name"),
		Brief:  r.PostForm.Get("brief"),
	}
}

// signedIn returns the request's user, or redirects to login.
func signedIn(w http.ResponseWriter, r *http.Request) (identity.User, bool) {
	u, ok := authn.User(r.Context())
	if !ok {
		authn.LoginRedirect(w, r)
	}
	return u, ok
}

// --- list and create

func (h *Handler) personas(w http.ResponseWriter, r *http.Request) {
	if _, ok := signedIn(w, r); !ok {
		return
	}
	h.renderReact(w, r, "Personas")
}

func (h *Handler) createPersona(w http.ResponseWriter, r *http.Request) {
	u, ok := signedIn(w, r)
	if !ok {
		return
	}
	in := personaForm(r)
	_, err := h.posts.CreatePersona(r.Context(), u.ID, in)
	if err == nil {
		redirect(w, r, "/settings/personas?notice=persona-created")
		return
	}
	errs, ok := personaRefusal(err)
	if !ok {
		h.fail(w, r, err)
		return
	}
	h.refused(w, r, http.StatusUnprocessableEntity, "Personas", errs.response("/settings/personas", "persona", personaValues(in)))
}

// personaRefusal is a refused create or edit as form errors; ok is false for
// any other error.
func personaRefusal(err error) (errs formErrors, ok bool) {
	switch ve, isVE := errors.AsType[*posts.ValidationError](err); {
	case isVE:
		return personaErrors(ve), true
	case errors.Is(err, posts.ErrConflict):
		return fieldError("handle", msgHandleTaken), true
	}
	return formErrors{}, false
}

func personaValues(in posts.PersonaInput) map[string]string {
	return map[string]string{"handle": in.Handle, "name": in.Name, "brief": in.Brief}
}

// --- edit, archive, delete

// persona loads the signed-in user's persona named by the path. ok is false
// when a response has been written instead.
func (h *Handler) persona(w http.ResponseWriter, r *http.Request) (identity.User, posts.Persona, bool) {
	u, ok := signedIn(w, r)
	if !ok {
		return identity.User{}, posts.Persona{}, false
	}
	p, err := h.posts.Persona(r.Context(), u.ID, r.PathValue("handle"))
	switch {
	case errors.Is(err, posts.ErrNotFound):
		h.renderError(w, r, http.StatusNotFound)
		return identity.User{}, posts.Persona{}, false
	case err != nil:
		h.fail(w, r, err)
		return identity.User{}, posts.Persona{}, false
	}
	return u, p, true
}

func (h *Handler) editPersona(w http.ResponseWriter, r *http.Request) {
	if _, p, ok := h.persona(w, r); ok {
		h.renderReact(w, r, p.Name+" · Personas")
	}
}

func (h *Handler) updatePersona(w http.ResponseWriter, r *http.Request) {
	u, cur, ok := h.persona(w, r)
	if !ok {
		return
	}
	in := personaForm(r)
	p, err := h.posts.UpdatePersona(r.Context(), u.ID, cur.Handle, in)
	if err == nil {
		redirect(w, r, personaPath(p.Handle)+"?notice=persona-saved")
		return
	}
	if errors.Is(err, posts.ErrNotFound) {
		// Deleted or renamed since it was loaded.
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	errs, ok := personaRefusal(err)
	if !ok {
		h.fail(w, r, err)
		return
	}
	h.refused(w, r, http.StatusUnprocessableEntity, cur.Name+" · Personas", errs.response(personaPath(cur.Handle), "persona", personaValues(in)))
}

func (h *Handler) archivePersona(archived bool) http.HandlerFunc {
	code := "persona-unarchived"
	if archived {
		code = "persona-archived"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		u, cur, ok := h.persona(w, r)
		if !ok {
			return
		}
		_, err := h.posts.SetPersonaArchived(r.Context(), u.ID, cur.Handle, archived)
		switch {
		case err == nil:
			redirect(w, r, personaPath(cur.Handle)+"?notice="+code)
		case errors.Is(err, posts.ErrNotFound):
			h.renderError(w, r, http.StatusNotFound)
		default:
			h.fail(w, r, err)
		}
	}
}

func (h *Handler) deletePersona(w http.ResponseWriter, r *http.Request) {
	u, cur, ok := h.persona(w, r)
	if !ok {
		return
	}
	if r.PostForm.Get("confirm") != "yes" {
		h.refused(w, r, http.StatusUnprocessableEntity, cur.Name+" · Personas",
			fieldError("confirm", msgConfirmDelete).response(personaPath(cur.Handle), "delete", nil))
		return
	}
	err := h.posts.DeletePersona(r.Context(), u.ID, cur.Handle)
	switch {
	case err == nil:
		redirect(w, r, "/settings/personas?notice=persona-deleted")
	case errors.Is(err, posts.ErrConflict):
		// It gained posts since the page was loaded.
		h.refused(w, r, http.StatusConflict, cur.Name+" · Personas",
			formErrors{Alert: msgPersonaPosts}.response(personaPath(cur.Handle), "delete", nil))
	case errors.Is(err, posts.ErrNotFound):
		h.renderError(w, r, http.StatusNotFound)
	default:
		h.fail(w, r, err)
	}
}
