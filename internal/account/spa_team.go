package account

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/ui"
)

func (h *Handler) registerTeamSPA(mux *http.ServeMux) {
	if !h.teamsEnabled() {
		return
	}
	const path = "/t/{slug}/_/api/v1/settings"
	h.spaGet(mux, path, h.spaTeamSettings)
	h.spaGet(mux, path+"/members/{user}/remove", h.spaTeamRemoval)
}

func (h *Handler) spaTeamError(w http.ResponseWriter, r *http.Request, err error) {
	if teamNotFound(err) {
		spaReject(w, http.StatusNotFound)
	} else if !ui.ClientGone(r, err) {
		h.logger.ErrorContext(r.Context(), "read team settings", "err", err)
		spaReject(w, http.StatusInternalServerError)
	}
}

// Explicit projections keep account chrome, invite tokens and private
// content out of the API. Only admins receive IDs, emails and invitations.
type spaTeamMember struct {
	Name       string            `json:"name"`
	Role       identity.TeamRole `json:"role"`
	Me         bool              `json:"me"`
	Disabled   bool              `json:"disabled"`
	JoinedAt   time.Time         `json:"joinedAt"`
	ID         string            `json:"id,omitempty"`
	Email      string            `json:"email,omitempty"`
	CanPromote bool              `json:"canPromote"`
	CanDemote  bool              `json:"canDemote"`
	CanRemove  bool              `json:"canRemove"`
}

type spaTeamInvite struct {
	ID        string            `json:"id"`
	Email     string            `json:"email"`
	Role      identity.TeamRole `json:"role"`
	ExpiresAt time.Time         `json:"expiresAt"`
	Active    bool              `json:"active"`
}

type spaTeamAdmin struct {
	Site       string          `json:"site"`
	ValidHours int             `json:"validHours"`
	Invites    []spaTeamInvite `json:"invites"`
}

type spaTeamChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Hint  string `json:"hint"`
}

type spaTeamPage struct {
	Name        string          `json:"name"`
	Slug        string          `json:"slug"`
	Notice      string          `json:"notice"`
	Members     []spaTeamMember `json:"members"`
	Admin       *spaTeamAdmin   `json:"admin,omitempty"`
	LastAdmin   bool            `json:"lastAdmin"`
	LastTeam    bool            `json:"lastTeam"`
	TeamDefault string          `json:"teamDefault"`
	Override    string          `json:"override"`
	Choices     []spaTeamChoice `json:"choices"`
	PublishPush bool            `json:"publishPush"`
	HasDevices  bool            `json:"hasDevices"`
}

func (h *Handler) spaTeamSettings(w http.ResponseWriter, r *http.Request, u identity.User) {
	m, err := h.identity.MembershipBySlug(r.Context(), u.ID, r.PathValue("slug"))
	if err != nil {
		h.spaTeamError(w, r, err)
		return
	}
	p, err := h.readTeam(r, u, m)
	if err != nil {
		h.spaTeamError(w, r, err)
		return
	}
	data := spaTeamPage{
		Name: p.Membership.Team.Name, Slug: p.Membership.Team.Slug, Notice: notice(r),
		LastAdmin: p.LastAdmin, LastTeam: p.LastTeam,
		TeamDefault: p.Membership.Team.DefaultVisibility, Override: p.Override,
		PublishPush: p.PublishPush, HasDevices: p.HasDevices,
	}
	for _, choice := range p.DefaultChoices {
		data.Choices = append(data.Choices, spaTeamChoice{choice.Value, choice.Label, choice.Hint})
	}
	for _, row := range p.Members {
		member := spaTeamMember{
			Name: row.DisplayName, Role: row.Role, Me: row.Me, Disabled: row.Disabled, JoinedAt: row.JoinedAt,
		}
		if p.Admin {
			member.ID, member.Email = row.UserID, row.Email
			member.CanPromote, member.CanDemote, member.CanRemove = row.CanPromote, row.CanDemote, row.CanRemove
		}
		data.Members = append(data.Members, member)
	}
	if p.Admin {
		data.Admin = &spaTeamAdmin{Site: h.site.Name, ValidHours: p.ValidHours, Invites: []spaTeamInvite{}}
		for _, inv := range p.Invites {
			data.Admin.Invites = append(data.Admin.Invites, spaTeamInvite{
				ID: inv.ID, Email: inv.Email, Role: inv.Role, ExpiresAt: inv.ExpiresAt, Active: inv.Status == identity.InviteActive,
			})
		}
	}
	json.NewEncoder(w).Encode(data)
}

type spaTeamRemovePage struct {
	Team    string `json:"team"`
	Slug    string `json:"slug"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Private int    `json:"private"`
}

func (h *Handler) spaTeamRemoval(w http.ResponseWriter, r *http.Request, u identity.User) {
	m, err := h.identity.MembershipBySlug(r.Context(), u.ID, r.PathValue("slug"))
	if err != nil {
		h.spaTeamError(w, r, err)
		return
	}
	p, err := h.readTeamRemoval(r, u, m)
	if err != nil {
		h.spaTeamError(w, r, err)
		return
	}
	json.NewEncoder(w).Encode(spaTeamRemovePage{
		Team: p.Team.Name, Slug: p.Team.Slug, ID: p.Member.UserID,
		Name: p.Member.DisplayName, Email: p.Member.Email, Private: p.Private,
	})
}
