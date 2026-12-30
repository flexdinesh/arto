package ui

import "time"

// FormResponse is what the app shows after a form post that does not
// redirect: a refused form, or a link that exists only in this response.
// The document (ui-react-root) carries it once, in a no-store response, and
// the app moves to Path, the page the form belongs to
// (frontend/src/form-response.ts).
type FormResponse struct {
	Path string `json:"path"`
	// Form names the refused form; empty for an action without fields.
	Form   string            `json:"form"`
	Alert  string            `json:"alert,omitempty"`
	Errors map[string]string `json:"errors,omitempty"` // by field name
	// Values are what the user submitted. Never put a password here.
	Values map[string]string `json:"values,omitempty"`
	Link   *IssuedLink       `json:"link,omitempty"`
}

// IssuedLink is a fresh single-use link, shown once.
type IssuedLink struct {
	// Kind is LinkInvite, LinkTeamAdmin or LinkPassword.
	Kind      string    `json:"kind"`
	URL       string    `json:"url"`
	Email     string    `json:"email"`
	Name      string    `json:"name,omitempty"`    // LinkPassword: the user
	Team      string    `json:"team,omitempty"`    // invitations: the team
	Admin     bool      `json:"admin,omitempty"`   // LinkInvite: joins as admin
	Created   bool      `json:"created,omitempty"` // LinkTeamAdmin: for a new team
	ExpiresAt time.Time `json:"expiresAt"`
}

const (
	LinkInvite    = "invite"
	LinkTeamAdmin = "team-admin"
	LinkPassword  = "password"
)
