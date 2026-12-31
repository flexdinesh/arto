// Package web is the arto app: the signed-in user's artifacts library, media
// and each artifact's page (/p/…) with its author's controls (publish,
// visibility, delete, revisions) and its focus view; link preview cards and
// robots.txt. With [teams] off (and locally) the library and media live at
// "/" and "/media" and list only the user's own work in the installation
// team. With [teams] enabled they live under /t/{slug}/ per team, list
// everything the member reads there (authn.Team resolves the slug), and the
// plain paths redirect into the current team. Library and media need a
// session (see internal/authn) and every query is scoped to that user in
// that team. Artifact pages do not: a published link post is readable by
// anyone with its link, the only way in to another team's artifacts. Go
// renders anonymous pages and the fallback with html/template. The signed-in
// and local app uses React by default.
// State-changing POSTs are guarded against cross-site submission
// (authn.SameOrigin).
package web

import (
	"embed"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/ogimage"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

//go:embed templates
var templateFS embed.FS

// Options configures a Handler. Posts, Media and Identity are required; a
// nil Logger discards logs. OpenAIAppsChallenge,
// when set, is served as plain text at /.well-known/openai-apps-challenge
// (OpenAI plugin domain check). An https Site.BaseURL marks cookies Secure.
type Options struct {
	Posts               *posts.Service
	Media               *media.Service
	Identity            *identity.Service
	Site                ui.Site
	OpenAIAppsChallenge string
	Logger              *slog.Logger
}

// Handler serves the app pages. Create it with New and mount it with Register.
type Handler struct {
	posts       *posts.Service
	media       *media.Service
	identity    *identity.Service
	site        ui.Site
	challenge   string
	localScheme string
	logger      *slog.Logger
	pages       *ui.Pages
	cards       cardRenderer
	// siteCardPNG renders the site card once.
	siteCardPNG func() ([]byte, error)
}

// contentSecurityPolicy allows only same-origin scripts, stylesheets and fonts.
// Images may come from anywhere over http(s) because posts can embed external
// images. Inline styles are allowed because diagrams (SVGs compiled by Ondine
// into post HTML) carry style attributes; scripts stay same-origin.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' https: http: data:; font-src 'self'; connect-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'; frame-src 'self'"

// New parses the embedded templates and returns a Handler. It panics if the
// templates do not parse, which is a build defect rather than a runtime error.
func New(opts Options) *Handler {
	h := &Handler{
		posts:     opts.Posts,
		media:     opts.Media,
		identity:  opts.Identity,
		site:      opts.Site.WithDefaults(),
		challenge: opts.OpenAIAppsChallenge,
		logger:    opts.Logger,
		pages:     ui.MustParsePages(templateFS, "templates", funcs(), "templates/layout.html", "templates/partials.html"),
	}
	if h.logger == nil {
		h.logger = slog.New(slog.DiscardHandler)
	}
	h.siteCardPNG = sync.OnceValues(func() ([]byte, error) { return ogimage.Render(linkpreview.SiteCard(h.preview())) })
	return h
}

// Register mounts the app routes on mux, including a catch-all "/" that
// renders the not-found page for any path no other handler claims. Every
// route but robots.txt, the OpenAI challenge and shared artifact reads
// requires a signed-in user.
func (h *Handler) Register(mux *http.ServeMux) {
	h.registerContent(mux)
	mux.Handle("GET /{$}", secure(h.requirePage(h.plainPage("", h.library))))
	mux.Handle("POST /p/{id}/visibility", secure(h.requireAction(h.setVisibility)))
	mux.Handle("GET /p/{id}/visibility", secure(methodNotAllowed("POST")))
	h.registerTeams(mux)
	mux.Handle("GET /robots.txt", secure(http.HandlerFunc(robots)))
	mux.Handle("GET /.well-known/openai-apps-challenge", secure(http.HandlerFunc(h.openAIAppsChallenge)))
	h.registerCards(mux)
	mux.Handle("/", h.NotFound())
}

// RegisterLocal mounts the library, reader and owner actions on the private
// service. It expects the local owner in the request context.
func RegisterLocal(mux *http.ServeMux, opts Options, scheme string) {
	h := New(opts)
	h.localScheme = scheme
	h.registerContent(mux)
	mux.Handle("GET /{$}", secure(h.requirePage(h.inTeam(h.library))))
	// The artifact's GET slug pattern would otherwise make this a 405.
	mux.Handle("POST /p/{id}/visibility", http.NotFoundHandler())
}

func (h *Handler) local() bool { return h.localScheme != "" }

func (h *Handler) registerContent(mux *http.ServeMux) {
	h.registerSPA(mux)
	page := func(pattern string, fn ownerHandler) { mux.Handle(pattern, secure(h.requirePage(fn))) }
	action := func(pattern string, fn ownerHandler) { mux.Handle(pattern, secure(h.requireAction(fn))) }
	page("GET /groups/new", h.plainPage("groups/new", h.newGroup))
	page("GET /search", h.plainPage("search", h.search))
	for _, path := range []string{"/c/{id}", "/s/{id}"} {
		mux.Handle("GET "+path, secure(http.HandlerFunc(h.groupPage)))
	}
	mux.Handle("GET /p/{id}", secure(http.HandlerFunc(h.postPage)))
	mux.Handle("GET /p/{id}/{slug}", secure(http.HandlerFunc(h.postPage)))
	page("GET /p/{id}/revisions/{version}", h.revision)
	page("GET /p/{id}/revisions/{version}/diff", h.revisionDiff)
	page("GET /p/{id}/metadata/edit", h.editMetadata)
	page("GET /p/{id}/add-to", h.addTo)
	action("POST /p/{id}/status", h.setStatus)
	action("POST /p/{id}/archive", h.archivePost)
	action("POST /p/{id}/delete", h.deletePost)
	mux.Handle("GET /_/artifacts/{id}", secure(http.HandlerFunc(h.artifactDocument)))
	mux.Handle("GET /_/source/{id}", secure(h.sourceFile("")))
	mux.Handle("GET /_/md/{id}", secure(h.sourceFile(posts.FormatMarkdown)))
	mux.Handle("GET /_/mmd/{id}", secure(h.sourceFile(posts.FormatMermaid)))
	h.registerStoredFiles(mux)
	mux.Handle("GET /_/thumbs/{file}", secure(http.HandlerFunc(h.thumb)))
	mux.Handle("GET /media", secure(h.requirePage(h.plainPage("media", h.mediaList))))
	mux.Handle("GET /media/{id}/view", secure(h.requirePage(h.plainMediaView)))
	mux.Handle("POST /media/{id}/delete", secure(h.requireAction(h.plainAction(h.deleteMedia))))
	// GET on a POST-only path would otherwise fall through to the 404.
	mux.Handle("GET /media/{id}/delete", secure(methodNotAllowed("POST")))
	if !h.local() {
		mux.Handle("GET /p/{id}/status", secure(methodNotAllowed("POST")))
		mux.Handle("GET /p/{id}/archive", secure(methodNotAllowed("POST")))
		mux.Handle("GET /p/{id}/delete", secure(methodNotAllowed("POST")))
	}
}

// NotFound answers like a path no handler claims: signed-out visitors are
// sent to log in, signed-in users get the not-found page. The admin area
// uses it so non-admins cannot tell it exists.
func (h *Handler) NotFound() http.Handler {
	return secure(h.requirePage(func(w http.ResponseWriter, r *http.Request, _ string) {
		h.renderError(w, r, http.StatusNotFound)
	}))
}

// ownerHandler serves a request for the signed-in user ownerID.
type ownerHandler func(w http.ResponseWriter, r *http.Request, ownerID string)

// teamHandler serves a request for the signed-in user acting in team m
// (a.TeamID is m's id).
type teamHandler func(w http.ResponseWriter, r *http.Request, a posts.Actor, m identity.Membership)

// inTeam serves fn in the team the request acts in (authn.Team). A user in
// no team gets the not-found page, or Admin when they are an instance admin
// (the one place a teamless account may go).
func (h *Handler) inTeam(fn teamHandler) ownerHandler {
	return func(w http.ResponseWriter, r *http.Request, userID string) {
		m, ok := authn.Team(r.Context())
		if !ok {
			h.teamless(w, r)
			return
		}
		fn(w, r, posts.Actor{UserID: userID, TeamID: m.Team.ID}, m)
	}
}

// teamless answers a signed-in user with no team: Admin for an instance
// admin (deployed), else the not-found page.
func (h *Handler) teamless(w http.ResponseWriter, r *http.Request) {
	if u, _ := authn.User(r.Context()); !h.local() && u.IsAdmin() {
		redirect(w, r, "/admin")
		return
	}
	h.renderError(w, r, http.StatusNotFound)
}

// privateCache keeps one user's pages out of shared caches and history reuse.
const privateCache = "private, no-store"

// requirePage serves fn to the request owner, redirecting only in deployed mode.
func (h *Handler) requirePage(fn ownerHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", privateCache)
		u, ok := authn.User(r.Context())
		if !ok {
			// A session lookup cut short by a client that went away reads as
			// signed out; answer it with nothing.
			if r.Context().Err() != nil {
				return
			}
			if h.local() {
				h.renderError(w, r, http.StatusNotFound)
			} else {
				authn.LoginRedirect(w, r)
			}
			return
		}
		fn(w, r, u.ID)
	})
}

