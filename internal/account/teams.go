package account

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

// ---------- team settings ----------

// Team settings live at /t/{slug}/settings (ADR 0042), deployed with
// [teams] enabled only; otherwise every path is the 404. Every member sees
// the roster (names and roles), sets their own default visibility in the
// team, chooses whether teammates' publishes notify them and can leave;
// the team's admins also see emails and pending invitations, invite
// people as admin or member, revoke invitations,
// change roles, remove members (optionally deleting their private
// artifacts in the same transaction) and edit the team's name, address and
// default. The team comes only from the path slug and the session user's
// membership; identity and posts recheck the actor's live role in every
// operation, so a direct request by a member or an outsider is the 404 of a
// team that is not theirs. An invitation link exists only in the
// (no-store) response that issued it.

func (h *Handler) registerTeams(handle func(string, http.HandlerFunc)) {
	team := func(p string, fn http.HandlerFunc) { handle(p, h.teamsOnly(fn)) }
	team("GET /t/{slug}/settings", h.teamSettings)
	team("POST /t/{slug}/settings/team", h.updateTeam)
	team("POST /t/{slug}/settings/defaults", h.updateDefaults)
	team("POST /t/{slug}/settings/notifications", h.setTeamNotifications)
	team("POST /t/{slug}/settings/invites", h.inviteToTeam)
	team("POST /t/{slug}/settings/invites/{invite}/revoke", h.revokeTeamInvite)
	team("POST /t/{slug}/settings/members/{user}/role", h.setTeamRole)
	team("GET /t/{slug}/settings/members/{user}/remove", h.removeMemberForm)
	team("POST /t/{slug}/settings/members/{user}/remove", h.removeMember)
	team("POST /t/{slug}/settings/leave", h.leaveTeam)
	for _, p := range []string{
		"/t/{slug}/settings/team", "/t/{slug}/settings/defaults", "/t/{slug}/settings/notifications",
		"/t/{slug}/settings/invites",
		"/t/{slug}/settings/invites/{invite}/revoke", "/t/{slug}/settings/members/{user}/role",
		"/t/{slug}/settings/leave",
	} {
		team("GET "+p, methodNotAllowed("POST"))
	}
}

// teamsEnabled reports whether this (deployed) handler shows teams.
func (h *Handler) teamsEnabled() bool {
	return !h.local && h.identity != nil && h.identity.TeamsEnabled()
}

// teamsOnly answers 404 while teams are off.
func (h *Handler) teamsOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.teamsEnabled() {
			h.renderError(w, r, http.StatusNotFound)
			return
		}
		next(w, r)
	}
}

// settingsPath is the team's settings page.
func settingsPath(t identity.Team) string { return "/t/" + url.PathEscape(t.Slug) + "/settings" }

// teamHome is the team's library.
func teamHome(t identity.Team) string { return "/t/" + url.PathEscape(t.Slug) + "/" }

// actor is u acting in m's team.
func actor(u identity.User, m identity.Membership) posts.Actor {
	return posts.Actor{UserID: u.ID, TeamID: m.Team.ID}
}

// teamFor returns the session user and their membership of the path's
// team. Signed out goes to log in; anyone not an active member gets the
// 404. ok is false when a response has been written instead.
func (h *Handler) teamFor(w http.ResponseWriter, r *http.Request) (identity.User, identity.Membership, bool) {
	u, ok := signedIn(w, r)
	if !ok {
		return identity.User{}, identity.Membership{}, false
	}
	m, err := h.identity.MembershipBySlug(r.Context(), u.ID, r.PathValue("slug"))
	if h.teamError(w, r, err) {
		return identity.User{}, identity.Membership{}, false
	}
	return u, m, true
}

// teamAdminFor is teamFor for the team's admins; a member gets the 404
// (identity rechecks the role in every operation).
func (h *Handler) teamAdminFor(w http.ResponseWriter, r *http.Request) (identity.User, identity.Membership, bool) {
	u, m, ok := h.teamFor(w, r)
	if !ok {
		return identity.User{}, identity.Membership{}, false
	}
	if !m.IsAdmin() {
		h.renderError(w, r, http.StatusNotFound)
		return identity.User{}, identity.Membership{}, false
	}
	return u, m, true
}

