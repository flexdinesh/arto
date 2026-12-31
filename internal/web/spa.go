package web

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"time"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

// The signed-in web API projects only display data. Keep its response types
// in sync with frontend/api/openapi.json. Empty lists always encode as [].
type spaSession struct {
	UserID       string    `json:"userId"`
	DisplayName  string    `json:"displayName"`
	Local        bool      `json:"local"`
	Admin        bool      `json:"admin"`
	TeamsEnabled bool      `json:"teamsEnabled"`
	Home         string    `json:"home"`
	Teams        []spaTeam `json:"teams"`
	TeamID       string    `json:"teamId"`
}

type spaTeam struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Slug  string `json:"slug"`
	Admin bool   `json:"admin"`
}

type spaEntry struct {
	ID         string       `json:"id"`
	Title      string       `json:"title"`
	Path       string       `json:"path"`
	Format     string       `json:"format"`
	Metric     string       `json:"metric"`
	UpdatedAt  time.Time    `json:"updatedAt"`
	Status     posts.Status `json:"status"`
	Archived   bool         `json:"archived"`
	Visibility string       `json:"visibility"`
	Author     string       `json:"author"`
	Summary    string       `json:"summary"`
	Cover      string       `json:"cover"`
	Groups     []spaPlace   `json:"groups"`
}

type spaGroup struct {
	Title string `json:"title"`
	Path  string `json:"path"`
}

// spaPlace is an entry's place in a group: its one-based part of a series, or
// zero in a collection, and how many artifacts there the viewer can read.
type spaPlace struct {
	spaGroup
	Part  int `json:"part"`
	Total int `json:"total"`
}

type spaFormatOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type spaLibrary struct {
	Items   []spaEntry        `json:"items"`
	Total   int               `json:"total"`
	Offset  int               `json:"offset"`
	Limit   int               `json:"limit"`
	Formats []spaFormatOption `json:"formats"`
	// ArchivedTotal counts the archived matches an empty result left out.
	ArchivedTotal int `json:"archivedTotal"`
}

type spaSearch struct {
	Items  []spaEntry `json:"items"`
	Groups []spaGroup `json:"groups"`
	Total  int        `json:"total"`
	// ArchivedTotal counts the archived matches an empty result left out.
	ArchivedTotal int `json:"archivedTotal"`
}

type spaRecent struct {
	Items []spaEntry `json:"items"`
}

// The first group is the current reading order. A collection has Part 0.
type spaReadingOrder struct {
	Groups []spaGroup `json:"groups"`
	Items  []spaGroup `json:"items"`
	Part   int        `json:"part"`
}

type spaArtifact struct {
	spaReader
	Order     *spaReadingOrder `json:"order,omitempty"`
	ID        string           `json:"id"`
	Title     string           `json:"title"`
	Path      string           `json:"path"`
	Format    string           `json:"format"`
	BodyHTML  string           `json:"bodyHtml"`
	Byline    string           `json:"byline"`
	UpdatedAt time.Time        `json:"updatedAt"`
	Status    posts.Status     `json:"status"`
	// ArchivedAt is absent for link readers, who are not told.
	ArchivedAt *time.Time `json:"archivedAt,omitempty"`
	Visibility string     `json:"visibility"`
	CanEdit    bool       `json:"canEdit"`
	CanDelete  bool       `json:"canDelete"`
	Home       string     `json:"home"`
	Version    int        `json:"version"`
	CopyURL    string     `json:"copyUrl"`
	Summary    string     `json:"summary"`
}

type spaError struct {
	Error string `json:"error"`
}

