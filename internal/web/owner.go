package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/textdiff"
	"github.com/flexdinesh/arto/internal/ui"
)

type revisionPage struct {
	Post     posts.Post
	Revision posts.Revision
	Total    int
	Previous int    // version before this one; 0 for v1
	DiffURL  string // changes from Previous; empty for v1
	NewerURL string // empty for the latest
	OlderURL string // empty for v1
	File     fileView
}

// revisionURL is the page of one revision; diffURL its changes page.
func revisionURL(id string, v int) string {
	return "/p/" + id + "/revisions/" + strconv.Itoa(v)
}
func diffURL(id string, v int) string { return revisionURL(id, v) + "/diff" }

// loadRevision checks authorship and the canonical version for both transports.
func (h *Handler) loadRevision(r *http.Request, ownerID string) (posts.Post, posts.Actor, posts.Revision, error) {
	id, raw := r.PathValue("id"), r.PathValue("version")
	v, err := strconv.Atoi(raw)
	if !validID(id) || err != nil || v < 1 || strconv.Itoa(v) != raw {
		return posts.Post{}, posts.Actor{}, posts.Revision{}, posts.ErrNotFound
	}
	p, a, err := h.authored(r.Context(), ownerID, id)
	if err != nil {
		return posts.Post{}, posts.Actor{}, posts.Revision{}, err
	}
	rev, err := h.posts.Revision(r.Context(), a, id, v)
	return p, a, rev, err
}

