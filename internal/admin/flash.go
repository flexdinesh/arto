package admin

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"unicode/utf8"
)

// Notices survive one redirect in a short-lived cookie. The cookie carries a
// fixed notice code plus the user name its message needs; the message text
// itself lives in the templates and every value is HTML-escaped there, so
// nothing in the cookie is ever reflected as markup. Unknown codes are
// dropped.
const (
	flashMaxAge = 60 // seconds
	flashTitle  = 120
)

// Notice codes.
const (
	noticeUserOff    = "user-disabled"
	noticeUserOn     = "user-enabled"
	noticeUserAdmin  = "user-promoted"
	noticeUserMember = "user-demoted"
	noticeInviteGone = "invite-revoked"
	noticeSetupDone  = "setup-done"
	noticeSettings   = "settings-saved"
	// noticeAdminInviteGone, noticeTeamCreated and noticeTeamSaved name
	// the team.
	noticeAdminInviteGone = "admin-invite-revoked"
	noticeTeamCreated     = "team-created"
	noticeTeamSaved       = "team-saved"
)

var noticeKinds = map[string]string{
	noticeUserOff:    "ok",
	noticeUserOn:     "ok",
	noticeUserAdmin:  "ok",
	noticeUserMember: "ok",
	noticeInviteGone: "ok",
	noticeSetupDone:  "ok",
	noticeSettings:   "ok",

	noticeAdminInviteGone: "ok",
	noticeTeamCreated:     "ok",
	noticeTeamSaved:       "ok",
}

type flash struct {
	Code  string `json:"c"`
	Title string `json:"t,omitempty"`
}

// Kind is the ui-flash tone: "ok" or "error".
func (f flash) Kind() string { return noticeKinds[f.Code] }

func (h *Handler) flashCookie() string { return h.auth.CookieName("admin_flash") }

func (h *Handler) setFlash(w http.ResponseWriter, f flash) {
	if utf8.RuneCountInString(f.Title) > flashTitle {
		f.Title = string([]rune(f.Title)[:flashTitle]) + "…"
	}
	b, err := json.Marshal(f)
	if err != nil {
		return // a notice is best-effort; the redirect still happens
	}
	http.SetCookie(w, &http.Cookie{
		Name:     h.flashCookie(),
		Value:    base64.RawURLEncoding.EncodeToString(b),
		Path:     "/",
		MaxAge:   flashMaxAge,
		HttpOnly: true,
		Secure:   h.site.Secure(),
		SameSite: http.SameSiteLaxMode,
	})
}

// takeFlash reads and clears the notice cookie. It returns nil when absent
// or invalid.
func (h *Handler) takeFlash(w http.ResponseWriter, r *http.Request) *flash {
	c, err := r.Cookie(h.flashCookie())
	if err != nil {
		return nil
	}
	http.SetCookie(w, &http.Cookie{
		Name:     h.flashCookie(),
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.site.Secure(),
		SameSite: http.SameSiteLaxMode,
	})
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return nil
	}
	var f flash
	if err := json.Unmarshal(b, &f); err != nil {
		return nil
	}
	if _, ok := noticeKinds[f.Code]; !ok {
		return nil
	}
	return &f
}