func (h *Handler) registerSPA(mux *http.ServeMux) {
	const prefix = "/_/api/v1/"
	handle := func(pattern string, fn func(http.ResponseWriter, *http.Request, identity.User)) {
		mux.Handle(pattern, secure(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", privateCache)
			if !authn.SameOrigin(r) {
				spaReject(w, http.StatusForbidden)
				return
			}
			u, ok := authn.User(r.Context())
			if !ok {
				spaReject(w, http.StatusUnauthorized)
				return
			}
			if r.Method == http.MethodPost {
				kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || kind != "application/x-www-form-urlencoded" {
					spaReject(w, http.StatusUnsupportedMediaType)
					return
				}
			}
			fn(w, r, u)
		})))
	}
	team := func(method, name string, fn func(http.ResponseWriter, *http.Request, posts.Actor)) {
		serve := func(w http.ResponseWriter, r *http.Request, u identity.User) {
			var m identity.Membership
			var ok bool
			if r.PathValue("slug") != "" {
				r, m, ok = h.slugTeam(r)
			} else if h.teamsOn() && r.Method == http.MethodPost {
				// Writes must name the team, never use another tab's last-team cookie.
				spaReject(w, http.StatusNotFound)
				return
			} else {
				m, ok = authn.Team(r.Context())
			}
			if !ok {
				spaReject(w, http.StatusNotFound)
				return
			}
			fn(w, r, posts.Actor{UserID: u.ID, TeamID: m.Team.ID})
		}
		handle(method+" "+prefix+name, serve)
		handle(method+" /t/{slug}"+prefix+name, serve)
	}
	handle("GET "+prefix+"session", h.spaSession)
	team("GET", "library", h.spaLibrary)
	team("GET", "search", h.spaSearch)
	team("GET", "recent", h.spaRecent)
	team("GET", "media", h.spaMedia)
	team("GET", "media/{id}", h.spaMediaView)
	team("GET", "groups", h.spaGroups)
	handle("GET "+prefix+"artifacts/{id}", h.spaArtifact)
	handle("GET "+prefix+"artifacts/{id}/source", h.spaSource)
	handle("GET "+prefix+"artifacts/{id}/details", h.spaDetails)
	handle("GET "+prefix+"artifacts/{id}/revisions/{version}", h.spaRevision)
	handle("GET "+prefix+"artifacts/{id}/revisions/{version}/diff", h.spaRevisionDiff)
	for _, method := range []string{"GET", "POST"} {
		team(method, "groups/new", h.spaNewGroup)
		handle(method+" "+prefix+"groups/{id}", h.spaGroup)
		handle(method+" "+prefix+"artifacts/{id}/metadata", h.spaMetadata)
		handle(method+" "+prefix+"artifacts/{id}/add-to", h.spaAddTo)
	}
}

func spaReject(w http.ResponseWriter, status int) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(spaError{Error: http.StatusText(status)})
}

func (h *Handler) spaFail(w http.ResponseWriter, r *http.Request, err error) {
	if !ui.ClientGone(r, err) {
		spaReject(w, h.fileStatus(r, err))
	}
}

func (h *Handler) spaSession(w http.ResponseWriter, r *http.Request, u identity.User) {
	v := spaSession{
		UserID: u.ID, DisplayName: u.DisplayName, Local: h.local(), Admin: !h.local() && u.IsAdmin(),
		TeamsEnabled: h.teamsOn(), Teams: []spaTeam{},
	}
	q := r.URL.Query()
	if q.Has("slug") {
		slug := q.Get("slug")
		if !v.TeamsEnabled || !identity.ValidTeamSlug(slug) {
			spaReject(w, http.StatusNotFound)
			return
		}
		r = r.WithContext(authn.WithTeamSlug(r.Context(), slug))
	}
	m, ok := authn.Team(r.Context())
	switch {
	case ok:
		v.TeamID, v.Home = m.Team.ID, h.homePath(&m)
	case v.Admin && !q.Has("slug"):
		v.Home = "/admin"
	default:
		spaReject(w, http.StatusNotFound)
		return
	}
	if v.TeamsEnabled {
		ms, err := h.identity.Memberships(r.Context(), u.ID)
		if err != nil {
			h.spaFail(w, r, err)
			return
		}
		for _, member := range ms {
			t := member.Team
			v.Teams = append(v.Teams, spaTeam{ID: t.ID, Name: t.Name, Slug: t.Slug, Admin: member.IsAdmin()})
		}
		if q.Has("slug") {
			authn.RememberTeam(w, r, m.Team.ID)
		}
	}
	_ = json.NewEncoder(w).Encode(v)
}

