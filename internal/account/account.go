// Package account serves the pages people use to get into and manage their
// own account: logging in with Google or an email and password; logout;
// joining a team through an invitation, which is also the only way to sign
// up (/signup sends old invite links there); and settings (profile,
// personas, connected apps, notifications) and team settings under
// /t/{slug}/settings. Identity enforces the
// signup settings; the pages only ask its snapshot what to offer. It is an
// HTTP adapter over identity; the signed in user comes from authn.User, so
// the app must wrap the mux in authn.Middleware.
package account

import (
	"context"
	"embed"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/agentsetup"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/google"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/notify"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

//go:embed templates/*.html
var templateFS embed.FS

// Options configures a Handler.
type Options struct {
	Identity *identity.Service
	Auth     *authn.Authn
	// Posts backs the persona and post settings.
	Posts *posts.Service
	// Notify backs the notification settings; PushPublicKey is its VAPID
	// public key, which browsers subscribe with.
	Notify        *notify.Service
	PushPublicKey string
	// Onboarding creates accounts at signup together with their default
	// content. Required.
	Onboarding *onboarding.Service
	// Google runs Google sign-up and sign-in; nil when it is not configured
	// (then only password accounts can sign in).
	Google GoogleAuth
	// Site names the pages; BaseURL builds the MCP endpoint shown with a new
	// token.
	Site   ui.Site
	Logger *slog.Logger
	// Now is the clock for connection expiry display; time.Now if nil.
	Now func() time.Time
	// CLI is the local installation's command ("arto" or "arto-dev"),
	// shown in the local agent setup page; "arto" if empty. RegisterLocal
	// only.
	CLI string
}

// GoogleAuth is the Google sign-in flow (google.Client; a fake in tests).
type GoogleAuth interface {
	AuthCodeURL(state, verifier string) string
	Exchange(ctx context.Context, code, verifier string) (google.Profile, error)
}

// Handler serves the account pages.
type Handler struct {
	identity *identity.Service
	google   GoogleAuth
	auth     *authn.Authn
	posts    *posts.Service
	notify   *notify.Service
	pushKey  string
	onboard  *onboarding.Service
	site     ui.Site
	logger   *slog.Logger
	now      func() time.Time
	pages    *ui.Pages
	local    bool
	cli      string
}

const (
	// maxFormBytes caps account form bodies; the largest legitimate form
	// is a few hundred bytes.
	maxFormBytes = 8 << 10
	// maxPersonaFormBytes fits a 2,000-character brief even when every
	// character is multi-byte and percent-encoded.
	maxPersonaFormBytes = 32 << 10
)

// contentSecurityPolicy allows only same-origin scripts, styles, images and
// fonts. Account pages embed nothing from other hosts.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; " +
	"img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; " +
	"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// New parses the embedded templates and returns a Handler. It panics if a
// template is malformed, which is a programming error caught by tests.
func New(opts Options) *Handler {
	if opts.Onboarding == nil {
		panic("account: Options.Onboarding is required")
	}
	if opts.Notify == nil {
		panic("account: Options.Notify is required")
	}
	return newHandler(opts)
}

func newHandler(opts Options) *Handler {
	h := &Handler{
		identity: opts.Identity,
		google:   opts.Google,
		auth:     opts.Auth,
		posts:    opts.Posts,
		notify:   opts.Notify,
		pushKey:  opts.PushPublicKey,
		onboard:  opts.Onboarding,
		site:     opts.Site.WithDefaults(),
		logger:   opts.Logger,
		now:      opts.Now,
		pages:    ui.MustParsePages(templateFS, "templates", nil, "templates/layout.html"),
		cli:      opts.CLI,
	}
	if h.cli == "" {
		h.cli = agentsetup.StableCLI
	}
	if h.now == nil {
		h.now = time.Now
	}
	if h.logger == nil {
		h.logger = slog.New(slog.DiscardHandler)
	}
	return h
}

// Register mounts the account routes on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	h.registerProfileSPA(mux)
	h.registerTeamSPA(mux)
	h.registerNotificationSPA(mux, nil)
	handle := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, h.wrap(fn, maxFormBytes)) }

	handle("GET /signup", h.signupForm)
	handle("GET /login", h.loginForm)
	handle("POST /login", h.login)
	handle("GET /auth/google", h.googleStart)
	handle("GET /auth/google/callback", h.googleCallback)
	handle("POST /logout", h.logout)
	h.registerJoin(handle)
	h.registerTeams(handle)
	handle("GET /set-password", h.setPasswordForm)
	handle("POST /set-password", h.setPassword)
	handle("GET /settings", h.settings)
	handle("POST /settings/profile", h.updateProfile)
	handle("POST /settings/posts", h.updatePosts)
	handle("POST /settings/password", h.changePassword)
	h.registerPersonas(mux)
	handle("GET /settings/connections", h.connections)
	handle("POST /settings/connections/{id}/revoke", h.revokeConnection)
	handle("GET /settings/notifications", h.notifications)
	handleJSON := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, h.wrap(fn, maxSubscriptionBytes)) }
	handleJSON("POST /settings/notifications/subscription", h.subscribe)
	handleJSON("POST /settings/notifications/subscription/delete", h.unsubscribe)
	handleJSON("POST /settings/notifications/test", h.testNotification)
	handle("POST /settings/notifications/devices/{id}/remove", h.removeDevice)
	// GET on a POST-only path would otherwise fall through to the site 404.
	// With teams on, the default visibility lives in each team's settings.
	handle("GET /settings/posts", func(w http.ResponseWriter, r *http.Request) {
		if h.teamsEnabled() {
			h.renderError(w, r, http.StatusNotFound)
			return
		}
		methodNotAllowed("POST")(w, r)
	})
	for _, p := range []string{
		"/logout", "/settings/profile", "/settings/password",
		"/settings/connections/{id}/revoke",
		"/settings/notifications/subscription", "/settings/notifications/subscription/delete",
		"/settings/notifications/test", "/settings/notifications/devices/{id}/remove",
	} {
		handle("GET "+p, methodNotAllowed("POST"))
	}
}

