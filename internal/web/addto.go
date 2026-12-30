package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/flexdinesh/arto/internal/posts"
)

// addToLimit is how many collections, and how many series, the page lists.
// Its filter finds the rest.
const addToLimit = 50

// addToView puts an artifact in the viewer's collections and series and
// takes it out.
type addToView struct {
	base
	Post        posts.Post
	Q, Error    string
	Collections []addToRow
	Series      []addToRow
	// In is the series the artifact is already in; it can have only one.
	In   *posts.GroupRef
	More bool // a list stops at addToLimit
}

// addToRow is one group and whether the artifact is in it.
type addToRow struct {
	posts.Group
	In bool
}

func (v addToView) URL() string { return v.FromLibrary(addToPath(v.Post.ID)) }

// BackURL is the artifact.
func (v addToView) BackURL() string { return v.FromLibrary(postURL(v.Post)) }

// NewURL creates a group with the artifact in it.
func (v addToView) NewURL(kind posts.GroupKind) string {
	q := url.Values{"kind": {string(kind)}, "artifact": {v.Post.ID}}
	return v.FromLibrary(v.Home + "groups/new?" + q.Encode())
}

func addToPath(id string) string { return "/p/" + id + "/add-to" }

func (h *Handler) groupablePost(r *http.Request, userID, id string) (posts.Post, error) {
	if !validID(id) {
		return posts.Post{}, posts.ErrNotFound
	}
	p, err := h.posts.GetReadable(r.Context(), userID, id)
	if err == nil && !h.teamsOn() && p.AuthorID != userID {
		err = posts.ErrNotFound
	}
	return p, err
}

func (h *Handler) addTo(w http.ResponseWriter, r *http.Request, userID string) {
	if _, err := h.groupablePost(r, userID, r.PathValue("id")); err != nil {
		h.fail(w, r, err)
		return
	}
	h.renderReact(w, r, h.documentBase("Add to collection or series", ""))
}

func (h *Handler) addToPage(w http.ResponseWriter, r *http.Request, a posts.Actor, p posts.Post) (addToView, int, error) {
	ctx := r.Context()
	v := addToView{Post: p, Q: capRunes(strings.TrimSpace(r.URL.Query().Get("q")), maxQueryRunes)}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
		if err := r.ParseForm(); err != nil {
			return addToView{}, http.StatusBadRequest, nil
		}
		action, group := r.PostForm.Get("action"), r.PostForm.Get("group")
		if len(r.PostForm["action"]) != 1 || len(r.PostForm["group"]) != 1 || action != "add" && action != "remove" || !validID(group) {
			return addToView{}, http.StatusBadRequest, nil
		}
		version, err := strconv.Atoi(r.PostForm.Get("expected_version"))
		if len(r.PostForm["expected_version"]) != 1 || err != nil || version < 1 {
			return addToView{}, http.StatusBadRequest, nil
		}
		_, err = h.posts.ChangeGroup(ctx, posts.GroupChange{Actor: a, Action: action, ID: group, Version: version, PostID: p.ID, Via: via})
		var ve *posts.ValidationError
		switch {
		case err == nil:
			return v, http.StatusSeeOther, nil
		case errors.As(err, &ve):
			status, v.Error = http.StatusUnprocessableEntity, ve.Message
		case errors.Is(err, posts.ErrConflict):
			status, v.Error = http.StatusConflict, "That changed in the meantime. Try again."
		default:
			return addToView{}, 0, err
		}
	}
	all, err := h.posts.GroupsFor(ctx, a, []string{p.ID})
	if err != nil {
		return addToView{}, 0, err
	}
	refs := all[p.ID]
	if len(refs) > 0 && refs[0].Kind == posts.Series {
		v.In = &refs[0]
	}
	list := func(kind posts.GroupKind) ([]addToRow, error) {
		groups, total, err := h.posts.ListGroups(ctx, posts.GroupQuery{Actor: a, Scope: h.scope(), Kind: kind, Q: v.Q, Sort: "title", Limit: addToLimit})
		if err != nil {
			return nil, err
		}
		v.More = v.More || total > len(groups)
		rows := make([]addToRow, 0, len(groups))
		for _, g := range groups {
			rows = append(rows, addToRow{Group: g, In: slices.ContainsFunc(refs, func(ref posts.GroupRef) bool { return ref.ID == g.ID })})
		}
		return rows, nil
	}
	if v.Collections, err = list(posts.Collection); err == nil {
		v.Series, err = list(posts.Series)
	}
	if err != nil {
		return addToView{}, 0, err
	}
	return v, status, nil
}
