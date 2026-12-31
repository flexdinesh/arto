package web

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/posts"
)

// Notices survive one redirect in a short-lived cookie. The cookie carries a
// fixed notice code plus the few values its message needs (post title, id,
// slug, revision count); the message text itself lives in the
// templates and every value is HTML-escaped there, so nothing in the cookie is
// ever reflected as markup. Unknown codes are dropped.
const (
	flashCookie = "arto_flash"
	flashMaxAge = 60 // seconds
	flashTitle  = 120
)

// Notice codes.
const (
	noticePublished         = "post-published"
	noticeUnpublished       = "post-unpublished"
	noticeLink              = "post-link"
	noticePrivate           = "post-private"
	noticeTeam              = "post-team"
	noticeArchived          = "post-archived"
	noticeUnarchived        = "post-unarchived"
	noticePostDeleted       = "post-deleted"
	noticePostGone          = "post-gone"
	noticeMetadataSaved     = "metadata-saved"
	noticeMetadataUnchanged = "metadata-unchanged"
	noticeGroupSaved        = "group-saved"
	noticeGroupAdded        = "group-added"
	noticeMediaDelete       = "media-deleted"
	noticeMediaGone         = "media-gone"
)

var noticeKinds = map[string]string{
	noticePublished:         "ok",
	noticeUnpublished:       "ok",
	noticeLink:              "ok",
	noticePrivate:           "ok",
	noticeTeam:              "ok",
	noticeArchived:          "ok",
	noticeUnarchived:        "ok",
	noticePostDeleted:       "ok",
	noticePostGone:          "error",
	noticeMetadataSaved:     "ok",
	noticeMetadataUnchanged: "info",
	noticeGroupSaved:        "ok",
	noticeGroupAdded:        "ok",
	noticeMediaDelete:       "ok",
	noticeMediaGone:         "error",
}

type flash struct {
	Code  string `json:"c"`
	Title string `json:"t,omitempty"`
	ID    string `json:"i,omitempty"`
	Slug  string `json:"s,omitempty"`
	N     int    `json:"n,omitempty"`
	Team  string `json:"m,omitempty"` // the team's name, for post-team
	Teams bool   `json:"e,omitempty"` // teams on: link posts are listed in the team
	Local bool   `json:"-"`
	From  string `json:"-"` // the library view's query, for an undo to return to
}

// Kind is the ui-flash tone: "ok" or "error".
func (f flash) Kind() string { return noticeKinds[f.Code] }

func (f flash) PostPath() string { return postURL(posts.Post{ID: f.ID, Slug: f.Slug}) }

// UndoPath restores the artifact an archive notice names and returns to the
// library view it left.
func (f flash) UndoPath() string {
	path := "/p/" + url.PathEscape(f.ID) + "/archive"
	if f.From != "" {
		path += "?from=" + url.QueryEscape(f.From)
	}
	return path
}

func (h *Handler) setFlash(w http.ResponseWriter, f flash) {
	if utf8.RuneCountInString(f.Title) > flashTitle {
		f.Title = string([]rune(f.Title)[:flashTitle]) + "…"
	}
	b, err := json.Marshal(f)
	if err != nil {
		return // a notice is best-effort; the redirect still happens
	}
	http.SetCookie(w, &http.Cookie{
		Name:     flashCookie,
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
	c, err := r.Cookie(flashCookie)
	if err != nil {
		return nil
	}
	http.SetCookie(w, &http.Cookie{
		Name:     flashCookie,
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
	if (f.ID != "" && !validID(f.ID)) || (f.Slug != "" && !slugRe.MatchString(f.Slug)) {
		return nil
	}
	if h.local() && (f.Code == noticeLink || f.Code == noticePrivate || f.Code == noticeTeam) {
		return nil
	}
	f.Local = h.local()
	return &f
}
