package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/ui"
)

// identityError maps identity errors to responses. It reports false when err
// is nil and the caller should continue.
func (h *Handler) identityError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, identity.ErrNotFound):
		h.renderNotFound(w, r)
	default:
		h.fail(w, r, err)
	}
	return true
}

// validationMessage returns the message of a *identity.ValidationError
// (e.g. "is too long"), or "" when err is not one.
func validationMessage(err error) string {
	ve, ok := errors.AsType[*identity.ValidationError](err)
	if !ok {
		return ""
	}
	return strings.TrimSuffix(ve.Message, ".")
}

// ---------- users ----------

// refusedUsers answers a refused action on the users page with the reason.
func (h *Handler) refusedUsers(w http.ResponseWriter, r *http.Request, alert string) {
	h.renderResponse(w, r, http.StatusUnprocessableEntity, "Users", &ui.FormResponse{Path: "/admin/users", Alert: alert})
}

// userChange runs change on the user named by the path, then redirects to
// the users page with the notice code it returns. A refused change (one of
// identity's guards: yourself, the last admin) opens the list again with
// the reason.
func (h *Handler) userChange(change func(r *http.Request, actorID, userID string) (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validID(id) {
			h.renderNotFound(w, r)
			return
		}
		code, err := change(r, actor(r).ID, id)
		if msg := validationMessage(err); msg != "" {
			h.refusedUsers(w, r, capitalize(msg)+".")
			return
		}
		if h.identityError(w, r, err) {
			return
		}
		u, err := h.identity.User(r.Context(), id)
		if h.identityError(w, r, err) {
			return
		}
		h.setFlash(w, flash{Code: code, Title: u.DisplayName})
		redirect(w, r, "/admin/users")
	}
}

// setDisabled disables or re-enables a user. Disabling ends every session
// of the user.
func (h *Handler) setDisabled(disabled bool) http.HandlerFunc {
	return h.userChange(func(r *http.Request, actorID, userID string) (string, error) {
		code := noticeUserOn
		if disabled {
			code = noticeUserOff
		}
		return code, h.identity.SetDisabled(r.Context(), actorID, userID, disabled)
	})
}

// setRole makes a user an admin or a member. A demoted user keeps their
// sessions and loses admin access on their next request.
func (h *Handler) setRole(role identity.Role) http.HandlerFunc {
	return h.userChange(func(r *http.Request, actorID, userID string) (string, error) {
		code := noticeUserMember
		if role == identity.RoleAdmin {
			code = noticeUserAdmin
		}
		return code, h.identity.SetRole(r.Context(), actorID, userID, role)
	})
}

// ---------- invites ----------

// Invites are the installation team's member invitations (ADR 0042), while
// [teams] is off: with it on, team admins invite from their team's settings
// and every invite path is the admin 404.

// singleTeamOnly answers the admin 404 while teams are on.
func (h *Handler) singleTeamOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.identity.TeamsEnabled() {
			h.renderNotFound(w, r)
			return
		}
		next(w, r)
	}
}

type inviteRow struct {
	identity.TeamInvite
	Status identity.InviteStatus
}

type invitesPage struct {
	TeamName   string
	Invites    []inviteRow
	ValidHours int // identity.InviteTTL in hours
}

func (h *Handler) refusedInvite(w http.ResponseWriter, r *http.Request, email, msg string) {
	h.renderResponse(w, r, http.StatusUnprocessableEntity, "Invites", &ui.FormResponse{
		Path: "/admin/invites", Form: "invite",
		Errors: map[string]string{"email": msg}, Values: map[string]string{"email": email},
	})
}

func (h *Handler) invitesData(r *http.Request) (invitesPage, error) {
	team, err := h.identity.InstallationTeam(r.Context())
	if err != nil {
		return invitesPage{}, err
	}
	invites, err := h.identity.InstallationInvites(r.Context(), actor(r).ID)
	if err != nil {
		return invitesPage{}, err
	}
	now := h.now()
	rows := make([]inviteRow, 0, len(invites))
	for _, inv := range invites {
		rows = append(rows, inviteRow{TeamInvite: inv, Status: inv.Status(now)})
	}
	return invitesPage{
		TeamName: team.Name, Invites: rows, ValidHours: int(identity.InviteTTL / time.Hour),
	}, nil
}

// createInvite always invites a member of the installation team; admins
// are made on the users page.
func (h *Handler) createInvite(w http.ResponseWriter, r *http.Request) {
	email := strings.TrimSpace(r.PostForm.Get("email"))
	team, err := h.identity.InstallationTeam(r.Context())
	if h.identityError(w, r, err) {
		return
	}
	inv, token, err := h.identity.InviteToTeam(r.Context(), actor(r).ID, team.ID, email, identity.TeamMember)
	if msg := validationMessage(err); msg != "" {
		h.refusedInvite(w, r, email, "Email "+msg+".")
		return
	}
	if errors.Is(err, identity.ErrTeamMember) {
		h.refusedInvite(w, r, email, "Email already belongs to a member.")
		return
	}
	if h.identityError(w, r, err) {
		return
	}
	h.renderLink(w, r, "Invite link", "/admin/invites", ui.IssuedLink{
		Kind: ui.LinkInvite, URL: h.joinLink(token), Email: inv.Email, Team: team.Name, ExpiresAt: inv.ExpiresAt,
	})
}

// renderLink shows a fresh single-use link on the admin page at path. The
// token exists only in this response body (Cache-Control: no-store); it is
// never put in a cookie or a redirect URL.
func (h *Handler) renderLink(w http.ResponseWriter, r *http.Request, title, path string, link ui.IssuedLink) {
	h.renderResponse(w, r, http.StatusOK, title, &ui.FormResponse{Path: path, Link: &link})
}

// passwordLink makes a one-time set-password link for another user and
// shows it once: the reset path for a forgotten password, or a way for a
// Google-only account to gain one. Earlier unused links for the user stop
// working.
func (h *Handler) passwordLink(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(id) {
		h.renderNotFound(w, r)
		return
	}
	inv, token, u, err := h.identity.PasswordResetLink(r.Context(), actor(r).ID, id)
	if msg := validationMessage(err); msg != "" {
		h.refusedUsers(w, r, capitalize(msg)+".")
		return
	}
	if errors.Is(err, identity.ErrDisabled) {
		h.refusedUsers(w, r, "Enable the user before making a set-password link.")
		return
	}
	if h.identityError(w, r, err) {
		return
	}
	h.renderLink(w, r, "Set-password link", "/admin/users", ui.IssuedLink{
		Kind: ui.LinkPassword, URL: h.baseURL + "/set-password?token=" + url.QueryEscape(token),
		Email: u.Email, Name: u.DisplayName, ExpiresAt: inv.ExpiresAt,
	})
}

func (h *Handler) revokeInvite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(id) {
		h.renderNotFound(w, r)
		return
	}
	if h.identityError(w, r, h.identity.AdminRevokeTeamInvite(r.Context(), actor(r).ID, id)) {
		return
	}
	h.setFlash(w, flash{Code: noticeInviteGone})
	redirect(w, r, "/admin/invites")
}