// requireAction serves a state-changing POST to a signed-in user submitting
// from this site; anyone signed out is sent to log in and a cross-site
// submission gets the 403 page.
func (h *Handler) requireAction(fn ownerHandler) http.Handler {
	return h.requirePage(func(w http.ResponseWriter, r *http.Request, ownerID string) {
		if !authn.SameOrigin(r) {
			h.renderError(w, r, http.StatusForbidden)
			return
		}
		fn(w, r, ownerID)
	})
}

func methodNotAllowed(allow string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", allow)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	})
}

func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		hd.Set("Content-Security-Policy", contentSecurityPolicy)
		hd.Set("X-Robots-Tag", "noindex")
		next.ServeHTTP(w, r)
	})
}

// robotsTxt lets link preview crawlers fetch what a shared link unfurls as:
// link posts, their card images and media, and the sign-in
// pages a private link lands on. Everything else stays disallowed, and every
// page is still noindex (meta and X-Robots-Tag), so nothing is indexed.
const robotsTxt = "User-agent: *\n" +
	"Allow: /p/\n" +
	"Allow: /og/\n" +
	"Allow: /media/\n" +
	"Allow: /static/\n" +
	"Allow: /login\n" +
	"Allow: /signup\n" +
	"Disallow: /\n"

func robots(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(robotsTxt))
}

