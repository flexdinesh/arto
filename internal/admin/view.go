package admin

import (
	"html/template"
	"net/http"
	"regexp"
	"unicode"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/ui"
)

var idRe = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

// validID accepts user, team and invite ids.
func validID(id string) bool { return idRe.MatchString(id) }

// chrome is the data the layout of setup and the error page needs: one auth
// card. Every other page is the app.
type chrome struct {
	Title string
	Site  ui.Site
}

// actor returns the signed-in admin; the private gate guarantees one.
func actor(r *http.Request) identity.User {
	u, _ := authn.User(r.Context())
	return u
}

func (h *Handler) chrome(title string) chrome { return chrome{Title: title, Site: h.site} }

func funcs() template.FuncMap {
	return template.FuncMap{"capitalize": capitalize}
}

func capitalize(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}
