package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

// ---------- teams ----------

// Instance admins run teams content-blind (ADR 0042). They create teams
// (name, slug, first team admin's email): an existing account is added as
// the team's first admin at once; anyone else gets an admin invitation, and
// the team stays pending until they accept. They rename any team, the
// installation team included (name and slug only), and can cancel the admin
// invitation and issue it again while the team is pending or has no enabled
// admin (recovery). They never join a team and see no member names, emails
// or artifacts: only counts (members, admins, artifacts from
// posts.TeamCounts) and the pending admin invitation. With [teams] off every
// team path is the admin 404, as if it did not exist. An invitation link
// exists only in the (no-store) response that issued it.

// registerTeams mounts the team routes behind the private gate.
func (h *Handler) registerTeams(private func(string, http.HandlerFunc)) {
	team := func(pattern string, fn http.HandlerFunc) { private(pattern, h.teamsOnly(fn)) }
	team("GET /admin/teams", h.screen("Teams"))
	team("POST /admin/teams", h.createTeam)
	team("GET /admin/teams/{id}", h.teamDetail)
	team("POST /admin/teams/{id}", h.updateTeam)
	team("POST /admin/teams/{id}/admin-invite", h.issueAdminInvite)
	team("POST /admin/teams/{id}/admin-invite/{invite}/revoke", h.revokeAdminInvite)
	for _, p := range []string{"/admin/teams/{id}/admin-invite", "/admin/teams/{id}/admin-invite/{invite}/revoke"} {
		team("GET "+p, methodNotAllowed("POST"))
	}
}

// teamsOnly answers the admin 404 while teams are off.
func (h *Handler) teamsOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.identity.TeamsEnabled() {
			h.renderNotFound(w, r)
			return
		}
		next(w, r)
	}
}

// teamRow is one team as admins see it: metadata and counts, no content.
type teamRow struct {
	identity.AdminTeam
	// Counts are the team's artifacts (zero when it has none).
	Counts posts.TeamCount
	// InviteStatus is the pending admin invitation's state (zero ID: none).
	InviteStatus identity.InviteStatus
}

// CanIssue reports whether an admin invitation may be issued: while the team
// is pending or has no enabled admin (identity refuses otherwise).
func (t teamRow) CanIssue() bool { return t.EnabledAdmins == 0 }

// teamForm is a create or edit form's values and, after a refusal, its
// errors by field.
type teamForm struct {
	Name, Slug, Email string
	Errors            map[string]string
	Alert             string
}

// response is the refused form named form on the admin page at path.
func (f teamForm) response(path, form string) *ui.FormResponse {
	return &ui.FormResponse{Path: path, Form: form, Alert: f.Alert, Errors: f.Errors,
		Values: map[string]string{"name": f.Name, "slug": f.Slug, "email": f.Email}}
}