func (h *Handler) revision(w http.ResponseWriter, r *http.Request, ownerID string) {
	data, status, err := h.revisionData(r, ownerID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	switch status {
	case 0:
		return
	case http.StatusNotFound:
		h.renderError(w, r, status)
		return
	}
	title := "Revision " + strconv.Itoa(data.Revision.Version) + " · " + label(data.Post)
	h.renderReactStatus(w, r, h.documentBase(title, ""), status)
}

func (h *Handler) revisionData(r *http.Request, ownerID string) (revisionPage, int, error) {
	p, actor, rev, err := h.loadRevision(r, ownerID)
	if err != nil {
		return revisionPage{}, 0, err
	}
	v := rev.Version
	data := revisionPage{Post: p, Revision: rev, Total: max(p.Version, v)}
	if v < data.Total {
		data.NewerURL = revisionURL(p.ID, v+1)
	}
	if v > 1 {
		data.Previous, data.DiffURL, data.OlderURL = v-1, diffURL(p.ID, v), revisionURL(p.ID, v-1)
	}
	if rev.Format.IsReadableFile() {
		path := revisionURL(p.ID, v)
		if rev.Format == posts.FormatImage {
			d, err := h.posts.DescribeFile(r.Context(), actor, p.ID, v, true)
			view := makeFileView(path, path, nil, "", p.ID, v, true)
			data.File = h.fillImageView(r, view, d, err, rev.AltText, p.ID, v, true)
		} else {
			data.File = h.historyFileView(r, actor, p.ID, v, path, url.Values{}, "")
		}
		return data, data.File.Status, nil
	}
	return data, http.StatusOK, nil
}

// diffContext is the number of unchanged lines shown around each change.
const diffContext = 3

type diffPage struct {
	Post              posts.Post
	Revision          posts.Revision
	Previous          posts.Revision // zero for v1
	Total             int
	Rows              []diffRow
	Added, Removed    int  // body lines
	BodyUnchanged     bool // the body did not change from the previous version
	ArtifactRows      []diffRow
	ArtifactAdded     int
	ArtifactRemoved   int
	ArtifactUnchanged bool
	Fields            []fieldChange
	NewerURL          string
	OlderURL          string // empty for v2: v1 has no changes page worth paging to
	File              *fileComparison
}

// diffRow is one line of the rendered diff, or a run of Gap unchanged lines
// collapsed out of view. Kind is "ins", "del" or "" (context).
type diffRow struct {
	Gap       int    `json:"gap"`
	Kind      string `json:"kind"`
	Old       int    `json:"old"`
	New       int    `json:"new"`
	Text      string `json:"text"`
	Continued bool   `json:"continued"`
}

type fieldChange struct {
	Label       string `json:"label"`
	Changed     bool   `json:"changed"`
	Was         string `json:"was"`
	Now         string `json:"now"`
	EmptyText   string `json:"emptyText"`
	Unavailable bool   `json:"unavailable"`
}

// revisionDiff compares a revision with the one before it: a line diff of
// the markdown body and the snapshot fields that changed. v1 has nothing
// before it and says so.
func (h *Handler) revisionDiff(w http.ResponseWriter, r *http.Request, ownerID string) {
	data, err := h.diffData(r, ownerID)
	if err != nil {
		if !ui.ClientGone(r, err) {
			h.renderError(w, r, h.fileStatus(r, err))
		}
		return
	}
	title := "Changes in v" + strconv.Itoa(data.Revision.Version) + " · " + label(data.Post)
	h.renderReact(w, r, h.documentBase(title, ""))
}

func (h *Handler) diffData(r *http.Request, ownerID string) (diffPage, error) {
	p, a, rev, err := h.loadRevision(r, ownerID)
	if err != nil {
		return diffPage{}, err
	}
	v := rev.Version
	data := diffPage{Post: p, Revision: rev, Total: max(p.Version, v)}
	if v > 1 {
		prev, err := h.posts.Revision(r.Context(), a, p.ID, v-1)
		if err != nil {
			return diffPage{}, err
		}
		data.Previous = prev
		if rev.Format.IsReadableFile() {
			data.File, err = h.compareFiles(r, a, p.ID, v)
			if err != nil {
				return diffPage{}, err
			}
			if rev.Format == posts.FormatImage {
				data.File.Before.Alt, data.File.After.Alt = prev.AltText, rev.AltText
			}
		} else {
			edits := textdiff.Lines(textdiff.Split(prev.BodyMarkdown), textdiff.Split(rev.BodyMarkdown))
			data.Added, data.Removed = textdiff.Count(edits)
			data.BodyUnchanged = data.Added == 0 && data.Removed == 0
			data.Rows = diffRows(edits)
			artifactEdits := textdiff.Lines(textdiff.Split(prev.ArtifactHTML), textdiff.Split(rev.ArtifactHTML))
			data.ArtifactAdded, data.ArtifactRemoved = textdiff.Count(artifactEdits)
			data.ArtifactUnchanged = data.ArtifactAdded == 0 && data.ArtifactRemoved == 0
			data.ArtifactRows = diffRows(artifactEdits)
		}
		data.Fields = fieldChanges(prev, rev, h.local(), h.teamsOn())
		if v > 2 {
			data.OlderURL = diffURL(p.ID, v-1)
		}
	}
	if v < data.Total {
		data.NewerURL = diffURL(p.ID, v+1)
	}
	return data, nil
}

// diffRows flattens the diff's hunks into rendered rows, with collapsed
// runs of unchanged lines between them.
func diffRows(edits []textdiff.Edit) []diffRow {
	hunks, trailing := textdiff.Hunks(edits, diffContext)
	var rows []diffRow
	for _, hk := range hunks {
		if hk.Skipped > 0 {
			rows = append(rows, diffRow{Gap: hk.Skipped})
		}
		for _, e := range hk.Edits {
			row := diffRow{Old: e.Old, New: e.New, Text: e.Text}
			switch e.Kind {
			case textdiff.Insert:
				row.Kind = "ins"
			case textdiff.Delete:
				row.Kind = "del"
			}
			rows = append(rows, row)
		}
	}
	if trailing > 0 && len(hunks) > 0 {
		rows = append(rows, diffRow{Gap: trailing})
	}
	return rows
}

// fieldChanges compares the snapshot fields of two revisions. With teams
// off a team share reads as private and names no team.
func fieldChanges(prev, cur posts.Revision, local, teams bool) []fieldChange {
	text := func(label, was, now, empty string) fieldChange {
		return fieldChange{Label: label, Changed: was != now, Was: was, Now: now, EmptyText: empty}
	}
	fields := []fieldChange{
		text("Title", prev.Title, cur.Title, "Untitled"),
		text("Summary", prev.Summary, cur.Summary, "None"),
	}
	if cur.Format == posts.FormatImage {
		fields = append(fields, text("Alt text", prev.AltText, cur.AltText, "None"))
	}
	metadata := []fieldChange{
		text("Cover image URL", prev.CoverImageURL, cur.CoverImageURL, "None"),
		text("Canonical URL", prev.CanonicalURL, cur.CanonicalURL, "None"),
		text("Slug", prev.Slug, cur.Slug, "None"),
	}
	for _, field := range metadata {
		field.Unavailable = !prev.MetadataRecorded || !cur.MetadataRecorded
		fields = append(fields, field)
	}
	fields = append(fields, text("Status", capitalize(string(prev.Status)), capitalize(string(cur.Status)), ""))
	if !local {
		fields = append(fields, text("Visibility", revisionVisibility(prev, teams), revisionVisibility(cur, teams), ""))
	}
	return append(fields, text("Format", formatLabel(prev.Format), formatLabel(cur.Format), ""))
}

// revisionVisibility names a revision's audience, with the team's name as
// it was when the revision was written.
func revisionVisibility(r posts.Revision, teams bool) string {
	switch {
	case r.Visibility != posts.VisibilityTeam:
		return capitalize(string(r.Visibility))
	case !teams:
		return capitalize(string(posts.VisibilityPrivate))
	case r.TeamName != "":
		return "Team · " + r.TeamName
	default:
		return "Team"
	}
}

func (h *Handler) setStatus(w http.ResponseWriter, r *http.Request, ownerID string) {
	id := r.PathValue("id")
	if !validID(id) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	status := posts.Status(r.PostForm.Get("status"))
	if status != posts.StatusDraft && status != posts.StatusPublished {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	cur, a, ok := h.authorAction(w, r, ownerID, id)
	if !ok {
		return
	}
	home := h.postHome(r, cur)
	p, err := h.posts.SetStatus(r.Context(), a, id, status, via)
	if errors.Is(err, posts.ErrNotFound) {
		h.setFlash(w, flash{Code: noticePostGone})
		redirect(w, r, libraryReturn(r, home))
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	code := noticeUnpublished
	if p.IsPublished() {
		code = noticePublished
	}
	h.setFlash(w, flash{Code: code, Title: label(p), ID: p.ID, Slug: p.Slug})
	redirect(w, r, returnTo(r, p, home))
}

func (h *Handler) setVisibility(w http.ResponseWriter, r *http.Request, ownerID string) {
	id := r.PathValue("id")
	if !validID(id) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	visibility := posts.Visibility(r.PostForm.Get("visibility"))
	if visibility == posts.VisibilityTeam && !h.teamsOn() {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	cur, a, ok := h.authorAction(w, r, ownerID, id)
	if !ok {
		return
	}
	team := h.postTeam(r.Context(), ownerID, cur)
	home := h.homePath(team)
	p, err := h.posts.SetVisibility(r.Context(), a, id, visibility, via)
	var ve *posts.ValidationError
	if errors.As(err, &ve) {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	if errors.Is(err, posts.ErrNotFound) {
		h.setFlash(w, flash{Code: noticePostGone})
		redirect(w, r, libraryReturn(r, home))
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f := flash{Code: noticePrivate, Title: label(p), ID: p.ID, Slug: p.Slug, Teams: h.teamsOn()}
	switch {
	case p.IsLink():
		f.Code = noticeLink
	case p.IsTeam() && team != nil:
		f.Code, f.Team = noticeTeam, team.Team.Name
	}
	h.setFlash(w, f)
	redirect(w, r, returnTo(r, p, home))
}

// returnTo is where a change made on an artifact page goes back to: that
// page, keeping its panel when the form names it and the library at home it
// came from.
func returnTo(r *http.Request, p posts.Post, home string) string {
	v := postView{Path: postURL(p), base: base{Home: home, LibraryURL: libraryReturn(r, home)}}
	panel := r.PostForm.Get("panel")
	if group := r.PostForm.Get("group"); validID(group) {
		// Keep the hint only. The next read resolves membership and order.
		v.GroupNav = &groupNav{Opened: true, GroupRef: posts.GroupRef{ID: group}}
	}
	switch panel {
	case "", "about", "details", "revisions", "contents", "none":
	default:
		panel = ""
	}
	return v.URL(panel)
}

// archivePost archives a post or, with archived=0, restores it: its author or
// (teams on) an admin of its team, as for delete. Archiving leaves for the
// library, whose notice can undo it; restoring stays on the artifact unless it
// is that undo.
func (h *Handler) archivePost(w http.ResponseWriter, r *http.Request, userID string) {
	id := r.PathValue("id")
	if !validID(id) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	value := r.PostForm.Get("archived")
	if value != "0" && value != "1" {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	archived := value == "1"
	p, err := h.posts.GetReadable(r.Context(), userID, id)
	home := h.currentHome(r)
	if err == nil {
		team := h.postTeam(r.Context(), userID, p)
		if !h.canDelete(userID, p, team) {
			h.renderError(w, r, http.StatusNotFound)
			return
		}
		home = h.homePath(team)
		p, err = h.posts.SetArchived(r.Context(), posts.Actor{UserID: userID, TeamID: p.TeamID}, id, archived)
	}
	library := libraryReturn(r, home)
	if errors.Is(err, posts.ErrNotFound) {
		h.setFlash(w, flash{Code: noticePostGone})
		redirect(w, r, library)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f := flash{Code: noticeUnarchived, Title: label(p), ID: p.ID, Slug: p.Slug}
	target := returnTo(r, p, home)
	if archived {
		f.Code = noticeArchived
	}
	if archived || r.PostForm.Get("undo") == "1" {
		target = library
	}
	h.setFlash(w, f)
	redirect(w, r, target)
}

// deletePost is idempotent: deleting a missing post redirects with an
// "already deleted" notice. Either way the library comes next. Its author
// or (teams on) an admin of its team may delete a post they can read; any
// other reader gets the 404 page.
func (h *Handler) deletePost(w http.ResponseWriter, r *http.Request, ownerID string) {
	id := r.PathValue("id")
	if !validID(id) {
		h.renderError(w, r, http.StatusNotFound)
		return
	}
	p, err := h.posts.GetReadable(r.Context(), ownerID, id)
	home := h.currentHome(r)
	if err == nil {
		team := h.postTeam(r.Context(), ownerID, p)
		if !h.canDelete(ownerID, p, team) {
			h.renderError(w, r, http.StatusNotFound)
			return
		}
		home = h.homePath(team)
		err = h.posts.Delete(r.Context(), posts.Actor{UserID: ownerID, TeamID: p.TeamID}, id)
	}
	if errors.Is(err, posts.ErrNotFound) {
		h.setFlash(w, flash{Code: noticePostGone})
		redirect(w, r, libraryReturn(r, home))
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.setFlash(w, flash{Code: noticePostDeleted, Title: label(p), N: p.Version})
	redirect(w, r, libraryReturn(r, home))
}

// authorAction resolves the post an author-only action on /p/{id}/ changes,
// with the actor that may change it. A post the user cannot read (deleted,
// or never theirs to see) sets the "already deleted" notice and returns to
// the library; one they read but did not write is the 404 page. ok is false
// when it answered.
func (h *Handler) authorAction(w http.ResponseWriter, r *http.Request, userID, id string) (posts.Post, posts.Actor, bool) {
	p, err := h.posts.GetReadable(r.Context(), userID, id)
	if errors.Is(err, posts.ErrNotFound) {
		h.setFlash(w, flash{Code: noticePostGone})
		redirect(w, r, libraryReturn(r, h.currentHome(r)))
		return posts.Post{}, posts.Actor{}, false
	}
	if err != nil {
		h.fail(w, r, err)
		return posts.Post{}, posts.Actor{}, false
	}
	if p.AuthorID != userID {
		h.renderError(w, r, http.StatusNotFound)
		return posts.Post{}, posts.Actor{}, false
	}
	return p, posts.Actor{UserID: userID, TeamID: p.TeamID}, true
}

// currentHome is the library path of the team the request acts in.
func (h *Handler) currentHome(r *http.Request) string {
	if m, ok := authn.Team(r.Context()); ok {
		return h.homePath(&m)
	}
	return "/"
}

// postHome is the library path of p's team for the signed-in user userID.
func (h *Handler) postHome(r *http.Request, p posts.Post) string {
	u, _ := authn.User(r.Context())
	return h.homePath(h.postTeam(r.Context(), u.ID, p))
}

// redirect sends a 303 to target (a path built by this package).
func redirect(w http.ResponseWriter, r *http.Request, target string) {
	http.Redirect(w, r, target, http.StatusSeeOther)
}
