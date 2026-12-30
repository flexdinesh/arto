// Package authn is the HTTP side of identity shared by every adapter: it
// resolves the session cookie into the request's user, sets and clears that cookie, and holds the request checks
// (same-origin, safe redirects) that sign-in flows and mutations rely on.
package authn

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/flexdinesh/arto/internal/identity"
)

// Options configures an Authn.
type Options struct {
	// Secure marks the session cookie Secure and uses the __Host- name. Set
	// it when the site is served over https.
	Secure bool
	// CookieNamespace isolates instances sharing a browser hostname.
	CookieNamespace string
	// TrustedProxies are the peers whose X-Forwarded-For ClientAddr reads.
	TrustedProxies []netip.Prefix
	Logger         *slog.Logger
}

// Authn resolves sessions for HTTP requests.
type Authn struct {
	identity  *identity.Service
	secure    bool
	namespace string
	proxies   []netip.Prefix
	logger    *slog.Logger
}

func New(svc *identity.Service, opts Options) *Authn {
	a := &Authn{identity: svc, secure: opts.Secure, namespace: opts.CookieNamespace, proxies: opts.TrustedProxies, logger: opts.Logger}
	if a.logger == nil {
		a.logger = slog.New(slog.DiscardHandler)
	}
	return a
}

// ClientAddr is the address a request came from: the connection's peer, or,
// when that is a trusted proxy, the last X-Forwarded-For entry that is not
// one. Entries before it are the client's own claim and are never read.
// It is the zero Addr when the peer has none (a Unix socket).
func (a *Authn) ClientAddr(r *http.Request) netip.Addr {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	addr := peer.Addr().Unmap()
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && a.trustedProxy(addr); i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		addr = hop.Unmap()
	}
	return addr
}

func (a *Authn) trustedProxy(addr netip.Addr) bool {
	return slices.ContainsFunc(a.proxies, func(p netip.Prefix) bool { return p.Contains(addr) })
}

// cookieName names the session cookie.
func (a *Authn) cookieName() string {
	return a.CookieName("session")
}

// CookieName names an instance's session or sign-in flow cookie.
func (a *Authn) CookieName(kind string) string {
	return CookieName(kind, a.namespace, a.secure)
}

// CookieName preserves legacy names when namespace is empty. Namespace must
// contain only characters accepted in cookie names, validated by config.Load.
// Secure cookies retain the __Host- prefix and its browser protections.
func CookieName(kind, namespace string, secure bool) string {
	name := "arto_" + kind
	if namespace != "" {
		name += "_" + namespace
	}
	if secure {
		name = "__Host-" + name
	}
	return name
}

type ctxKey struct{}

// resolver looks the session up at most once per request, on first use, so
// requests that never ask for the user (static assets, health checks) cost
// no database work.
type resolver struct {
	once  sync.Once
	a     *Authn
	w     http.ResponseWriter
	r     *http.Request
	token string
	user  identity.User
	ok    bool
	// teamOnce resolves the team the request acts in on first use of Team.
	teamOnce sync.Once
	team     identity.Membership
	teamOK   bool
}

// resolveTeam looks up the team the signed-in user acts in (see Team):
// missing (teamless, not a member) reads as none, other errors log and read
// as none.
func (rv *resolver) resolveTeam(ctx context.Context) {
	m, err := rv.lookupTeam(ctx)
	if err != nil {
		if !errors.Is(err, identity.ErrNotFound) && ctx.Err() == nil {
			rv.a.logger.ErrorContext(ctx, "resolve team", "err", err)
		}
		return
	}
	rv.team, rv.teamOK = m, true
}

func (rv *resolver) lookupTeam(ctx context.Context) (identity.Membership, error) {
	id := rv.a.identity
	if !id.TeamsEnabled() {
		t, err := id.InstallationTeam(ctx)
		if err != nil {
			return identity.Membership{}, err
		}
		return id.MembershipByTeam(ctx, rv.user.ID, t.ID)
	}
	if slug, ok := ctx.Value(teamSlugKey{}).(string); ok {
		if !identity.ValidTeamSlug(slug) {
			return identity.Membership{}, identity.ErrNotFound
		}
		return id.MembershipBySlug(ctx, rv.user.ID, slug)
	}
	// The cookie only picks which membership to look up; MembershipByTeam
	// checks it again.
	if c, err := rv.r.Cookie(rv.a.CookieName(teamCookieKind)); err == nil && c.Value != "" {
		m, err := id.MembershipByTeam(ctx, rv.user.ID, c.Value)
		if err == nil {
			return m, nil
		}
		if !errors.Is(err, identity.ErrNotFound) {
			return identity.Membership{}, err
		}
	}
	ms, err := id.Memberships(ctx, rv.user.ID)
	if err != nil {
		return identity.Membership{}, err
	}
	if len(ms) == 0 {
		return identity.Membership{}, identity.ErrNotFound
	}
	return ms[0], nil
}

func (rv *resolver) resolve() {
	if rv.token == "" {
		return
	}
	u, err := rv.a.identity.Authenticate(rv.r.Context(), rv.token)
	if err != nil {
		if !errors.Is(err, identity.ErrNotFound) {
			rv.a.logger.ErrorContext(rv.r.Context(), "authenticate session", "err", err)
			return
		}
		rv.a.ClearSession(rv.w)
		return
	}
	rv.user, rv.ok = u, true
}

