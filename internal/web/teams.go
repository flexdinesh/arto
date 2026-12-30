package web

import (
	"net/http"
	"net/url"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
)

// Team pages (deployed with [teams] enabled only). Each team's library,
// search and media live under /t/{slug}/, where {slug} is the team's slug
// and authn.Team answers only the signed-in user's membership of it: an
// unknown slug and a team the user is not in get the same not-found page.
// The plain paths ("/", "/media") redirect into the current team (the last
// one visited, else the first by name). With teams off every /t/ path answers
// like a path no handler claims.

func (h *Handler) registerTeams(mux *http.ServeMux) {
	mux.Handle("GET /t/{slug}/{$}", secure(h.requireTeam(h.library)))
	mux.Handle("GET /t/{slug}/search", secure(h.requireTeam(h.search)))
	mux.Handle("GET /t/{slug}/groups/new", secure(h.requireTeam(h.newGroup)))
	mux.Handle("GET /t/{slug}/media", secure(h.requireTeam(h.mediaList)))
	mux.Handle("GET /t/{slug}/media/{id}/view", secure(h.requireTeam(h.mediaView)))
	mux.Handle("POST /t/{slug}/media/{id}/delete", secure(h.requireTeamAction(h.deleteMedia)))
	mux.Handle("GET /t/{slug}/media/{id}/delete", secure(methodNotAllowed("POST")))
}

// teamRoot is team m's library path, the root of its pages.
func teamRoot(m identity.Membership) string {
	return "/t/" + url.PathEscape(m.Team.Slug) + "/"
}

// slugTeam resolves the request's /t/{slug}/ team: ok false when
// teams are off, the slug is invalid or the user is not a member of it.
func (h *Handler) slugTeam(r *http.Request) (*http.Request, identity.Membership, bool) {
	slug := r.PathValue("slug")
	if !h.teamsOn() || !identity.ValidTeamSlug(slug) {
		return r, identity.Membership{}, false
	}
	r = r.WithContext(authn.WithTeamSlug(r.Context(), slug))
	m, ok := authn.Team(r.Context())
	return r, m, ok
}

// requireTeam serves fn to a signed-in member of the /t/{slug}/ team and
// remembers it as their current team. Anyone signed out is sent to log in;
// with teams off, for an unknown slug or a team they are not in, a
// signed-in user gets the not-found page.
func (h *Handler) requireTeam(fn teamHandler) http.Handler {
	return h.requirePage(func(w http.ResponseWriter, r *http.Request, userID string) {
		r, m, ok := h.slugTeam(r)
		if !ok {
			h.renderError(w, r, http.StatusNotFound)
			return
		}
		authn.RememberTeam(w, r, m.Team.ID)
		fn(w, r, posts.Actor{UserID: userID, TeamID: m.Team.ID}, m)
	})
}

// requireTeamAction is requireTeam for a state-changing POST from this site.
func (h *Handler) requireTeamAction(fn teamHandler) http.Handler {
	return h.requireAction(func(w http.ResponseWriter, r *http.Request, userID string) {
		r, m, ok := h.slugTeam(r)
		if !ok {
			h.renderError(w, r, http.StatusNotFound)
			return
		}
		fn(w, r, posts.Actor{UserID: userID, TeamID: m.Team.ID}, m)
	})
}

// plainPage serves a plain path ("" for the library, "media"): with teams
// on a 303 to the same page of the current team, keeping the query;
// otherwise fn in the installation team.
func (h *Handler) plainPage(sub string, fn teamHandler) ownerHandler {
	in := h.inTeam(fn)
	return func(w http.ResponseWriter, r *http.Request, userID string) {
		if !h.teamsOn() {
			in(w, r, userID)
			return
		}
		m, ok := authn.Team(r.Context())
		if !ok {
			h.teamless(w, r)
			return
		}
		target := teamRoot(m) + sub
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		redirect(w, r, target)
	}
}

// plainAction serves a POST on a plain path only while teams are off; with
// teams on only the team paths take changes.
func (h *Handler) plainAction(fn teamHandler) ownerHandler {
	in := h.inTeam(fn)
	return func(w http.ResponseWriter, r *http.Request, userID string) {
		if h.teamsOn() {
			h.renderError(w, r, http.StatusNotFound)
			return
		}
		in(w, r, userID)
	}
}

// homePath is where m's pages start: the team root with teams on, else "/".
func (h *Handler) homePath(m *identity.Membership) string {
	if m == nil || !h.teamsOn() {
		return "/"
	}
	return teamRoot(*m)
}

// scope is the library's default scope: everything the member reads in the
// team with teams on; only their own work with teams off (ADR 0042).
func (h *Handler) scope() posts.Scope {
	if h.teamsOn() {
		return posts.ScopeTeam
	}
	return posts.ScopeMine
}
