package account

import (
	"errors"
	"net/http"

	"github.com/flexdinesh/arto/internal/agentsetup"
	"github.com/flexdinesh/arto/internal/identity"
)

// connectionRow is one connection: Status with its Tone (ok or idle), and
// Revocable while it is neither revoked nor expired.
type connectionRow struct {
	identity.OAuthConnection
	Status, Tone string
	Revocable    bool
}

type connectionsPage struct {
	Endpoint     string
	Commands     []agentsetup.Command
	Instructions string
	Files        string
	Connections  []connectionRow
	ShowTeam     bool
}

func (h *Handler) connections(w http.ResponseWriter, r *http.Request) {
	if _, ok := signedIn(w, r); !ok {
		return
	}
	h.renderReact(w, r, "Connected apps")
}

func (h *Handler) connectionSettings(r *http.Request, u identity.User) (connectionsPage, error) {
	connections, err := h.identity.OAuthConnections(r.Context(), u.ID)
	if err != nil {
		return connectionsPage{}, err
	}
	endpoint := h.site.BaseURL + "/mcp"
	page := connectionsPage{
		Endpoint:     endpoint,
		Commands:     agentsetup.HostedMCPCommands(endpoint),
		Instructions: agentsetup.HostedSnippet(),
		Files:        agentsetup.InstructionFiles,
		ShowTeam:     h.teamsEnabled(),
	}
	now := h.now()
	for _, c := range connections {
		row := connectionRow{OAuthConnection: c, Status: "Active", Tone: "ok", Revocable: true}
		switch {
		case !c.RevokedAt.IsZero():
			row.Status, row.Tone, row.Revocable = "Revoked", "idle", false
		case !now.Before(c.ExpiresAt) || !now.Before(c.AbsoluteExpiresAt):
			row.Status, row.Tone, row.Revocable = "Expired", "idle", false
		case !c.InTeam:
			// Kept, unusable until the user rejoins the team.
			row.Status, row.Tone = "No team access", "idle"
		}
		page.Connections = append(page.Connections, row)
	}
	return page, nil
}

func (h *Handler) revokeConnection(w http.ResponseWriter, r *http.Request) {
	u, ok := signedIn(w, r)
	if !ok {
		return
	}
	err := h.identity.RevokeOAuthConnection(r.Context(), u.ID, r.PathValue("id"))
	switch {
	case err == nil:
		redirect(w, r, "/settings/connections?notice=connection-revoked")
	case errors.Is(err, identity.ErrNotFound):
		h.renderError(w, r, http.StatusNotFound)
	default:
		h.fail(w, r, err)
	}
}