// Middleware makes the session's user available to handlers through User.
func (a *Authn) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rv := &resolver{a: a, w: w}
		if c, err := r.Cookie(a.cookieName()); err == nil {
			rv.token = c.Value
		}
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, rv))
		rv.r = r
		next.ServeHTTP(w, r)
	})
}

type localOwnerKey struct{}

// localOwner is the trusted local owner and its team membership.
type localOwner struct {
	user identity.User
	team identity.Membership
}

// WithLocalOwner binds the persisted owner and its membership of the
// installation team to a request from the trusted local listener. It
// supplies no session and must not be used on a TCP listener.
func WithLocalOwner(ctx context.Context, user identity.User, team identity.Membership) context.Context {
	return context.WithValue(ctx, localOwnerKey{}, localOwner{user: user, team: team})
}

// User returns the authenticated session user or the trusted local owner.
func User(ctx context.Context) (identity.User, bool) {
	if o, ok := ctx.Value(localOwnerKey{}).(localOwner); ok {
		return o.user, o.user.ID != ""
	}
	rv, ok := ctx.Value(ctxKey{}).(*resolver)
	if !ok {
		return identity.User{}, false
	}
	rv.once.Do(rv.resolve)
	return rv.user, rv.ok
}

type teamSlugKey struct{}

// teamCookieKind names the last-team cookie (CookieName).
const teamCookieKind = "team"

// teamCookieAge keeps the last team for 400 days, the browsers' cap.
const teamCookieAge = 400 * 24 * time.Hour

// WithTeamSlug marks ctx as a /t/{slug}/ request: Team then answers only
// the signed-in user's membership of the team with that slug, never the
// last-team cookie. Call it before the request's first Team.
func WithTeamSlug(ctx context.Context, slug string) context.Context {
	return context.WithValue(ctx, teamSlugKey{}, slug)
}

// Team returns the team the request acts in, resolved lazily once per
// request: the local owner's team; with teams off, the session user's
// membership of the installation team; with teams on, on a WithTeamSlug
// request their membership of that slug's team, elsewhere the team of the
// last-team cookie (RememberTeam) if they still belong to it, else their
// first team by name. A teamless user, a non-member of the slug, anyone
// signed out and a failed lookup get false. Adapters never take a team id
// from request parameters; the domain re-checks membership in SQL.
func Team(ctx context.Context) (identity.Membership, bool) {
	if o, ok := ctx.Value(localOwnerKey{}).(localOwner); ok {
		return o.team, o.user.ID != "" && o.team.Team.ID != ""
	}
	rv, ok := ctx.Value(ctxKey{}).(*resolver)
	if !ok {
		return identity.Membership{}, false
	}
	if _, ok := User(ctx); !ok {
		return identity.Membership{}, false
	}
	rv.teamOnce.Do(func() { rv.resolveTeam(ctx) })
	return rv.team, rv.teamOK
}

// RememberTeam sets the last-team cookie to teamID (a team id, checked by
// membership on every read) unless the request already carries it. The
// cookie is named and secured like the session cookie; logout keeps it.
func RememberTeam(w http.ResponseWriter, r *http.Request, teamID string) {
	rv, ok := r.Context().Value(ctxKey{}).(*resolver)
	if !ok || teamID == "" {
		return
	}
	name := rv.a.CookieName(teamCookieKind)
	if c, err := r.Cookie(name); err == nil && c.Value == teamID {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    teamID,
		Path:     "/",
		MaxAge:   int(teamCookieAge / time.Second),
		HttpOnly: true,
		Secure:   rv.a.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// SessionToken returns the raw session token of the request, if any.
func SessionToken(ctx context.Context) string {
	if rv, ok := ctx.Value(ctxKey{}).(*resolver); ok {
		return rv.token
	}
	return ""
}

// SessionKey returns the stored key of the request's authenticated session
// (identity.SessionKey), or nil when the request has no signed-in user.
func SessionKey(ctx context.Context) []byte {
	if _, ok := User(ctx); !ok {
		return nil
	}
	return identity.SessionKey(SessionToken(ctx))
}

// SetSession sets the session cookie.
func (a *Authn) SetSession(w http.ResponseWriter, s identity.Session) {
	http.SetCookie(w, &http.Cookie{
		Name:     a.cookieName(),
		Value:    s.Token,
		Path:     "/",
		Expires:  s.ExpiresAt,
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearSession deletes the session cookie.
func (a *Authn) ClearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     a.cookieName(),
		Path:     "/",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// SameOrigin reports whether a state-changing request may proceed: a present
// Sec-Fetch-Site must be same-origin or none (user typed/bookmarked), and a
// present Origin must name the request's host. Requests with neither header
// (non-browser clients) are allowed; browsers always send at least one on
// cross-site POSTs.
func SameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}

// SafeNext returns next if it is a local path on this site, else "/".
func SafeNext(next string) string {
	if next == "" || next[0] != '/' || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return next
}

// LoginRedirect sends the client to the login page, returning here after.
func LoginRedirect(w http.ResponseWriter, r *http.Request) {
	target := "/login"
	if next := r.URL.RequestURI(); next != "/" && r.Method == http.MethodGet {
		target += "?next=" + url.QueryEscape(next)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
