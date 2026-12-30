package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/ui"
)

// Every page uses the app. A POST can answer with a refused form or a
// single-use link in the document, without exposing it to the API.
func (h *Handler) screen(title string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { h.reactPage(w, r, title) }
}

func (h *Handler) reactPage(w http.ResponseWriter, r *http.Request, title string) {
	h.renderResponse(w, r, http.StatusOK, title, nil)
}

// renderResponse is reactPage answering a form post.
func (h *Handler) renderResponse(w http.ResponseWriter, r *http.Request, status int, title string, form *ui.FormResponse) {
	entry, err := ui.ReactEntry()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var notice *flash
	if r.Method == http.MethodGet {
		notice = h.takeFlash(w, r)
	}
	h.render(w, r, status, "react", struct {
		Title string
		Site  ui.Site
		Local bool
		Entry ui.ReactAssets
		Flash *flash
		Form  *ui.FormResponse
	}{Title: title + " · " + h.site.Name + " admin", Site: h.site, Entry: entry, Flash: notice, Form: form})
}

// The API uses the same admin identity as the document and never needs a
// current team. An instance admin can administer teams without joining one.
func (h *Handler) registerAPI(mux *http.ServeMux) {
	handle := func(path string, read func(*http.Request) (any, error)) {
		mux.Handle("GET /_/api/v1/admin"+path, headers(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "private, no-store")
			reject := func(status int) {
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": http.StatusText(status)})
			}
			if !authn.SameOrigin(r) {
				reject(http.StatusForbidden)
				return
			}
			user, ok := authn.User(r.Context())
			if !ok {
				reject(http.StatusUnauthorized)
				return
			}
			if !user.IsAdmin() || user.Disabled {
				reject(http.StatusNotFound)
				return
			}
			data, err := read(r)
			if err != nil {
				switch {
				case ui.ClientGone(r, err):
					return
				case errors.Is(err, identity.ErrNotFound), errors.Is(err, identity.ErrForbidden):
					reject(http.StatusNotFound)
				default:
					h.logger.ErrorContext(r.Context(), "admin read failed", "path", path, "err", err)
					reject(http.StatusInternalServerError)
				}
				return
			}
			_ = json.NewEncoder(w).Encode(data)
		})))
	}
	handle("", h.apiOverview)
	handle("/users", h.apiUsers)
	handle("/settings", h.apiSettings)
	handle("/invites", h.apiInvites)
	handle("/teams", h.apiTeams)
	handle("/teams/{id}", h.apiTeam)
}

// Keep wire projections explicit. Neither service records nor template
// models are safe to marshal directly (especially invitation metadata).
type apiOverview struct {
	Members       int          `json:"members"`
	Admins        int          `json:"admins"`
	Active7d      int          `json:"active7d"`
	Disabled      int          `json:"disabled"`
	ActiveInvites *int         `json:"activeInvites,omitempty"`
	Published     int          `json:"published"`
	Posts         int          `json:"posts"`
	Images        int          `json:"images"`
	Storage       string       `json:"storage"`
	TeamTotal     int          `json:"teamTotal"`
	Teams         []apiTeamRow `json:"teams"`
}

func (h *Handler) apiOverview(r *http.Request) (any, error) {
	page, err := h.overviewData(r)
	if err != nil {
		return nil, err
	}
	v := apiOverview{
		Members: page.Accounts.Members, Admins: page.Accounts.Admins, Active7d: page.Accounts.Active7d, Disabled: page.Accounts.Disabled,
		Published: page.Posts.Published, Posts: page.Posts.Posts, Images: page.Media.Images, Storage: ui.FileSize(page.Media.Bytes),
		TeamTotal: page.TeamTotal, Teams: teamData(page.TeamRows),
	}
	if !h.identity.TeamsEnabled() {
		v.ActiveInvites = &page.Accounts.ActiveInvites
	}
	return v, nil
}

