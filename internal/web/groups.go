package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
)

// groupIcon marks a collection or a series wherever one is named.
func groupIcon(kind posts.GroupKind) string {
	if kind == posts.Series {
		return "series"
	}
	return "folder"
}

// groupPlace is the navigation entry that lists the kind's groups.
func groupPlace(kind posts.GroupKind) string { return libraryFilter{Kind: kind}.Noun() }

// groupInside names a group's first artifacts and counts the rest.
func groupInside(g posts.Group) string {
	names := make([]string, 0, len(g.Items)+1)
	for _, p := range g.Items {
		names = append(names, label(p))
	}
	if rest := g.Count - len(g.Items); rest > 0 && len(names) > 0 {
		names = append(names, "+"+strconv.Itoa(rest))
	}
	return strings.Join(names, ", ")
}

type groupView struct {
	base
	Group             posts.Group
	Mode, Sort, Query string
	Candidates        []posts.Post
	In                map[string][]posts.GroupRef // the groups of each candidate
	Next, Previous    string
	Artifact          *posts.Post // what a new group starts with; nil for an empty one
}

// Items are the rows on screen: what the group holds, or what could be added.
func (v groupView) Items() []posts.Post {
	if v.Mode == "add" {
		return v.Candidates
	}
	return v.Group.Items
}

func (v groupView) URL(mode string) string {
	q := url.Values{}
	if mode != "" {
		q.Set("mode", mode)
	}
	if v.Sort != "" && v.Sort != "updated" {
		q.Set("sort", v.Sort)
	}
	if len(q) == 0 {
		return v.FromLibrary(v.Group.Path())
	}
	return v.FromLibrary(v.Group.Path() + "?" + q.Encode())
}

func (v groupView) Back() string {
	if v.Artifact != nil {
		return v.FromLibrary(postURL(*v.Artifact))
	}
	if v.LibraryURL != "" && v.LibraryURL != v.Home {
		return v.LibraryURL
	}
	return libraryFilter{Home: v.Home, Kind: v.Group.Kind, Sort: "updated"}.url()
}

// BackLabel names the view Back opens.
func (v groupView) BackLabel() string {
	if v.Artifact != nil {
		return "artifact"
	}
	kind := v.Group.Kind
	if v.LibraryURL != "" && v.LibraryURL != v.Home {
		q, _ := url.ParseQuery(v.LibraryQuery())
		f, _ := parseLibraryFilter(q)
		kind = f.Kind
	}
	return capitalize(groupPlace(kind))
}

func (v groupView) ItemURL(p posts.Post) string {
	return v.FromLibrary(postURL(p) + "?group=" + v.Group.ID)
}