// teamError answers a team operation's error and reports whether it did:
// a team that is not the user's, an admin operation by a member and teams
// turned off are all the 404.
func (h *Handler) teamError(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	if teamNotFound(err) {
		h.renderError(w, r, http.StatusNotFound)
	} else {
		h.fail(w, r, err)
	}
	return true
}

func teamNotFound(err error) bool {
	// This includes empty IDs and roles on hand-made requests.
	_, idVE := errors.AsType[*identity.ValidationError](err)
	_, postsVE := errors.AsType[*posts.ValidationError](err)
	_, notifyVE := errors.AsType[*notify.ValidationError](err)
	return idVE || postsVE || notifyVE || errors.Is(err, identity.ErrNotFound) ||
		errors.Is(err, identity.ErrTeamAdminRequired) || errors.Is(err, identity.ErrTeamsDisabled) ||
		errors.Is(err, posts.ErrNotFound) || errors.Is(err, notify.ErrNotFound)
}

// --- the settings page

// teamMemberRow is one roster row with the actions the viewer may take.
type teamMemberRow struct {
	identity.TeamMemberEntry
	Me         bool
	CanPromote bool // admin viewer: an enabled member
	CanDemote  bool // admin viewer: an admin, unless it would leave no enabled admin
	CanRemove  bool // admin viewer: someone else, unless they are the last enabled admin
}

type teamInviteRow struct {
	identity.TeamInvite
	Status identity.InviteStatus
}

type teamPage struct {
	// Membership is the viewer's team and role.
	Membership identity.Membership
	// Admin shows emails, invitations and the admin forms and actions.
	Admin   bool
	Members []teamMemberRow
	Invites []teamInviteRow
	// LastAdmin: the viewer is the team's only enabled admin, so they can't
	// leave or step down yet. LastTeam:
	// leaving leaves the viewer (not an instance admin) in no team.
	LastAdmin  bool
	LastTeam   bool
	ValidHours int
	// Your default: Override is the viewer's own default ("" follows the
	// team's); DefaultChoices are the select's options.
	Override       string
	DefaultChoices []ui.Option
	// Notifications: PublishPush is the viewer's choice for teammates'
	// publishes; HasDevices is whether any of their devices gets
	// notifications.
	PublishPush bool
	HasDevices  bool
}

// visibilityName is a visibility as a word.
func visibilityName(v posts.Visibility) string {
	switch v {
	case posts.VisibilityTeam:
		return "Team"
	case posts.VisibilityLink:
		return "Unlisted"
	default:
		return "Private"
	}
}

// readTeam reads the settings of u's team m: the roster for everyone,
// invitations for admins, and the viewer's own default.
func (h *Handler) readTeam(r *http.Request, u identity.User, m identity.Membership) (teamPage, error) {
	ctx := r.Context()
	roster, err := h.identity.TeamRoster(ctx, u.ID, m.Team.ID)
	if err != nil {
		return teamPage{}, err
	}
	// The roster read rechecked the membership; its team is current.
	m.Team = roster.Team
	override, set, err := h.posts.VisibilityOverride(ctx, actor(u, m))
	if err != nil {
		return teamPage{}, err
	}
	publishPush, err := h.notify.TeamPublishes(ctx, u.ID, m.Team.ID)
	if err != nil {
		return teamPage{}, err
	}
	devices, err := h.notify.Devices(ctx, u.ID, authn.SessionKey(ctx))
	if err != nil {
		return teamPage{}, err
	}
	teams, err := h.identity.Memberships(ctx, u.ID)
	if err != nil {
		return teamPage{}, err
	}
	page := teamPage{
		Membership: m, Admin: m.IsAdmin(),
		LastTeam:    len(teams) == 1 && !u.IsAdmin(),
		ValidHours:  int(identity.InviteTTL / time.Hour),
		PublishPush: publishPush, HasDevices: len(devices) > 0,
	}
	if set {
		page.Override = string(override)
	}
	page.DefaultChoices = append(page.DefaultChoices, ui.Option{Value: "", Label: "Team default (" + visibilityName(posts.Visibility(m.Team.DefaultVisibility)) + ")"})
	for _, v := range h.posts.SettableVisibilities() {
		page.DefaultChoices = append(page.DefaultChoices, visibilityOption(v))
	}
	enabledAdmins := 0
	for _, e := range roster.Members {
		if e.Role == identity.TeamAdmin && !e.Disabled {
			enabledAdmins++
		}
	}
	for _, e := range roster.Members {
		me := e.UserID == u.ID
		lastAdmin := e.Role == identity.TeamAdmin && !e.Disabled && enabledAdmins == 1
		row := teamMemberRow{TeamMemberEntry: e, Me: me}
		if page.Admin {
			row.CanPromote = e.Role == identity.TeamMember && !e.Disabled
			row.CanDemote = e.Role == identity.TeamAdmin && !lastAdmin
			row.CanRemove = !me && !lastAdmin
		}
		page.Members = append(page.Members, row)
	}
	page.LastAdmin = m.IsAdmin() && enabledAdmins == 1
	now := h.now()
	for _, inv := range roster.Invites {
		page.Invites = append(page.Invites, teamInviteRow{TeamInvite: inv, Status: inv.Status(now)})
	}
	return page, nil
}

