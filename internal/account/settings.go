package account

import (
	"errors"
	"net/http"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

// notices maps the fixed ?notice= codes to their text; anything else is ignored.
var notices = map[string]string{
	"profile-saved":               "Profile saved.",
	"posts-saved":                 "Artifact settings saved.",
	"password-changed":            "Password changed. Other signed-in sessions and connected apps were logged out.",
	"persona-created":             "Persona created.",
	"persona-saved":               "Persona saved.",
	"persona-archived":            "Persona archived. Agents can no longer write as it; its artifacts stay.",
	"persona-unarchived":          "Persona unarchived.",
	"persona-deleted":             "Persona deleted.",
	"connection-revoked":          "Connection revoked. The app must be approved again to reconnect.",
	"push-on":                     "Notifications are on for this device.",
	"push-off":                    "Notifications are off for this device.",
	"device-removed":              "Device removed. It no longer gets notifications.",
	"team-saved":                  "Team settings saved.",
	"defaults-saved":              "Your default for new artifacts in this team is saved.",
	"team-notifications-saved":    "Notification setting saved.",
	"team-invite-revoked":         "Invitation revoked. Its link no longer works.",
	"team-made-admin":             "They’re now an admin of this team.",
	"team-made-member":            "Role changed to member.",
	"team-member-removed":         "Removed from the team. Their team and link artifacts stay.",
	"team-member-removed-private": "Removed from the team, and their private artifacts here deleted.",
}

// notice returns the text for the request's ?notice= code, if known.
func notice(r *http.Request) string { return notices[r.URL.Query().Get("notice")] }

func (h *Handler) settings(w http.ResponseWriter, r *http.Request) {
	if _, ok := authn.User(r.Context()); !ok {
		authn.LoginRedirect(w, r)
		return
	}
	h.renderReact(w, r, "Settings")
}

// visibilityOption is v as a choice of a default visibility.
func visibilityOption(v posts.Visibility) ui.Option {
	o := ui.Option{Value: string(v), Label: visibilityName(v), Hint: "Only you can open it.", Icon: "lock"}
	switch v {
	case posts.VisibilityTeam:
		o.Hint, o.Icon = "Members of the team can open it.", "users"
	case posts.VisibilityLink:
		o.Hint, o.Icon = "Anyone with the link can open it.", "link"
	}
	return o
}

// updatePosts saves the visibility new posts get in the user's team. A value
// the posts service does not let the user set (a tampered form) is a bad
// request; a user in no team has no such setting, and with teams on it
// lives in each team's settings (404 here).
func (h *Handler) updatePosts(w http.ResponseWriter, r *http.Request) {
	if h.teamsEnabled() {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	u, ok := authn.User(r.Context())
	if !ok {
		authn.LoginRedirect(w, r)
		return
	}
	m, ok := authn.Team(r.Context())
	v := posts.Visibility(r.PostForm.Get("default_visibility"))
	if !ok {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	if v != posts.VisibilityPrivate && v != posts.VisibilityLink {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	err := h.posts.SetVisibilityOverride(r.Context(), posts.Actor{UserID: u.ID, TeamID: m.Team.ID}, v)
	var ve *posts.ValidationError
	if errors.As(err, &ve) {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	redirect(w, r, "/settings?notice=posts-saved")
}

// updateProfile saves the display name.
func (h *Handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	u, ok := authn.User(r.Context())
	if !ok {
		authn.LoginRedirect(w, r)
		return
	}
	name := r.PostForm.Get("display_name")
	_, err := h.identity.SetDisplayName(r.Context(), u.ID, name)
	if err == nil {
		redirect(w, r, "/settings?notice=profile-saved")
		return
	}
	ve, isVE := errors.AsType[*identity.ValidationError](err)
	if !isVE {
		h.fail(w, r, err)
		return
	}
	h.refused(w, r, http.StatusUnprocessableEntity, "Settings",
		validationErrors(ve, "display_name").response("/settings", "profile", map[string]string{"display_name": name}))
}

// changePassword is there only for users with a password; for anyone else
// it is a 404 like any unknown path.
func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, ok := authn.User(ctx)
	if !ok {
		authn.LoginRedirect(w, r)
		return
	}
	err := h.identity.ChangePassword(ctx, u.ID,
		r.PostForm.Get("current_password"), r.PostForm.Get("new_password"), authn.SessionToken(ctx))
	if err == nil {
		redirect(w, r, "/settings?notice=password-changed")
		return
	}
	ve, isVE := errors.AsType[*identity.ValidationError](err)
	te, isTE := errors.AsType[*identity.ThrottleError](err)
	switch {
	case errors.Is(err, identity.ErrForbidden):
		// A user without a password has no such form.
		h.renderError(w, r, http.StatusNotFound)
	case isVE:
		h.refused(w, r, http.StatusUnprocessableEntity, "Settings",
			validationErrors(ve, "current_password", "new_password").response("/settings", "password", nil))
	case isTE:
		h.refused(w, r, http.StatusTooManyRequests, "Settings",
			formErrors{Alert: throttled(w, te)}.response("/settings", "password", nil))
	default:
		h.fail(w, r, err)
	}
}