func (h *Handler) newGroup(w http.ResponseWriter, r *http.Request, a posts.Actor, _ identity.Membership) {
	kind := posts.GroupKind(r.URL.Query().Get("kind"))
	if kind != posts.Series && kind != posts.Collection {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	if id := r.URL.Query().Get("artifact"); id != "" {
		p, err := h.groupablePost(r, a.UserID, id)
		if err == nil && p.TeamID != a.TeamID {
			err = posts.ErrNotFound
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
	}
	h.renderReact(w, r, h.documentBase("New "+string(kind), ""))
}

func (h *Handler) groupPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", privateCache)
	ctx, q := r.Context(), r.URL.Query()
	u, signedIn := authn.User(ctx)
	order := q.Get("sort")
	if !slices.Contains(sorts, order) {
		order = "updated"
	}
	g, err := h.posts.ReadableGroup(ctx, u.ID, r.PathValue("id"), order)
	if errors.Is(err, posts.ErrNotFound) || err == nil && g.Path() != r.URL.Path {
		if !signedIn && !h.local() {
			authn.LoginRedirect(w, r)
			return
		}
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if signedIn {
		b := h.documentBase(g.Title, "")
		if g.CanCurate {
			b.Flash = h.takeFlash(w, r)
		}
		h.renderReact(w, r, b)
		return
	}
	h.render(w, r, http.StatusOK, "group", groupView{base: h.newBase(r, g.Title, ""), Group: g})
}

func (v *groupView) selectMode(q url.Values) {
	switch mode := q.Get("mode"); mode {
	case "add", "edit":
		v.Mode = mode
	case "access":
		if v.Group.CanShare && !v.Local {
			v.Mode = mode
		}
	}
}

func (v groupView) change(a posts.Actor, form url.Values) (posts.GroupChange, bool) {
	version, _ := strconv.Atoi(form.Get("version"))
	position, _ := strconv.Atoi(form.Get("position"))
	action := form.Get("action")
	if action == "" && form.Has("position") {
		action = "move"
	}
	if action == "create" || action == "access" && v.Local {
		return posts.GroupChange{}, false
	}
	return posts.GroupChange{Actor: a, ID: v.Group.ID, Version: version, Action: action, Via: via,
		PostID: form.Get("artifact"), Position: position, Title: form.Get("title"), Description: form.Get("description"),
		Visibility: posts.Visibility(form.Get("visibility")), ApplyToAll: form.Get("all") == "1"}, true
}

func (h *Handler) groupTarget(w http.ResponseWriter, v groupView, action string) string {
	target := v.URL("")
	switch action {
	case "delete":
		target = v.Back()
	case "edit", "move", "remove", "remove_unavailable":
		if v.Mode == "edit" {
			target = v.URL("edit")
		}
	}
	if action == "edit" {
		h.setFlash(w, flash{Code: noticeGroupSaved})
	}
	return target
}

func (h *Handler) groupCandidates(r *http.Request, a posts.Actor, v *groupView) error {
	ctx, q := r.Context(), r.URL.Query()
	v.Query = capRunes(q.Get("q"), maxQueryRunes)
	offset := parseOffset(q.Get("offset"))
	page, err := h.posts.ListMetadata(ctx, posts.AdminQuery{Actor: a, Scope: h.scope(), Q: v.Query, Limit: libraryPageSize, Offset: offset})
	if err != nil {
		return err
	}
	v.Candidates = page.Posts
	if v.In, err = h.posts.GroupsFor(ctx, a, postIDs(page.Posts)); err != nil {
		return err
	}
	pager := func(n int) string {
		return v.URL("add") + "&q=" + url.QueryEscape(v.Query) + "&offset=" + strconv.Itoa(n)
	}
	if offset > 0 {
		v.Previous = pager(max(0, offset-libraryPageSize))
	}
	if offset+len(page.Posts) < page.Total {
		v.Next = pager(offset + libraryPageSize)
	}
	return nil
}

// groupNav is the group an artifact is read in: the one it was opened from
// (?group=), else the first of its own groups, its series if it has one.
type groupNav struct {
	posts.GroupRef
	Opened         bool // the reader came from this group's page
	Parts          []groupPart
	Previous, Next *groupPart       // neighbours in a series
	Others         []posts.GroupRef // the artifact's other groups
}

// Refs are all the groups to name on the artifact's page, this one first.
func (n groupNav) Refs() []posts.GroupRef { return append([]posts.GroupRef{n.GroupRef}, n.Others...) }

// groupPart is one artifact of the group, at its one-based place N.
type groupPart struct {
	Post    posts.Post
	N       int
	Href    string
	Current bool
}

func postIDs(list []posts.Post) []string {
	ids := make([]string, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.ID)
	}
	return ids
}

// groupNavigation finds the group v is read in, nil for none. A standalone
// public URL carries no group context. Explicit context is valid only while
// this reader can still see both the group and the item.
func (h *Handler) groupNavigation(r *http.Request, v postView) (*groupNav, error) {
	ctx, a := r.Context(), posts.Actor{UserID: v.User.ID, TeamID: v.Post.TeamID}
	var refs []posts.GroupRef
	if v.User.ID != "" {
		all, err := h.posts.GroupsFor(ctx, a, []string{v.Post.ID})
		if err != nil {
			return nil, err
		}
		refs = all[v.Post.ID]
	}
	at := func(g posts.Group) int {
		return slices.IndexFunc(g.Items, func(p posts.Post) bool { return p.ID == v.Post.ID })
	}
	var g posts.Group
	var err error
	i, opened := -1, false
	if id := r.URL.Query().Get("group"); validID(id) {
		if g, err = h.posts.ReadableGroup(ctx, v.User.ID, id, ""); err == nil {
			i = at(g)
			opened = i >= 0
		} else if !errors.Is(err, posts.ErrNotFound) {
			return nil, err
		}
	}
	if i < 0 && len(refs) > 0 {
		if g, err = h.posts.Group(ctx, a, refs[0].ID, ""); err == nil {
			i = at(g)
		} else if !errors.Is(err, posts.ErrNotFound) {
			return nil, err
		}
	}
	if i < 0 {
		return nil, nil
	}
	n := &groupNav{Opened: opened, GroupRef: posts.GroupRef{ID: g.ID, Kind: g.Kind, Title: g.Title, Total: len(g.Items)}}
	for _, ref := range refs {
		if ref.ID != g.ID {
			n.Others = append(n.Others, ref)
		}
	}
	for j, p := range g.Items {
		q := url.Values{}
		// A series leads an artifact's groups, so its parts find it again.
		if opened || g.Kind != posts.Series {
			q.Set("group", g.ID)
		}
		if v.Focus {
			q.Set("focus", "1")
		}
		href := postURL(p)
		if len(q) > 0 {
			href += "?" + q.Encode()
		}
		n.Parts = append(n.Parts, groupPart{Post: p, N: j + 1, Href: v.FromLibrary(href), Current: j == i})
	}
	if g.Kind == posts.Series {
		n.Part = i + 1
		if i > 0 {
			n.Previous = &n.Parts[i-1]
		}
		if i+1 < len(n.Parts) {
			n.Next = &n.Parts[i+1]
		}
	}
	return n, nil
}