func (h *Handler) teamSettings(w http.ResponseWriter, r *http.Request) {
	if _, m, ok := h.teamFor(w, r); ok {
		h.renderReact(w, r, m.Team.Name+" · Team settings")
	}
}

// refusedTeam answers a refused form or action (form "") on m's team page.
func (h *Handler) refusedTeam(w http.ResponseWriter, r *http.Request, m identity.Membership, form string, errs formErrors, values map[string]string) {
	h.refused(w, r, http.StatusUnprocessableEntity, m.Team.Name+" · Team settings", errs.response(settingsPath(m.Team), form, values))
}

const (
	msgLastTeamAdmin   = "A team needs at least one enabled admin. Make another member an admin first."
	msgTeamAdminOff    = "Their account is disabled, so they can’t be made an admin."
	msgTeamMember      = "This address is already in the team with that role."
	msgTeamAdminInvite = "An admin invitation is pending for this address. Revoke it first to invite them as a member."
	msgTeamSlugTaken   = "Address is already used by another team."
)

// --- team admin forms

// updateTeam saves the team's name, address and default visibility and
// lands on the settings page at the (possibly new) address.
func (h *Handler) updateTeam(w http.ResponseWriter, r *http.Request) {
	u, m, ok := h.teamAdminFor(w, r)
	if !ok {
		return
	}
	name, slug := r.PostForm.Get("name"), strings.TrimSpace(r.PostForm.Get("slug"))
	visibility := r.PostForm.Get("default_visibility")
	t, err := h.identity.UpdateTeam(r.Context(), u.ID, m.Team.ID, identity.TeamUpdate{
		Name: &name, Slug: &slug, DefaultVisibility: &visibility,
	})
	var errs formErrors
	switch ve, isVE := errors.AsType[*identity.ValidationError](err); {
	case err == nil:
		redirect(w, r, settingsPath(t)+"?notice=team-saved")
		return
	case isVE && (ve.Field == "name" || ve.Field == "slug" || ve.Field == "default_visibility"):
		errs = validationErrors(ve, "name", "slug", "default_visibility")
	case errors.Is(err, identity.ErrTeamSlugTaken):
		errs = fieldError("slug", msgTeamSlugTaken)
	default:
		h.teamError(w, r, err)
		return
	}
	h.refusedTeam(w, r, m, "team", errs, map[string]string{"name": name, "slug": slug, "default_visibility": visibility})
}

// updateDefaults saves the viewer's own default visibility in the team;
// "" follows the team's default.
func (h *Handler) updateDefaults(w http.ResponseWriter, r *http.Request) {
	u, m, ok := h.teamFor(w, r)
	if !ok {
		return
	}
	v := r.PostForm.Get("visibility")
	var err error
	if v == "" {
		err = h.posts.ClearVisibilityOverride(r.Context(), actor(u, m))
	} else {
		err = h.posts.SetVisibilityOverride(r.Context(), actor(u, m), posts.Visibility(v))
	}
	if ve, isVE := errors.AsType[*posts.ValidationError](err); isVE && ve.Field == "visibility" {
		h.refusedTeam(w, r, m, "defaults", fieldError("visibility", "Your default "+ve.Message+"."), nil)
		return
	}
	if h.teamError(w, r, err) {
		return
	}
	redirect(w, r, settingsPath(m.Team)+"?notice=defaults-saved")
}

