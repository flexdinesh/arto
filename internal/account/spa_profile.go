package account

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/flexdinesh/arto/internal/agentsetup"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

// Only the signed-in user's display data crosses the API boundary. Profile
// and connection management are deployed-only. Local appearance needs only
// the session and theme.js, and agent setup uses the installation's CLI.
func (h *Handler) registerProfileSPA(mux *http.ServeMux) {
	const root = "/_/api/v1/settings"
	h.spaGet(mux, root+"/personas", h.spaPersonas)
	h.spaGet(mux, root+"/personas/{handle}", h.spaPersona)
	if h.local {
		h.spaGet(mux, root+"/agents", h.spaAgents)
		return
	}
	h.spaGet(mux, root, h.spaProfile)
	h.spaGet(mux, root+"/connections", h.spaConnections)
}

func (h *Handler) profileError(w http.ResponseWriter, r *http.Request, err error) {
	if ui.ClientGone(r, err) {
		return
	}
	h.logger.ErrorContext(r.Context(), "load account settings", "route", r.Pattern, "err", err)
	spaReject(w, http.StatusInternalServerError)
}

type spaProfileSettings struct {
	SiteName          string                 `json:"siteName"`
	Email             string                 `json:"email"`
	DisplayName       string                 `json:"displayName"`
	HasPassword       bool                   `json:"hasPassword"`
	Notice            string                 `json:"notice"`
	DefaultVisibility string                 `json:"defaultVisibility"`
	VisibilityOptions []spaProfileVisibility `json:"visibilityOptions"`
	PrivacyURL        string                 `json:"privacyUrl"`
	TermsURL          string                 `json:"termsUrl"`
}

type spaProfileVisibility struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Hint  string `json:"hint"`
}

type spaPersonaSummary struct {
	Handle    string `json:"handle"`
	Name      string `json:"name"`
	Archived  bool   `json:"archived"`
	PostCount int    `json:"postCount"`
}

type spaPersonaList struct {
	Notice   string              `json:"notice"`
	Personas []spaPersonaSummary `json:"personas"`
}

type spaPersonaDetails struct {
	Notice  string            `json:"notice"`
	Persona spaPersonaSummary `json:"persona"`
	Brief   string            `json:"brief"`
}

type spaAgentCommand struct {
	Client  string `json:"client"`
	Command string `json:"command"`
}

type spaLocalAgents struct {
	CLI          string            `json:"cli"`
	SkillCommand string            `json:"skillCommand"`
	Instructions string            `json:"instructions"`
	Files        string            `json:"files"`
	Commands     []spaAgentCommand `json:"commands"`
}

type spaAppConnections struct {
	Notice       string            `json:"notice"`
	Endpoint     string            `json:"endpoint"`
	Instructions string            `json:"instructions"`
	Files        string            `json:"files"`
	Commands     []spaAgentCommand `json:"commands"`
	Connections  []spaConnectedApp `json:"connections"`
}

type spaConnectedApp struct {
	ID         string    `json:"id"`
	ClientName string    `json:"clientName"`
	TeamName   string    `json:"teamName"`
	Status     string    `json:"status"`
	Revocable  bool      `json:"revocable"`
	CreatedAt  time.Time `json:"createdAt"`
	LastUsedAt time.Time `json:"lastUsedAt,omitzero"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

func (h *Handler) spaProfile(w http.ResponseWriter, r *http.Request, u identity.User) {
	hasPassword, err := h.identity.HasPassword(r.Context(), u.ID)
	if err != nil {
		h.profileError(w, r, err)
		return
	}
	out := spaProfileSettings{
		SiteName:          h.site.Name,
		Email:             u.Email,
		DisplayName:       u.DisplayName,
		HasPassword:       hasPassword,
		Notice:            notice(r),
		VisibilityOptions: []spaProfileVisibility{},
		PrivacyURL:        h.site.PrivacyURL,
		TermsURL:          h.site.TermsURL,
	}
	// With teams on, each team's settings carry the default instead.
	if m, ok := authn.Team(r.Context()); ok && !h.teamsEnabled() {
		visibility, err := h.posts.DefaultVisibility(r.Context(), actor(u, m))
		if err != nil {
			h.profileError(w, r, err)
			return
		}
		out.DefaultVisibility = string(visibility)
		for _, v := range h.posts.SettableVisibilities() {
			if v != posts.VisibilityTeam {
				o := visibilityOption(v)
				out.VisibilityOptions = append(out.VisibilityOptions, spaProfileVisibility{Value: o.Value, Label: o.Label, Hint: o.Hint})
			}
		}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func personaSummary(p posts.Persona) spaPersonaSummary {
	return spaPersonaSummary{Handle: p.Handle, Name: p.Name, Archived: p.Archived, PostCount: p.PostCount}
}

func (h *Handler) spaPersonas(w http.ResponseWriter, r *http.Request, u identity.User) {
	personas, err := h.posts.Personas(r.Context(), u.ID, true)
	if err != nil {
		h.profileError(w, r, err)
		return
	}
	out := spaPersonaList{Notice: notice(r), Personas: make([]spaPersonaSummary, 0, len(personas))}
	for _, p := range personas {
		out.Personas = append(out.Personas, personaSummary(p))
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (h *Handler) spaPersona(w http.ResponseWriter, r *http.Request, u identity.User) {
	p, err := h.posts.Persona(r.Context(), u.ID, r.PathValue("handle"))
	if errors.Is(err, posts.ErrNotFound) {
		spaReject(w, http.StatusNotFound)
		return
	}
	if err != nil {
		h.profileError(w, r, err)
		return
	}
	_ = json.NewEncoder(w).Encode(spaPersonaDetails{Notice: notice(r), Persona: personaSummary(p), Brief: p.Brief})
}

func agentCommands(commands []agentsetup.Command) []spaAgentCommand {
	out := make([]spaAgentCommand, 0, len(commands))
	for _, c := range commands {
		out = append(out, spaAgentCommand{Client: c.Client, Command: c.Command})
	}
	return out
}

func (h *Handler) spaAgents(w http.ResponseWriter, _ *http.Request, _ identity.User) {
	page := h.agentSettings()
	_ = json.NewEncoder(w).Encode(spaLocalAgents{
		CLI:          page.CLI,
		SkillCommand: page.SkillCommand,
		Instructions: page.Instructions,
		Files:        page.Files,
		Commands:     agentCommands(page.MCP),
	})
}

func (h *Handler) spaConnections(w http.ResponseWriter, r *http.Request, u identity.User) {
	page, err := h.connectionSettings(r, u)
	if err != nil {
		h.profileError(w, r, err)
		return
	}
	out := spaAppConnections{
		Notice:       notice(r),
		Endpoint:     page.Endpoint,
		Instructions: page.Instructions,
		Files:        page.Files,
		Commands:     agentCommands(page.Commands),
		Connections:  []spaConnectedApp{},
	}
	for _, row := range page.Connections {
		app := spaConnectedApp{
			ID:         row.ID,
			ClientName: row.ClientName,
			Status:     row.Status,
			Revocable:  row.Revocable,
			CreatedAt:  row.CreatedAt,
			LastUsedAt: row.LastUsedAt,
			ExpiresAt:  row.ExpiresAt,
		}
		if page.ShowTeam {
			app.TeamName = row.TeamName
		}
		out.Connections = append(out.Connections, app)
	}
	_ = json.NewEncoder(w).Encode(out)
}