// Only library rows show authors, group membership and native thumbnails.
// Search and recent use the same wire shape without them.
func (h *Handler) spaEntries(list []posts.Post, viewer string, in map[string][]posts.GroupRef) []spaEntry {
	out := make([]spaEntry, 0, len(list))
	b := base{Teams: h.teamsOn()}
	for _, p := range list {
		e := spaEntry{
			ID: p.ID, Title: label(p), Path: postURL(p), Format: formatName(p.Format),
			Metric: artifactMetric(p), UpdatedAt: p.UpdatedAt, Status: p.Status, Archived: p.IsArchived(),
			Visibility: b.Vis(p.Visibility, "").Kind, Summary: artifactSummary(p),
			Cover: gridCover(p.CoverImageURL), Groups: []spaPlace{},
		}
		if in != nil {
			if p.AuthorID != viewer {
				e.Author = p.AuthorName
			}
			if e.Cover == "" || p.Format == posts.FormatImage {
				e.Cover = h.nativeThumbPath(p)
			}
			for _, g := range in[p.ID] {
				e.Groups = append(e.Groups, spaPlace{spaGroup{Title: g.Title, Path: g.Path()}, g.Part, g.Total})
			}
		}
		out = append(out, e)
	}
	return out
}

// listArtifacts returns q's page. When nothing matches and q leaves archived
// artifacts out, it also counts the archived matches so the reader can be told.
func (h *Handler) listArtifacts(ctx context.Context, q posts.AdminQuery) (posts.AdminPage, int, error) {
	page, err := h.posts.ListMetadata(ctx, q)
	if err != nil || page.Total > 0 || q.Archived != "" {
		return page, 0, err
	}
	q.Archived, q.Offset, q.Limit = posts.ArchivedOnly, 0, 1
	archived, err := h.posts.ListMetadata(ctx, q)
	return page, archived.Total, err
}

func (h *Handler) spaLibrary(w http.ResponseWriter, r *http.Request, a posts.Actor) {
	f, ok := parseLibraryFilter(r.URL.Query())
	if !ok || f.Kind != "" { // Collections and series still use their HTML lists.
		spaReject(w, http.StatusBadRequest)
		return
	}
	if h.local() || (!h.teamsOn() && f.Visibility == string(posts.VisibilityTeam)) {
		f.Visibility = ""
	}
	scope := h.scope()
	if f.Mine {
		scope = posts.ScopeMine
	}
	ctx := r.Context()
	stats, err := h.posts.Stats(ctx, a, scope)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	page, archived, err := h.listArtifacts(ctx, posts.AdminQuery{
		Actor: a, Scope: scope, Q: f.Q, Formats: f.Types, Status: f.Status, Visibility: f.Visibility,
		Archived: f.Archived, Sort: f.Sort, Offset: f.Offset, Limit: libraryPageSize,
	})
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	in, err := h.posts.GroupsFor(ctx, a, postIDs(page.Posts))
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	v := spaLibrary{Items: h.spaEntries(page.Posts, a.UserID, in), Total: page.Total, Offset: f.Offset, Limit: libraryPageSize, Formats: libraryFormats(stats), ArchivedTotal: archived}
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Handler) spaSearch(w http.ResponseWriter, r *http.Request, a posts.Actor) {
	f, ok := parseLibraryFilter(r.URL.Query())
	if !ok || f.Kind != "" {
		spaReject(w, http.StatusBadRequest)
		return
	}
	if h.local() || (!h.teamsOn() && f.Visibility == string(posts.VisibilityTeam)) {
		f.Visibility = ""
	}
	scope := h.scope()
	if f.Mine {
		scope = posts.ScopeMine
	}
	limit := searchLimit
	if r.URL.Query().Get("limit") != "" {
		limit = searchPageLimit
	}
	if f.Q == "" && f.Status == "" && len(f.Types) == 0 && f.Visibility == "" && f.Archived == "" && !f.Mine {
		limit = recentLimit
	}
	page, archived, err := h.listArtifacts(r.Context(), posts.AdminQuery{
		Actor: a, Scope: scope, Q: f.Q, Formats: f.Types, Status: f.Status,
		Visibility: f.Visibility, Archived: f.Archived, Sort: "updated", Limit: limit,
	})
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	v := spaSearch{Items: h.spaEntries(page.Posts, a.UserID, nil), Total: page.Total, Groups: []spaGroup{}, ArchivedTotal: archived}
	if f.Q != "" {
		groups, _, err := h.posts.ListGroups(r.Context(), posts.GroupQuery{
			Actor: a, Scope: scope, Q: f.Q, Visibility: posts.Visibility(f.Visibility), Limit: groupLimit,
		})
		if err != nil {
			h.spaFail(w, r, err)
			return
		}
		for _, g := range groups {
			v.Groups = append(v.Groups, spaGroup{Title: g.Title, Path: g.Path()})
		}
	}
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Handler) spaRecent(w http.ResponseWriter, r *http.Request, a posts.Actor) {
	page, err := h.posts.ListMetadata(r.Context(), posts.AdminQuery{
		Actor: a, Scope: h.scope(), Sort: "updated", Limit: recentCount,
	})
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	_ = json.NewEncoder(w).Encode(spaRecent{Items: h.spaEntries(page.Posts, a.UserID, nil)})
}

