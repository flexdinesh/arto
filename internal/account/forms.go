package account

import (
	"net/http"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/ui"
)

// fieldLabels names identity's validation fields in messages.
var fieldLabels = map[string]string{
	"email":              "Email",
	"display_name":       "Display name",
	"handle":             "Handle",
	"password":           "Password",
	"current_password":   "Current password",
	"new_password":       "New password",
	"name":               "Team name",
	"slug":               "Address",
	"default_visibility": "Team default",
	"role":               "Role",
}

// formErrors holds inline field errors (by form field name) and a form-level
// alert.
type formErrors struct {
	Fields map[string]string
	Alert  string
}

// response is the refusal of form on the settings page at path, with the
// submitted values to keep (never a password).
func (e formErrors) response(path, form string, values map[string]string) ui.FormResponse {
	return ui.FormResponse{Path: path, Form: form, Alert: e.Alert, Errors: e.Fields, Values: values}
}

// refused answers a refused form with its page, the errors and the values.
func (h *Handler) refused(w http.ResponseWriter, r *http.Request, status int, title string, form ui.FormResponse) {
	h.renderResponse(w, r, status, title, &form)
}

func fieldError(field, msg string) formErrors {
	return formErrors{Fields: map[string]string{field: msg}}
}

// validationErrors converts a *identity.ValidationError into an inline error
// on one of fields; a field the form does not show becomes the alert.
func validationErrors(ve *identity.ValidationError, fields ...string) formErrors {
	label, ok := fieldLabels[ve.Field]
	if !ok {
		label = ve.Field
	}
	msg := label + " " + ve.Message + "."
	for _, f := range fields {
		if f == ve.Field {
			return fieldError(f, msg)
		}
	}
	return formErrors{Alert: msg}
}
