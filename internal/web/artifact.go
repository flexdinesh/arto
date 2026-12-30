package web

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/design"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

// readable is an artifact as one request may read it. Author is the
// viewer's own post with its controls; anyone else (a teammate reading a
// team or link post, a link reader) gets the reader view with its current
// source, never author controls, revisions or diffs.
type readable struct {
	Post   posts.Post
	Author bool
	Public bool // the read passed GetPublic
	Byline byline
}

// readablePost checks, on every request for the artifact page, focus view,
// iframe document and file download: the read rule (posts.GetReadable:
// the author, or a member of the post's team while it is a published team
// or link post), then (deployed) current link publication. signedIn reports
// whether a session is present.
func (h *Handler) readablePost(r *http.Request, id string) (rd readable, signedIn bool, err error) {
	ctx := r.Context()
	u, signedIn := authn.User(ctx)
	err = posts.ErrNotFound
	if !validID(id) {
		return rd, signedIn, err
	}
	if signedIn {
		if rd.Post, err = h.posts.GetReadable(ctx, u.ID, id); err == nil {
			rd.Author = rd.Post.AuthorID == u.ID
		}
	}
	if !h.local() && errors.Is(err, posts.ErrNotFound) {
		rd = readable{}
		rd.Post, err = h.posts.GetPublic(ctx, id)
		rd.Public = err == nil
	}
	if err != nil {
		return readable{}, signedIn, err
	}
	rd.Byline = byline{Author: rd.Post.AuthorName}
	return rd, signedIn, nil
}

// authored returns the post id when userID wrote it and may read it, with
// the actor that may change it (the author in the post's team); anything
// else is ErrNotFound.
func (h *Handler) authored(ctx context.Context, userID, id string) (posts.Post, posts.Actor, error) {
	p, err := h.posts.GetReadable(ctx, userID, id)
	if err == nil && p.AuthorID != userID {
		err = posts.ErrNotFound
	}
	if err != nil {
		return posts.Post{}, posts.Actor{}, err
	}
	return p, posts.Actor{UserID: userID, TeamID: p.TeamID}, nil
}

// postTeam returns userID's membership of p's team while teams are on and
// they belong to it (the team pages a member returns to); nil otherwise,
// such as for a link reader from another team.
func (h *Handler) postTeam(ctx context.Context, userID string, p posts.Post) *identity.Membership {
	if !h.teamsOn() || userID == "" {
		return nil
	}
	m, err := h.identity.MembershipByTeam(ctx, userID, p.TeamID)
	if err != nil {
		if !errors.Is(err, identity.ErrNotFound) && ctx.Err() == nil {
			h.logger.ErrorContext(ctx, "load post team", "err", err)
		}
		return nil
	}
	return &m
}

// canDelete reports whether userID may delete p from its page: its author
// or, with teams on, an admin of its team (m, the viewer's membership of it).
func (h *Handler) canDelete(userID string, p posts.Post, m *identity.Membership) bool {
	return p.AuthorID == userID || (h.teamsOn() && m != nil && m.IsAdmin())
}

func (h *Handler) viewablePost(w http.ResponseWriter, r *http.Request, id string) (readable, bool) {
	rd, signedIn, err := h.readablePost(r, id)
	if !h.local() && errors.Is(err, posts.ErrNotFound) && !signedIn {
		authn.LoginRedirect(w, r)
		return readable{}, false
	}
	if err != nil {
		h.fail(w, r, err)
		return readable{}, false
	}
	return rd, true
}

// sourceFile downloads the source a text artifact was written in, to anyone
// who can open it. Only posts of the given format answer; "" is any of them.
// TXT, log, JSON, CSV and image originals are stored files (storedFile).
func (h *Handler) sourceFile(format posts.Format) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rd, _, err := h.readablePost(r, r.PathValue("id"))
		if err != nil {
			h.failFragment(w, r, err)
			return
		}
		p := rd.Post
		if p.Format.IsReadableFile() || format != "" && p.Format != format {
			fragmentError(w, http.StatusNotFound)
			return
		}
		mediaType, source := "text/markdown", p.BodyMarkdown
		switch {
		case p.HasDocument(): // never a type a browser would render
			mediaType, source = "text/plain", p.ArtifactHTML
		case p.IsMermaid():
			mediaType = "text/plain"
		}
		hd := w.Header()
		hd.Set("Cache-Control", privateCache)
		hd.Set("Content-Type", mediaType+"; charset=utf-8")
		hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		hd.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fileName(p)}))
		_, _ = io.WriteString(w, source)
	}
}

func (h *Handler) artifactDocument(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", privateCache)
	rd, ok := h.viewablePost(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if !rd.Post.HasDocument() {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	source := rd.Post.ArtifactHTML
	if rd.Post.IsDesign() {
		var err error
		q := r.URL.Query()
		if source, err = design.Document(source, q.Get("screen"), q.Get("option")); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if err := ui.RenderArtifact(w, r, source); err != nil {
		h.fail(w, r, err)
	}
}
