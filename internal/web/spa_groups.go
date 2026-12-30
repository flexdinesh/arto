package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
)

type spaGroupSummary struct {
	spaGroup
	Creator    string    `json:"creator"`
	Visibility string    `json:"visibility"`
	Count      int       `json:"count"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

func (h *Handler) groupSummary(g posts.Group, viewer string) spaGroupSummary {
	s := spaGroupSummary{
		spaGroup:   spaGroup{Title: g.Title, Path: g.Path()},
		Visibility: base{Teams: h.teamsOn()}.Vis(g.Visibility, "").Kind,
		Count:      g.Count, UpdatedAt: g.UpdatedAt,
	}
	if g.CreatorID != viewer {
		s.Creator = g.CreatorName
	}
	return s
}

type spaGroupPreview struct {
	spaGroupSummary
	Inside  string          `json:"inside"`
	Preview []spaGroupLabel `json:"preview"`
}

type spaGroupLabel struct {
	Title  string `json:"title"`
	Format string `json:"format"`
}

type spaGroupLibrary struct {
	Items  []spaGroupPreview `json:"items"`
	Total  int               `json:"total"`
	Offset int               `json:"offset"`
	Limit  int               `json:"limit"`
}

func (h *Handler) spaGroups(w http.ResponseWriter, r *http.Request, a posts.Actor) {
	f, ok := parseLibraryFilter(r.URL.Query())
	if !ok || f.Kind == "" {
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
	groups, total, err := h.posts.ListGroups(r.Context(), posts.GroupQuery{
		Actor: a, Scope: scope, Kind: f.Kind, Visibility: posts.Visibility(f.Visibility),
		Sort: f.Sort, Offset: f.Offset, Limit: libraryPageSize, Preview: true,
	})
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	out := spaGroupLibrary{Items: make([]spaGroupPreview, 0, len(groups)), Total: total, Offset: f.Offset, Limit: libraryPageSize}
	for _, g := range groups {
		row := spaGroupPreview{spaGroupSummary: h.groupSummary(g, a.UserID), Inside: groupInside(g), Preview: []spaGroupLabel{}}
		for _, p := range g.Items {
			row.Preview = append(row.Preview, spaGroupLabel{Title: label(p), Format: formatName(p.Format)})
		}
		out.Items = append(out.Items, row)
	}
	_ = json.NewEncoder(w).Encode(out)
}

type spaGroupForm struct {
	Kind      posts.GroupKind `json:"kind"`
	Back      string          `json:"back"`
	BackLabel string          `json:"backLabel"`
	Artifact  string          `json:"artifact"`
}

type spaGroupRedirect struct {
	Redirect string `json:"redirect"`
	Version  int    `json:"version"`
}

func (h *Handler) spaNewGroup(w http.ResponseWriter, r *http.Request, a posts.Actor) {
	q := r.URL.Query()
	kind := posts.GroupKind(q.Get("kind"))
	if kind != posts.Series && kind != posts.Collection {
		spaReject(w, http.StatusBadRequest)
		return
	}
	m, ok := authn.Team(r.Context())
	if !ok || m.Team.ID != a.TeamID {
		spaReject(w, http.StatusNotFound)
		return
	}
	home := h.homePath(&m)
	v := groupView{base: base{Home: home, LibraryURL: libraryReturn(r, home)}, Group: posts.Group{Kind: kind}}
	change := posts.GroupChange{Actor: a, Action: "create", Kind: kind, Via: via}
	var artifact string
	if id := q.Get("artifact"); id != "" {
		p, err := h.groupablePost(r, a.UserID, id)
		if err != nil {
			h.spaFail(w, r, err)
			return
		}
		if p.TeamID != a.TeamID {
			spaReject(w, http.StatusNotFound)
			return
		}
		v.Artifact, change.PostID, artifact = &p, p.ID, label(p)
	}
	back := v.Back()
	if group := q.Get("group"); v.Artifact != nil && validID(group) {
		back = v.FromLibrary(postURL(*v.Artifact) + "?group=" + group)
	}
	if r.Method != http.MethodPost {
		_ = json.NewEncoder(w).Encode(spaGroupForm{Kind: kind, Back: back, BackLabel: v.BackLabel(), Artifact: artifact})
		return
	}
	if !parseGroupForm(w, r) {
		return
	}
	change.Title, change.Description = r.PostForm.Get("title"), r.PostForm.Get("description")
	g, err := h.posts.ChangeGroup(r.Context(), change)
	if err != nil {
		h.groupFailure(w, r, err)
		return
	}
	target := v.FromLibrary(g.Path())
	if v.Artifact != nil {
		h.setFlash(w, flash{Code: noticeGroupAdded, Title: g.Title})
		target = back
	}
	_ = json.NewEncoder(w).Encode(spaGroupRedirect{Redirect: target, Version: g.Version})
}

type spaGroupPage struct {
	spaGroupSummary
	Kind        posts.GroupKind `json:"kind"`
	Description string          `json:"description"`
	Version     int             `json:"version"`
	CanCurate   bool            `json:"canCurate"`
	CanShare    bool            `json:"canShare"`
	CanDelete   bool            `json:"canDelete"`
	Home        string          `json:"home"`
	Back        string          `json:"back"`
	BackLabel   string          `json:"backLabel"`
	From        string          `json:"from"`
	Mode        string          `json:"mode"`
	Sort        string          `json:"sort"`
	Query       string          `json:"query"`
	Previous    string          `json:"previous"`
	Next        string          `json:"next"`
	Items       []spaEntry      `json:"items"`
}

func (h *Handler) spaGroup(w http.ResponseWriter, r *http.Request, u identity.User) {
	ctx, q := r.Context(), r.URL.Query()
	order := q.Get("sort")
	if !slices.Contains(sorts, order) {
		order = "updated"
	}
	g, err := h.posts.ReadableGroup(ctx, u.ID, r.PathValue("id"), order)
	if err != nil {
		h.spaFail(w, r, err)
		return
	}
	if kind := q.Get("kind"); kind != "" && kind != string(g.Kind) {
		spaReject(w, http.StatusNotFound)
		return
	}

	// A signed-in outsider may open an unlisted group. Never resolve its team
	// for the shell or offer it as a destination for writes.
	home := "/"
	if h.teamsOn() {
		if g.CanCurate {
			m, err := h.identity.MembershipByTeam(ctx, u.ID, g.TeamID)
			if err != nil {
				h.spaFail(w, r, err)
				return
			}
			home = h.homePath(&m)
		} else if m, ok := authn.Team(ctx); ok {
			home = h.homePath(&m)
		} else {
			home = "/admin"
		}
	}
	a := posts.Actor{UserID: u.ID, TeamID: g.TeamID}
	v := groupView{base: base{Local: h.local(), Home: home, LibraryURL: libraryReturn(r, home)}, Group: g, Sort: order}
	if g.CanCurate {
		v.selectMode(q)
	}
	if r.Method == http.MethodPost {
		if !g.CanCurate {
			spaReject(w, http.StatusNotFound)
			return
		}
		if !parseGroupForm(w, r) {
			return
		}
		change, ok := v.change(a, r.PostForm)
		if !ok {
			spaReject(w, http.StatusBadRequest)
			return
		}
		g, err := h.posts.ChangeGroup(ctx, change)
		if err != nil {
			h.groupFailure(w, r, err)
			return
		}
		_ = json.NewEncoder(w).Encode(spaGroupRedirect{Redirect: h.groupTarget(w, v, change.Action), Version: g.Version})
		return
	}
	if v.Mode == "add" {
		if err := h.groupCandidates(r, a, &v); err != nil {
			h.spaFail(w, r, err)
			return
		}
	}
	out := spaGroupPage{
		spaGroupSummary: h.groupSummary(g, u.ID), Kind: g.Kind, Description: g.Description, Version: g.Version,
		CanCurate: g.CanCurate, CanShare: g.CanShare && !h.local(), CanDelete: g.CanDelete, Home: home,
		Back: v.Back(), BackLabel: v.BackLabel(), From: v.LibraryQuery(), Mode: v.Mode, Sort: v.Sort,
		Query: v.Query, Previous: v.Previous, Next: v.Next, Items: h.spaEntries(v.Items(), u.ID, v.In),
	}
	// Group reads also show the author of each teammate’s artifact. The
	// add picker already carries this label with its group references.
	if v.Mode != "add" && g.CanCurate {
		for i, p := range g.Items {
			if p.AuthorID != u.ID {
				out.Items[i].Author = p.AuthorName
			}
		}
	}
	if home == "/admin" {
		out.Back, out.BackLabel = "/admin", "Admin"
	}
	_ = json.NewEncoder(w).Encode(out)
}

func parseGroupForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		spaReject(w, http.StatusBadRequest)
		return false
	}
	return true
}

func (h *Handler) groupFailure(w http.ResponseWriter, r *http.Request, err error) {
	var ve *posts.ValidationError
	if errors.As(err, &ve) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(spaError{Error: ve.Error()})
		return
	}
	h.spaFail(w, r, err)
}