// openAIAppsChallenge answers OpenAI's domain check with the configured
// token, or a plain 404 when none is set.
func (h *Handler) openAIAppsChallenge(w http.ResponseWriter, r *http.Request) {
	if h.challenge == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(h.challenge))
}

// render executes a full page into a buffer and writes it only on success;
// a template failure becomes the 500 page.
func (h *Handler) render(w http.ResponseWriter, r *http.Request, status int, page string, data any) {
	if err := h.pages.Render(w, r, status, page, data); err != nil {
		h.logger.ErrorContext(r.Context(), "render page", "page", page, "path", r.URL.Path, "err", err)
		if page == "error" {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		h.renderError(w, r, http.StatusInternalServerError)
	}
}

var errorPages = map[int]errorView{
	http.StatusBadRequest: {
		Code:    http.StatusBadRequest,
		Heading: "Bad request",
		Text:    "The request couldn’t be understood. Go back to your artifacts and try again.",
	},
	http.StatusForbidden: {
		Code:    http.StatusForbidden,
		Heading: "Request refused",
		Text:    "Changes must be submitted from this site’s own pages.",
	},
	http.StatusNotFound: {
		Code:    http.StatusNotFound,
		Heading: "Page not found",
		Text:    "There’s no artifact or page at this address. It may have been deleted, or the link was mistyped.",
	},
	http.StatusInternalServerError: {
		Code:    http.StatusInternalServerError,
		Heading: "Something went wrong",
		Text:    "The server hit an error while building this page. It has been logged. Try again in a moment.",
	},
}

func (h *Handler) renderError(w http.ResponseWriter, r *http.Request, status int) {
	v, ok := errorPages[status]
	if !ok {
		v = errorPages[http.StatusInternalServerError]
		status = http.StatusInternalServerError
	}
	v.base = h.newBase(r, v.Heading, "")
	h.render(w, r, status, "error", v)
}

// statusOf maps a domain error to an HTTP status, logging unexpected failures.
func (h *Handler) statusOf(r *http.Request, err error) int {
	var ve *posts.ValidationError
	switch {
	case errors.As(err, &ve):
		return http.StatusBadRequest
	case errors.Is(err, posts.ErrNotFound), errors.Is(err, identity.ErrNotFound):
		return http.StatusNotFound
	default:
		h.logger.ErrorContext(r.Context(), "reader request failed", "path", r.URL.Path, "err", err)
		return http.StatusInternalServerError
	}
}

// fail renders the error page for err, or nothing when the client is gone.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if ui.ClientGone(r, err) {
		return
	}
	h.renderError(w, r, h.statusOf(r, err))
}

func (h *Handler) failFragment(w http.ResponseWriter, r *http.Request, err error) {
	if ui.ClientGone(r, err) {
		return
	}
	fragmentError(w, h.statusOf(r, err))
}

func fragmentError(w http.ResponseWriter, status int) {
	w.Header().Set("Cache-Control", privateCache)
	http.Error(w, http.StatusText(status), status)
}

// documentBase supplies page metadata without querying the Go navigation.
func (h *Handler) documentBase(title, description string) base {
	full := h.site.Name
	if title != "" {
		full = title + " · " + h.site.Name
	}
	if description == "" {
		description = h.site.Description
	}
	return base{Site: h.site, Title: full, Description: description, Local: h.local(), Home: "/"}
}

// newBase is documentBase for a Go page: the signed-in user, or the login
// link back to this page.
func (h *Handler) newBase(r *http.Request, title, description string) base {
	b := h.documentBase(title, description)
	if u, ok := authn.User(r.Context()); ok {
		b.User = u
	} else if !b.Local {
		b.SignIn = "/login?next=" + url.QueryEscape(r.URL.RequestURI())
	}
	return b
}

// teamsOn reports whether teams are on: deployed with [teams] enabled.
// Off, no team route, switcher, scope or team choice exists.
func (h *Handler) teamsOn() bool {
	return !h.local() && h.identity != nil && h.identity.TeamsEnabled()
}
