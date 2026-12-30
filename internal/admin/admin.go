// Package admin is the web app's administration area under /admin, for
// admins only: an overview of the instance, users (roles, disable,
// set-password links), installation-team invitations (while [teams] is
// off), teams (create, rename, counts, admin recovery; while [teams] is on)
// and the password signup
// setting. It also serves first-run setup at /setup, which creates the first
// admin and the installation team.
//
// Anonymous requests to /admin redirect to /login; signed-in users who are
// not enabled admins get a 404, so the area does not reveal itself. Every
// identity admin op re-checks the role. State-changing requests must be
// same-origin.
package admin

import (
	"embed"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

//go:embed templates/*.html
var templateFS embed.FS

// Options configures a Handler.
type Options struct {
	Identity   *identity.Service   // required
	Posts      *posts.Service      // required (InstanceStats, TeamCounts)
	Media      *media.Service      // required (InstanceStats)
	Onboarding *onboarding.Service // required (Setup)
	Auth       *authn.Authn        // required: setup signs the first admin in
	Site       ui.Site             // Name and BaseURL (links in invites and set-password links)
	Logger     *slog.Logger
	Now        func() time.Time
}

// Handler serves the admin area and setup.
type Handler struct {
	identity *identity.Service
	posts    *posts.Service
	media    *media.Service
	onboard  *onboarding.Service
	auth     *authn.Authn
	site     ui.Site
	baseURL  string
	logger   *slog.Logger
	now      func() time.Time
	pages    *ui.Pages
}

// contentSecurityPolicy allows only same-origin scripts, styles, images and
// fonts. Admin pages embed nothing from other hosts.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; " +
	"img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; form-action 'self'; " +
	"base-uri 'none'; frame-ancestors 'none'"

// maxFormBytes caps admin form bodies; the largest legitimate form is a
// few hundred bytes.
const maxFormBytes = 8 << 10

// New parses the embedded templates and returns a Handler. It panics when a
// required option is missing or a template is malformed: both are
// programming errors caught by tests.
func New(opts Options) *Handler {
	switch {
	case opts.Identity == nil:
		panic("admin: Options.Identity is required")
	case opts.Posts == nil:
		panic("admin: Options.Posts is required")
	case opts.Media == nil:
		panic("admin: Options.Media is required")
	case opts.Onboarding == nil:
		panic("admin: Options.Onboarding is required")
	case opts.Auth == nil:
		panic("admin: Options.Auth is required")
	}
	site := opts.Site.WithDefaults()
	h := &Handler{
		identity: opts.Identity,
		posts:    opts.Posts,
		media:    opts.Media,
		onboard:  opts.Onboarding,
		auth:     opts.Auth,
		site:     site,
		baseURL:  strings.TrimSuffix(site.BaseURL, "/"),
		logger:   opts.Logger,
		now:      opts.Now,
		pages:    ui.MustParsePages(templateFS, "templates", funcs(), "templates/layout.html"),
	}
	if h.logger == nil {
		h.logger = slog.New(slog.DiscardHandler)
	}
	if h.now == nil {
		h.now = time.Now
	}
	return h
}

// Register mounts /setup and every /admin route on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	public := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, h.wrap(fn, false)) }
	private := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, h.wrap(fn, true)) }

	public("GET /setup", h.setupForm)
	public("POST /setup", h.setup)

	h.registerAPI(mux)
	private("GET /admin", h.screen("Overview"))
	private("GET /admin/users", h.screen("Users"))
	private("POST /admin/users/{id}/disable", h.setDisabled(true))
	private("POST /admin/users/{id}/enable", h.setDisabled(false))
	private("POST /admin/users/{id}/make-admin", h.setRole(identity.RoleAdmin))
	private("POST /admin/users/{id}/remove-admin", h.setRole(identity.RoleMember))
	private("POST /admin/users/{id}/password-link", h.passwordLink)
	private("GET /admin/invites", h.singleTeamOnly(h.screen("Invites")))
	private("POST /admin/invites", h.singleTeamOnly(h.createInvite))
	private("POST /admin/invites/{id}/revoke", h.singleTeamOnly(h.revokeInvite))
	private("GET /admin/invites/{id}/revoke", h.singleTeamOnly(methodNotAllowed("POST")))
	private("GET /admin/settings", h.screen("Settings"))
	private("POST /admin/settings", h.updateSettings)
	h.registerTeams(private)
	// GET on a POST-only path would otherwise fall through to the 404.
	for _, p := range []string{
		"/admin/users/{id}/disable", "/admin/users/{id}/enable", "/admin/users/{id}/make-admin",
		"/admin/users/{id}/remove-admin", "/admin/users/{id}/password-link",
	} {
		private("GET "+p, methodNotAllowed("POST"))
	}

	private("/admin/", h.renderNotFound)
}