// setTeamNotifications saves whether the viewer's devices hear of
// teammates' publishes in the team (an unchecked box is off).
func (h *Handler) setTeamNotifications(w http.ResponseWriter, r *http.Request) {
	u, m, ok := h.teamFor(w, r)
	if !ok {
		return
	}
	err := h.notify.SetTeamPublishes(r.Context(), u.ID, m.Team.ID, r.PostForm.Get("publish_push") == "on")
	if h.teamError(w, r, err) {
		return
	}
	redirect(w, r, settingsPath(m.Team)+"?notice=team-notifications-saved#notifications")
}

// inviteToTeam issues an invitation as admin or member and shows its link.
func (h *Handler) inviteToTeam(w http.ResponseWriter, r *http.Request) {
	u, m, ok := h.teamAdminFor(w, r)
	if !ok {
		return
	}
	email := strings.TrimSpace(r.PostForm.Get("email"))
	role := r.PostForm.Get("role")
	if role == "" {
		role = string(identity.TeamMember)
	}
	inv, token, err := h.identity.InviteToTeam(r.Context(), u.ID, m.Team.ID, email, identity.TeamRole(role))
	var invite formErrors
	switch ve, isVE := errors.AsType[*identity.ValidationError](err); {
	case err == nil:
	case isVE && (ve.Field == "email" || ve.Field == "role"):
		invite = validationErrors(ve, "email", "role")
	case errors.Is(err, identity.ErrTeamMember):
		invite = fieldError("email", msgTeamMember)
	case errors.Is(err, identity.ErrTeamInvitePending):
		invite = fieldError("email", msgTeamAdminInvite)
	default:
		h.teamError(w, r, err)
		return
	}
	if invite.Fields != nil || invite.Alert != "" {
		h.refusedTeam(w, r, m, "invite", invite, map[string]string{"email": email, "role": role})
		return
	}
	h.renderResponse(w, r, http.StatusOK, "Invitation link · "+m.Team.Name, &ui.FormResponse{
		Path: settingsPath(m.Team),
		Link: &ui.IssuedLink{
			Kind: ui.LinkInvite, URL: strings.TrimSuffix(h.site.BaseURL, "/") + joinPath(token),
			Email: inv.Email, Team: m.Team.Name, Admin: inv.Role == identity.TeamAdmin, ExpiresAt: inv.ExpiresAt,
		},
	})
}

func (h *Handler) revokeTeamInvite(w http.ResponseWriter, r *http.Request) {
	u, m, ok := h.teamAdminFor(w, r)
	if !ok {
		return
	}
	if h.teamError(w, r, h.identity.RevokeTeamInvite(r.Context(), u.ID, m.Team.ID, r.PathValue("invite"))) {
		return
	}
	redirect(w, r, settingsPath(m.Team)+"?notice=team-invite-revoked")
}

// setTeamRole makes a member an admin or an admin a member (the form's
// role); the last enabled admin can't step down.
func (h *Handler) setTeamRole(w http.ResponseWriter, r *http.Request) {
	u, m, ok := h.teamAdminFor(w, r)
	if !ok {
		return
	}
	role := identity.TeamRole(r.PostForm.Get("role"))
	err := h.identity.SetTeamMemberRole(r.Context(), u.ID, m.Team.ID, r.PathValue("user"), role)
	switch {
	case errors.Is(err, identity.ErrLastTeamAdmin):
		h.refusedTeam(w, r, m, "", formErrors{Alert: msgLastTeamAdmin}, nil)
		return
	case errors.Is(err, identity.ErrDisabled):
		h.refusedTeam(w, r, m, "", formErrors{Alert: msgTeamAdminOff}, nil)
		return
	}
	if h.teamError(w, r, err) {
		return
	}
	code := "team-made-member"
	if role == identity.TeamAdmin {
		code = "team-made-admin"
	}
	redirect(w, r, settingsPath(m.Team)+"?notice="+code)
}