func (h *Handler) teamRows(r *http.Request, actorID string) ([]teamRow, error) {
	teams, err := h.identity.AdminTeams(r.Context(), actorID)
	if err != nil {
		return nil, err
	}
	counts, err := h.posts.TeamCounts(r.Context())
	if err != nil {
		return nil, err
	}
	now := h.now()
	rows := make([]teamRow, 0, len(teams))
	for _, t := range teams {
		row := teamRow{AdminTeam: t, Counts: counts[t.Team.ID]}
		if t.AdminInvite.ID != "" {
			row.InviteStatus = t.AdminInvite.Status(now)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (h *Handler) refusedCreate(w http.ResponseWriter, r *http.Request, form teamForm) {
	h.renderResponse(w, r, http.StatusUnprocessableEntity, "Teams", form.response("/admin/teams", "team"))
}

func (h *Handler) joinLink(token string) string {
	return h.baseURL + "/join/" + url.PathEscape(token)
}

// createTeam creates a team. An existing account with the email becomes its
// admin at once (back to the team page with a notice); anyone else gets an
// admin invitation, whose link is shown once.
func (h *Handler) createTeam(w http.ResponseWriter, r *http.Request) {
	form := teamForm{
		Name:  r.PostForm.Get("name"),
		Slug:  strings.TrimSpace(r.PostForm.Get("slug")),
		Email: strings.TrimSpace(r.PostForm.Get("email")),
	}
	res, err := h.identity.CreateTeam(r.Context(), actor(r).ID, identity.CreateTeamInput{Name: form.Name, Slug: form.Slug, AdminEmail: form.Email})
	if form.refused(err) {
		h.refusedCreate(w, r, form)
		return
	}
	if errors.Is(err, identity.ErrDisabled) {
		form.Errors = map[string]string{"email": "This account is disabled. Enable that account first."}
		h.refusedCreate(w, r, form)
		return
	}
	if h.identityError(w, r, err) {
		return
	}
	if res.AddedUserID != "" {
		h.setFlash(w, flash{Code: noticeTeamCreated, Title: res.Team.Name})
		redirect(w, r, "/admin/teams/"+res.Team.ID)
		return
	}
	h.renderAdminInvite(w, r, res.Team, res.Invite, res.Token, true)
}

// renderAdminInvite shows a fresh admin invitation link on the team's page.
func (h *Handler) renderAdminInvite(w http.ResponseWriter, r *http.Request, t identity.Team, inv identity.TeamInvite, token string, created bool) {
	h.renderLink(w, r, "Admin invitation", "/admin/teams/"+t.ID, ui.IssuedLink{
		Kind: ui.LinkTeamAdmin, URL: h.joinLink(token), Email: inv.Email, Team: t.Name, Created: created, ExpiresAt: inv.ExpiresAt,
	})
}

// refused records err on the form when it is a validation error or a slug
// in use, reporting whether it did.
func (f *teamForm) refused(err error) bool {
	if errors.Is(err, identity.ErrTeamSlugTaken) {
		f.Errors = map[string]string{"slug": "Another team already uses this slug. Choose a different one."}
		return true
	}
	ve, ok := errors.AsType[*identity.ValidationError](err)
	if !ok {
		return false
	}
	msg := strings.TrimSuffix(ve.Message, ".")
	switch ve.Field {
	case "name":
		f.Errors = map[string]string{"name": "Team name " + msg + "."}
	case "slug":
		f.Errors = map[string]string{"slug": "Slug " + msg + "."}
	case "email":
		f.Errors = map[string]string{"email": "Email " + msg + "."}
	default:
		f.Alert = capitalize(msg) + "."
	}
	return true
}

// adminTeam finds the team named by the path. ok is false when a
// response has been written instead.
func (h *Handler) adminTeam(w http.ResponseWriter, r *http.Request, actorID string) (teamRow, bool) {
	row, err := h.lookupTeam(r, actorID)
	return row, !h.identityError(w, r, err)
}

func (h *Handler) lookupTeam(r *http.Request, actorID string) (teamRow, error) {
	id := r.PathValue("id")
	if !validID(id) {
		return teamRow{}, identity.ErrNotFound
	}
	rows, err := h.teamRows(r, actorID)
	if err != nil {
		return teamRow{}, err
	}
	for _, t := range rows {
		if t.Team.ID == id {
			return t, nil
		}
	}
	return teamRow{}, identity.ErrNotFound
}

func (h *Handler) teamDetail(w http.ResponseWriter, r *http.Request) {
	if t, ok := h.adminTeam(w, r, actor(r).ID); ok {
		h.reactPage(w, r, t.Team.Name+" · Teams")
	}
}

// refusedTeam answers a refused form on t's page.
func (h *Handler) refusedTeam(w http.ResponseWriter, r *http.Request, t identity.Team, name string, form teamForm) {
	h.renderResponse(w, r, http.StatusUnprocessableEntity, t.Name+" · Teams", form.response("/admin/teams/"+t.ID, name))
}

// updateTeam renames the team: name and slug only (identity keeps the
// default visibility to the team's own admins).
func (h *Handler) updateTeam(w http.ResponseWriter, r *http.Request) {
	actorID := actor(r).ID
	t, ok := h.adminTeam(w, r, actorID)
	if !ok {
		return
	}
	form := teamForm{Name: r.PostForm.Get("name"), Slug: strings.TrimSpace(r.PostForm.Get("slug"))}
	team, err := h.identity.UpdateTeam(r.Context(), actorID, t.Team.ID, identity.TeamUpdate{Name: &form.Name, Slug: &form.Slug})
	if form.refused(err) {
		h.refusedTeam(w, r, t.Team, "edit", form)
		return
	}
	if h.identityError(w, r, err) {
		return
	}
	h.setFlash(w, flash{Code: noticeTeamSaved, Title: team.Name})
	redirect(w, r, "/admin/teams/"+team.ID)
}

// issueAdminInvite issues an admin invitation for a pending team or one
// without an enabled admin, replacing its pending admin invitations, and
// shows the link.
func (h *Handler) issueAdminInvite(w http.ResponseWriter, r *http.Request) {
	t, ok := h.adminTeam(w, r, actor(r).ID)
	if !ok {
		return
	}
	form := teamForm{Email: strings.TrimSpace(r.PostForm.Get("email"))}
	inv, token, err := h.identity.IssueAdminInvite(r.Context(), actor(r).ID, t.Team.ID, form.Email)
	if msg := validationMessage(err); msg != "" {
		form.Errors = map[string]string{"email": "Email " + msg + "."}
		h.refusedTeam(w, r, t.Team, "invite", form)
		return
	}
	if errors.Is(err, identity.ErrTeamHasAdmin) {
		// The form is gone from the page once the team has an admin.
		h.refusedTeam(w, r, t.Team, "", teamForm{Alert: "This team has an enabled team admin, who manages its members. An admin invitation can be issued again only if it loses every enabled team admin."})
		return
	}
	if h.identityError(w, r, err) {
		return
	}
	h.renderAdminInvite(w, r, t.Team, inv, token, false)
}

// revokeAdminInvite cancels the team's pending admin invitation; a pending
// team stays pending.
func (h *Handler) revokeAdminInvite(w http.ResponseWriter, r *http.Request) {
	actorID := actor(r).ID
	t, ok := h.adminTeam(w, r, actorID)
	if !ok {
		return
	}
	invite := r.PathValue("invite")
	if !validID(invite) || invite != t.AdminInvite.ID {
		h.renderNotFound(w, r)
		return
	}
	if h.identityError(w, r, h.identity.AdminRevokeTeamInvite(r.Context(), actorID, invite)) {
		return
	}
	h.setFlash(w, flash{Code: noticeAdminInviteGone, Title: t.Team.Name})
	redirect(w, r, "/admin/teams/"+t.Team.ID)
}