// wrap sets the account response headers, rejects cross-site mutations and
// caps form bodies at limit bytes.
func (h *Handler) wrap(next http.HandlerFunc, limit int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", "no-store")
		hd.Set("X-Robots-Tag", "noindex")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "same-origin")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Content-Security-Policy", contentSecurityPolicy)
		if r.URL.Path == "/settings" || strings.HasPrefix(r.URL.Path, "/settings/") {
			if u, ok := authn.User(r.Context()); ok && h.operatorOnly(r, u) {
				h.renderError(w, r, http.StatusNotFound)
				return
			}
		}
		if h.local {
			if _, ok := authn.User(r.Context()); !ok {
				h.renderError(w, r, http.StatusNotFound)
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !authn.SameOrigin(r) {
				h.renderError(w, r, http.StatusForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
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
	})
}

func methodNotAllowed(allow string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", allow)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// chrome is the data the layout of the signed-out pages, messages and errors
// needs: one centred auth card.
type chrome struct {
	Title   string
	Site    ui.Site
	Local   bool
	Preview *linkpreview.Meta // the site's link preview, on sign-in pages only
}

func (h *Handler) chrome(title string) chrome {
	return chrome{Title: title, Site: h.site, Local: h.local}
}

// preview is the site as link previews describe it.
func (h *Handler) preview() linkpreview.Site {
	return linkpreview.Site{Name: h.site.Name, Description: h.site.Description, BaseURL: h.site.BaseURL}
}

// siteChrome is the chrome of a sign-in page at pagePath: a private or
// unknown link a signed-out visitor follows lands there, so it unfurls as
// the site card, which names nothing but the site.
func (h *Handler) siteChrome(title, pagePath string) chrome {
	c := h.chrome(title)
	m := linkpreview.SiteMeta(h.preview(), pagePath)
	c.Preview = &m
	return c
}

// render executes a page into a buffer so a template error never produces a
// half-written response.
func (h *Handler) render(w http.ResponseWriter, r *http.Request, status int, page string, data any) {
	if err := h.pages.Render(w, r, status, page, data); err != nil {
		h.fail(w, r, err)
	}
}

// fail logs err and renders the 500 page (unless the client went away).
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if ui.ClientGone(r, err) {
		return
	}
	path := r.URL.Path
	if strings.HasPrefix(path, "/join/") {
		// The path holds a team invitation token.
		path = r.Pattern
	}
	h.logger.ErrorContext(r.Context(), "account request failed", "method", r.Method, "path", path, "err", err)
	h.renderError(w, r, http.StatusInternalServerError)
}

type errorPage struct {
	chrome
	Status  int
	Heading string
	Message string
}

var errorTexts = map[int][2]string{
	http.StatusBadRequest:            {"Bad request", "The form couldn’t be read. Go back and try again."},
	http.StatusForbidden:             {"Request refused", "Account forms must be submitted from this site’s own pages."},
	http.StatusNotFound:              {"Not found", "There’s nothing at this address."},
	http.StatusRequestEntityTooLarge: {"Form too large", "The form sent more data than an account form can hold."},
	http.StatusInternalServerError:   {"Something went wrong", "The server hit an error. It has been logged; try again in a moment."},
}

// renderError renders the account error page for status.
func (h *Handler) renderError(w http.ResponseWriter, r *http.Request, status int) {
	text, ok := errorTexts[status]
	if !ok {
		text = [2]string{http.StatusText(status), ""}
	}
	data := errorPage{chrome: h.chrome(text[0]), Status: status, Heading: text[0], Message: text[1]}
	if err := h.pages.Render(w, r, status, "error", data); err != nil {
		h.logger.ErrorContext(r.Context(), "account error page failed", "err", err)
		http.Error(w, http.StatusText(status), status)
	}
}

type messagePage struct {
	chrome
	Heading  string
	Message  string
	LinkHref string
	LinkText string
}

// renderMessage renders a short explanatory page (signup closed, invalid
// invite, disabled account) with one way out.
func (h *Handler) renderMessage(w http.ResponseWriter, r *http.Request, status int, heading, message, href, linkText string) {
	h.render(w, r, status, "message", messagePage{
		chrome: h.chrome(heading), Heading: heading, Message: message, LinkHref: href, LinkText: linkText,
	})
}

// redirect sends a 303 to target (a local path built by this package or
// sanitized by authn.SafeNext).
func redirect(w http.ResponseWriter, r *http.Request, target string) {
	http.Redirect(w, r, target, http.StatusSeeOther)
}