// teamRemovePage reviews removing a member: what they lose and whether to
// delete their private artifacts too.
type teamRemovePage struct {
	Team    identity.Team
	Member  identity.TeamMemberEntry
	Private int
	Action  string
}

// readTeamRemoval reviews another member of this team for an admin.
// PrivateCountByAuthor rechecks the viewer's authority before counting.
func (h *Handler) readTeamRemoval(r *http.Request, u identity.User, m identity.Membership) (teamRemovePage, error) {
	if !m.IsAdmin() || r.PathValue("user") == u.ID {
		return teamRemovePage{}, identity.ErrNotFound
	}
	roster, err := h.identity.TeamRoster(r.Context(), u.ID, m.Team.ID)
	if err != nil {
		return teamRemovePage{}, err
	}
	for _, target := range roster.Members {
		if target.UserID != r.PathValue("user") {
			continue
		}
		n, err := h.posts.PrivateCountByAuthor(r.Context(), actor(u, m), target.UserID)
		if err != nil {
			return teamRemovePage{}, err
		}
		return teamRemovePage{
			Team: roster.Team, Member: target, Private: n,
			Action: settingsPath(roster.Team) + "/members/" + url.PathEscape(target.UserID) + "/remove",
		}, nil
	}
	return teamRemovePage{}, identity.ErrNotFound
}

func (h *Handler) removeMemberForm(w http.ResponseWriter, r *http.Request) {
	u, m, ok := h.teamFor(w, r)
	if !ok {
		return
	}
	page, err := h.readTeamRemoval(r, u, m)
	if h.teamError(w, r, err) {
		return
	}
	h.renderReact(w, r, "Remove "+page.Member.DisplayName+" · "+page.Team.Name)
}

// removeMember removes the member and, when asked, deletes their private
// artifacts in the team in the same transaction.
func (h *Handler) removeMember(w http.ResponseWriter, r *http.Request) {
	u, m, ok := h.teamAdminFor(w, r)
	if !ok {
		return
	}
	target := r.PathValue("user")
	if target == u.ID {
		// Leaving has its own form.
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	deletePrivate := r.PostForm.Get("delete_private") == "yes"
	_, err := h.identity.RemoveTeamMember(r.Context(), u.ID, m.Team.ID, target, deletePrivate)
	if errors.Is(err, identity.ErrLastTeamAdmin) {
		h.refusedTeam(w, r, m, "", formErrors{Alert: msgLastTeamAdmin}, nil)
		return
	}
	if h.teamError(w, r, err) {
		return
	}
	code := "team-member-removed"
	if deletePrivate {
		code = "team-member-removed-private"
	}
	redirect(w, r, settingsPath(m.Team)+"?notice="+code)
}

// --- leaving

// leaveTeam ends the viewer's membership; the last enabled admin must hand
// the team over first. Someone left in no team is signed out (they have no
// access any more); a teamless instance admin goes to /admin.
func (h *Handler) leaveTeam(w http.ResponseWriter, r *http.Request) {
	u, m, ok := h.teamFor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	err := h.identity.LeaveTeam(ctx, u.ID, m.Team.ID)
	if errors.Is(err, identity.ErrLastTeamAdmin) {
		h.refusedTeam(w, r, m, "", formErrors{Alert: msgLastTeamAdmin}, nil)
		return
	}
	if h.teamError(w, r, err) {
		return
	}
	ms, err := h.identity.Memberships(ctx, u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	switch {
	case len(ms) > 0:
		redirect(w, r, "/")
	case u.IsAdmin():
		redirect(w, r, "/admin")
	default:
		if err := h.identity.EndSession(ctx, authn.SessionToken(ctx)); err != nil {
			h.fail(w, r, err)
			return
		}
		h.auth.ClearSession(w)
		h.renderMessage(w, r, http.StatusOK, "You left "+m.Team.Name,
			"Your account isn’t in a team now, so you’re signed out. Ask a team admin for a new invitation.", "/login", "Log in")
	}
}
