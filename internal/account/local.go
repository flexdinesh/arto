package account

import (
	"net/http"

	"github.com/flexdinesh/arto/internal/agentsetup"
	"github.com/flexdinesh/arto/internal/desktopnotify"
	"github.com/flexdinesh/arto/internal/localnotify"
	"github.com/flexdinesh/arto/internal/localservice"
)

// RegisterLocal mounts settings for the owner supplied by the private service.
// It uses only Posts, Site, Logger and CLI from opts.
func RegisterLocal(mux *http.ServeMux, opts Options, native *localnotify.Service) {
	h := newHandler(opts)
	h.local = true
	h.registerProfileSPA(mux)
	h.registerNotificationSPA(mux, native)
	h.registerPersonas(mux)
	page := func(title string) http.Handler {
		return h.wrap(func(w http.ResponseWriter, r *http.Request) { h.renderReact(w, r, title) }, maxFormBytes)
	}
	mux.Handle("GET /settings", page("Appearance"))
	mux.Handle("GET /settings/notifications", page("Notifications"))
	mux.Handle("POST /settings/notifications", h.wrap(func(w http.ResponseWriter, r *http.Request) {
		h.setLocalNotifications(w, r, native)
	}, maxFormBytes))
	mux.Handle("GET /settings/agents", page("Agents"))
}

// localAgentsPage is how to set up coding agents for this installation: the
// skill, the AGENTS.md / CLAUDE.md instructions and optional stdio MCP.
type localAgentsPage struct {
	CLI          string
	SkillCommand string // empty for a dev installation, which has no skill
	Instructions string
	Files        string
	MCP          []agentsetup.Command
}

func (h *Handler) agentSettings() localAgentsPage {
	page := localAgentsPage{
		CLI:          h.cli,
		Instructions: agentsetup.LocalSnippet(h.cli),
		Files:        agentsetup.InstructionFiles,
		MCP:          agentsetup.LocalMCPCommands(h.cli),
	}
	if h.cli == agentsetup.StableCLI {
		page.SkillCommand = agentsetup.SkillCommand
	}
	return page
}

const localNotificationsPath = "/settings/notifications"

type localNotificationState struct {
	Available  bool   `json:"available"`
	Label      string `json:"label"`
	Tone       string `json:"tone"`
	Help       string `json:"help"`
	Enable     bool   `json:"enable"`
	Disable    bool   `json:"disable"`
	CheckAgain bool   `json:"checkAgain"`
}

func localNotificationSettings(r *http.Request, native *localnotify.Service) (localNotificationState, error) {
	var page localNotificationState
	if native != nil && r.Header.Get(localservice.DesktopHeader) == "1" {
		state, err := native.Settings(r.Context())
		if err != nil {
			return page, err
		}
		page.Available = true
		page.Disable = state.Enabled || state.Requesting
		switch {
		case state.Requesting:
			page.Label, page.Tone = "Waiting for permission", "info"
			page.Help = "Respond to the system prompt, then check again."
			page.CheckAgain = true
		case state.Permission == desktopnotify.Denied:
			page.Label, page.Tone = "Blocked by system", "bad"
			page.Help = "Allow notifications for this app in your system settings, then turn notifications on here."
			page.Enable = true
		case state.Permission == desktopnotify.Unavailable:
			page.Label, page.Tone = "Unavailable", "idle"
			page.Help = "Arto needs a desktop notification service that can open artifacts from alerts."
			page.CheckAgain = true
		case state.Enabled:
			page.Label, page.Tone = "On", "ok"
		default:
			page.Label, page.Tone = "Off", "idle"
			page.Enable = true
		}
		if state.Permission == desktopnotify.ManagedByDesktop {
			page.Help = "Your desktop may suppress alerts without reporting that setting to Arto."
		}
	}
	return page, nil
}

func (h *Handler) setLocalNotifications(w http.ResponseWriter, r *http.Request, native *localnotify.Service) {
	if native == nil || r.Header.Get(localservice.DesktopHeader) != "1" {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	action := r.PostForm.Get("action")
	if action != "enable" && action != "disable" {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	if err := native.SetEnabled(r.Context(), action == "enable"); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, localNotificationsPath, http.StatusSeeOther)
}