// headers sets the response headers every admin response carries.
func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", "no-store")
		hd.Set("X-Robots-Tag", "noindex")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "same-origin")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// wrap sets the admin headers, rejects cross-site mutations, caps and parses
// form bodies and (private) admits only enabled admins: anonymous requests
// go to /login, anyone else gets the 404.
func (h *Handler) wrap(next http.HandlerFunc, private bool) http.Handler {
	return headers(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if private {
			u, ok := authn.User(r.Context())
			if !ok {
				authn.LoginRedirect(w, r)
				return
			}
			if !u.IsAdmin() {
				h.renderNotFound(w, r)
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !authn.SameOrigin(r) {
				h.renderError(w, r, http.StatusForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
			if err := r.ParseForm(); err != nil {
				status := http.StatusBadRequest
				if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
					status = http.StatusRequestEntityTooLarge
				}
				h.renderError(w, r, status)
				return
			}
		}
		next(w, r)
	}))
}

func methodNotAllowed(allow string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", allow)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// render executes a page into a buffer so a template error never produces a
// half-written 200.
func (h *Handler) render(w http.ResponseWriter, r *http.Request, status int, page string, data any) {
	if err := h.pages.Render(w, r, status, page, data); err != nil {
		h.fail(w, r, err)
	}
}

// fail logs err and renders the 500 page (unless the client went away). An
// identity.ErrForbidden means the actor is no longer an enabled admin (they
// lost the role mid-request): they get the 404 like any other non-admin.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if ui.ClientGone(r, err) {
		return
	}
	if errors.Is(err, identity.ErrForbidden) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	h.logger.ErrorContext(r.Context(), "admin request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	h.renderError(w, r, http.StatusInternalServerError)
}

func (h *Handler) renderNotFound(w http.ResponseWriter, r *http.Request) {
	h.renderError(w, r, http.StatusNotFound)
}

type errorPage struct {
	chrome
	Status  int
	Heading string
	Message string
}

var errorTexts = map[int][2]string{
	http.StatusBadRequest:            {"Bad request", "The form couldn’t be read. Go back and try again."},
	http.StatusForbidden:             {"Request refused", "Admin changes must be submitted from this site’s own pages."},
	http.StatusNotFound:              {"Not found", "There’s nothing at this address."},
	http.StatusRequestEntityTooLarge: {"Form too large", "The form sent more data than an admin form can hold."},
	http.StatusInternalServerError:   {"Something went wrong", "The server hit an error. It has been logged; try again in a moment."},
}

// renderError renders the error page for status.
func (h *Handler) renderError(w http.ResponseWriter, r *http.Request, status int) {
	text, ok := errorTexts[status]
	if !ok {
		text = [2]string{http.StatusText(status), ""}
	}
	data := errorPage{chrome: h.chrome(text[0]), Status: status, Heading: text[0], Message: text[1]}
	if err := h.pages.Render(w, r, status, "error", data); err != nil {
		h.logger.ErrorContext(r.Context(), "admin error page failed", "err", err)
		http.Error(w, http.StatusText(status), status)
	}
}

// redirect sends a 303 to target (a path built by this package).
func redirect(w http.ResponseWriter, r *http.Request, target string) {
	http.Redirect(w, r, target, http.StatusSeeOther)
}