type apiUser struct {
	ID          string    `json:"id"`
	DisplayName string    `json:"displayName"`
	Email       string    `json:"email"`
	Admin       bool      `json:"admin"`
	Disabled    bool      `json:"disabled"`
	Teams       *int      `json:"teams,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	LastSeenAt  time.Time `json:"lastSeenAt,omitzero"`
}

func (h *Handler) apiUsers(r *http.Request) (any, error) {
	users, err := h.identity.Users(r.Context(), actor(r).ID)
	if err != nil {
		return nil, err
	}
	rows := make([]apiUser, 0, len(users))
	for _, u := range users {
		row := apiUser{ID: u.ID, DisplayName: u.DisplayName, Email: u.Email, Admin: u.IsAdmin(), Disabled: u.Disabled, CreatedAt: u.CreatedAt, LastSeenAt: u.LastSeenAt}
		if h.identity.TeamsEnabled() {
			row.Teams = &u.Teams
		}
		rows = append(rows, row)
	}
	return struct {
		Users []apiUser `json:"users"`
	}{rows}, nil
}

type apiInvite struct {
	ID        string                `json:"id"`
	Email     string                `json:"email"`
	CreatedAt time.Time             `json:"createdAt"`
	ExpiresAt time.Time             `json:"expiresAt"`
	Status    identity.InviteStatus `json:"status"`
}

func inviteData(inv identity.TeamInvite, status identity.InviteStatus) apiInvite {
	return apiInvite{ID: inv.ID, Email: inv.Email, CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt, Status: status}
}

func (h *Handler) apiInvites(r *http.Request) (any, error) {
	if h.identity.TeamsEnabled() {
		return nil, identity.ErrNotFound
	}
	page, err := h.invitesData(r)
	if err != nil {
		return nil, err
	}
	rows := make([]apiInvite, 0, len(page.Invites))
	for _, inv := range page.Invites {
		rows = append(rows, inviteData(inv.TeamInvite, inv.Status))
	}
	return struct {
		TeamName   string      `json:"teamName"`
		ValidHours int         `json:"validHours"`
		Invites    []apiInvite `json:"invites"`
	}{page.TeamName, page.ValidHours, rows}, nil
}

type apiTeamRow struct {
	ID            string                `json:"id"`
	Name          string                `json:"name"`
	Slug          string                `json:"slug"`
	State         identity.TeamState    `json:"state"`
	Installation  bool                  `json:"installation"`
	Members       int                   `json:"members"`
	Admins        int                   `json:"admins"`
	EnabledAdmins int                   `json:"enabledAdmins"`
	Published     int                   `json:"published"`
	Artifacts     int                   `json:"artifacts"`
	CreatedAt     time.Time             `json:"createdAt"`
	InviteStatus  identity.InviteStatus `json:"inviteStatus,omitempty"`
}

func teamSummary(row teamRow) apiTeamRow {
	return apiTeamRow{
		ID: row.Team.ID, Name: row.Team.Name, Slug: row.Team.Slug, State: row.State, Installation: row.Installation,
		Members: row.Members, Admins: row.Admins, EnabledAdmins: row.EnabledAdmins, Published: row.Counts.Published, Artifacts: row.Counts.Artifacts,
		CreatedAt: row.Team.CreatedAt, InviteStatus: row.InviteStatus,
	}
}

func teamData(rows []teamRow) []apiTeamRow {
	teams := make([]apiTeamRow, 0, len(rows))
	for _, row := range rows {
		teams = append(teams, teamSummary(row))
	}
	return teams
}

func (h *Handler) apiTeams(r *http.Request) (any, error) {
	if !h.identity.TeamsEnabled() {
		return nil, identity.ErrNotFound
	}
	rows, err := h.teamRows(r, actor(r).ID)
	if err != nil {
		return nil, err
	}
	return struct {
		Teams      []apiTeamRow `json:"teams"`
		ValidHours int          `json:"validHours"`
	}{teamData(rows), int(identity.InviteTTL / time.Hour)}, nil
}

func (h *Handler) apiTeam(r *http.Request) (any, error) {
	if !h.identity.TeamsEnabled() {
		return nil, identity.ErrNotFound
	}
	row, err := h.lookupTeam(r, actor(r).ID)
	if err != nil {
		return nil, err
	}
	var invite *apiInvite
	if row.AdminInvite.ID != "" {
		v := inviteData(row.AdminInvite, row.InviteStatus)
		invite = &v
	}
	return struct {
		Team       apiTeamRow `json:"team"`
		ValidHours int        `json:"validHours"`
		CanIssue   bool       `json:"canIssue"`
		Invite     *apiInvite `json:"invite,omitempty"`
	}{teamSummary(row), int(identity.InviteTTL / time.Hour), row.CanIssue(), invite}, nil
}

func (h *Handler) apiSettings(r *http.Request) (any, error) {
	settings, err := h.identity.Settings(r.Context())
	if err != nil {
		return nil, err
	}
	return struct {
		PasswordSignup bool `json:"passwordSignup"`
	}{settings.PasswordSignup}, nil
}