func (h *Handler) spaArtifact(w http.ResponseWriter, r *http.Request, u identity.User) {
	id := linkpreview.PostIDFromPathSegment(r.PathValue("id"))
	rd, _, err := h.readablePost(r, id)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	p := rd.Post
	reader, err := h.spaReader(r, p, u.ID)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	team := h.postTeam(r.Context(), u.ID, p)
	home := h.homePath(team)
	if team == nil && h.teamsOn() {
		if current, ok := authn.Team(r.Context()); ok {
			home = h.homePath(&current)
		} else {
			home = "/admin"
		}
	}
	agent := "an agent"
	if rd.Byline.Author != "" {
		agent = rd.Byline.Author + "’s agent"
	}
	// BodyHTML is the sanitized rendering, including an HTML artifact's
	// explanation. The authored document stays in the sandbox or escaped source.
	v := spaArtifact{
		spaReader: reader, BodyHTML: p.BodyHTML,
		ID: p.ID, Title: label(p), Path: postURL(p), Format: formatName(p.Format),
		Byline: "Written by " + agent + " using " + p.Persona.Name + " persona", UpdatedAt: p.UpdatedAt, Status: p.Status,
		Visibility: base{Teams: h.teamsOn()}.Vis(p.Visibility, "").Kind,
		CanEdit:    rd.Author, CanDelete: !rd.Public && h.canDelete(u.ID, p, team), Home: home, Version: p.Version,
		Summary: artifactSummary(p),
	}
	if !rd.Public && p.IsArchived() {
		v.ArchivedAt = &p.ArchivedAt
	}
	if !rd.Public || validID(r.URL.Query().Get("group")) {
		// Link readers can follow an explicit readable group. Never discover
		// other groups through the viewer's memberships on this path.
		viewer := u
		if rd.Public {
			viewer = identity.User{}
		}
		nav, err := h.groupNavigation(r, postView{base: base{User: viewer}, Post: p})
		if err != nil {
			h.spaFail(w, r, err)
			return
		}
		if nav != nil {
			v.Order = &spaReadingOrder{Part: nav.Part}
			for _, ref := range nav.Refs() {
				v.Order.Groups = append(v.Order.Groups, spaGroup{Title: ref.Title, Path: ref.Path()})
			}
			for _, part := range nav.Parts {
				v.Order.Items = append(v.Order.Items, spaGroup{Title: label(part.Post), Path: part.Href})
			}
		}
	}
	if rd.Author {
		switch {
		case h.local():
			v.CopyURL, _ = agentops.LocalLinks(h.localScheme).PostLinks(p)
		case p.IsPublished() && (p.IsLink() || (h.teamsOn() && p.IsTeam())):
			v.CopyURL, _ = agentops.HostedLinks(h.site.BaseURL).PostLinks(p)
		}
	}
	_ = json.NewEncoder(w).Encode(v)
}
