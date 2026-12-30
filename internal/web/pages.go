package web

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/posts"
)

// postPage serves an artifact: to its author in any status; to a member of
// its team (teams on) while published with visibility team or link; to
// anyone else only while published with visibility link. Anyone else is sent
// to log in when signed out (for every id, so it reveals nothing) and gets
// 404 when signed in. Signed-in readers get the React app, signed-out ones a
// Go page that needs no JavaScript: ?focus=1 is the artifact alone and
// ?view=source its source (sourcePage).
func (h *Handler) postPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", privateCache)
	id, legacySlug := r.PathValue("id"), r.PathValue("slug")
	if legacySlug == "" {
		id = linkpreview.PostIDFromPathSegment(id)
	}
	rd, ok := h.viewablePost(w, r, id)
	if !ok {
		return
	}
	p, author := rd.Post, rd.Author
	own := postURL(p)
	if r.URL.EscapedPath() != own {
		// A direct visit to the deployed action must fail in local mode.
		// A post whose actual slug is "visibility" still has its reader.
		if h.local() && legacySlug != p.Slug {
			switch legacySlug {
			case "visibility":
				h.renderError(w, r, http.StatusNotFound)
				return
			case "status", "delete":
				methodNotAllowed("POST").ServeHTTP(w, r)
				return
			}
		}
		target := own
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusMovedPermanently)
		return
	}
	heading := label(p)
	q := r.URL.Query()
	u, _ := authn.User(r.Context())
	signedIn := u.ID != ""
	var b base
	if signedIn {
		b = h.documentBase(heading, "")
	} else {
		b = h.newBase(r, heading, "")
	}
	v := postView{
		base:    b,
		Post:    p,
		Body:    template.HTML(p.BodyHTML), // sanitized by internal/markdown
		Heading: heading,
		Edited:  p.IsPublished() && p.UpdatedAt.Sub(p.PublishedAt) > time.Minute,
		Byline:  rd.Byline,
		Path:    own,
	}
	source := hasSourceView(p.Format) && sourceRequested(q)
	v.Focus = q.Get("focus") == "1" && !source
	if !h.local() && p.IsPublished() && p.IsLink() {
		shared := p
		var err error
		if !author && !rd.Public {
			// A team read can still succeed when public access was revoked
			// by disabling the author.
			shared, err = h.posts.GetPublic(r.Context(), p.ID)
		}
		if err == nil {
			m := linkpreview.Post(h.preview(), shared, shared.AuthorName)
			v.Preview = &m
			v.Description = m.Description
		} else if !errors.Is(err, posts.ErrNotFound) {
			h.fail(w, r, err)
			return
		}
	}
	if signedIn {
		h.reactPost(w, r, v, u, source, rd)
		return
	}
	nav, err := h.groupNavigation(r, v)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.GroupNav = nav
	if p.IsSlides() && !source {
		v.SlideOutline = slideOutline(p.BodyHTML)
	} else if !p.IsSlides() && !p.HasDocument() && !p.IsMermaid() {
		v.TOC = tableOfContents(p.BodyHTML)
	}
	if p.CanonicalURL != "" {
		if u, err := url.Parse(p.CanonicalURL); err == nil && u.Host != "" {
			v.CanonicalHost = strings.TrimPrefix(u.Host, "www.")
		}
	}
	if !v.Focus {
		v.Panel = parsePanel(q, p, len(v.TOC) > 0)
	}
	if source {
		h.sourcePage(w, r, v)
		return
	}
	if p.IsHTML() {
		h.render(w, r, http.StatusOK, "artifact", v)
		return
	}
	if p.IsDesign() {
		h.designPage(w, r, v)
		return
	}
	if p.Format.IsReadableFile() {
		v.File = h.currentFileView(r, v, false)
		switch v.File.Status {
		case 0:
			return
		case http.StatusNotFound:
			h.renderError(w, r, http.StatusNotFound)
			return
		}
		h.render(w, r, v.File.Status, "post", v)
		return
	}
	h.render(w, r, http.StatusOK, "post", v)
}

// reactPost serves a signed-in reader's artifact document. The app loads
// the artifact itself; a file's document keeps the status of its cursor,
// version and storage.
func (h *Handler) reactPost(w http.ResponseWriter, r *http.Request, v postView, u identity.User, source bool, rd readable) {
	if !rd.Public && !source && h.canDelete(u.ID, v.Post, h.postTeam(r.Context(), u.ID, v.Post)) {
		v.Flash = h.takeFlash(w, r)
	}
	status := http.StatusOK
	if v.Post.Format.IsReadableFile() {
		v.User = u
		status = h.currentFileView(r, v, source).Status
		switch status {
		case 0:
			return
		case http.StatusNotFound:
			h.renderError(w, r, status)
			return
		}
	}
	h.renderReactStatus(w, r, v.base, status)
}

// parsePanel picks the artifact page's side panel from the query. An HTML
// artifact's About explanation opens by default ("none" closes it).
func parsePanel(q url.Values, p posts.Post, toc bool) string {
	panel := q.Get("panel")
	switch panel {
	case "details":
	case "about":
		if !p.IsHTML() {
			panel = ""
		}
	case "contents":
		if !toc {
			panel = ""
		}
	case "none":
		return ""
	default:
		panel = ""
	}
	if panel == "" && p.IsHTML() {
		panel = "about"
	}
	return panel
}
