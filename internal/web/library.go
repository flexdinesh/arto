package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
)

// libraryFilter is the sanitized library query. Invalid formats return 400.
// Invalid status, visibility, scope and sort values are ignored.
// Home is the library's path ("/" or a team root), not part of the query.
type libraryFilter struct {
	Kind                        posts.GroupKind
	Home                        string
	Q, Status, Visibility, Sort string
	Types                       []posts.Format
	Archived                    posts.Archived // search results only; the plain library never lists archived artifacts
	Mine                        bool           // scope=mine: only the viewer's own artifacts (teams on)
	Grid                        bool           // an old link that opens preview rows; only kept in addresses
	Offset                      int
}

var sorts = []string{"updated", "created", "published", "title"}

func parseLibraryFilter(q url.Values) (libraryFilter, bool) {
	f := libraryFilter{
		Q:          capRunes(strings.TrimSpace(q.Get("q")), maxQueryRunes),
		Status:     q.Get("status"),
		Visibility: q.Get("visibility"),
		Sort:       q.Get("sort"),
		Mine:       q.Get("scope") == "mine",
		Grid:       q.Get("view") == "grid",
	}
	for _, value := range q["type"] {
		format := posts.Format(value)
		switch format {
		case "":
			continue
		case posts.FormatPage, posts.FormatSlides, posts.FormatHTML, posts.FormatDesign, posts.FormatMarkdown, posts.FormatMermaid, posts.FormatTXT, posts.FormatLog, posts.FormatJSON, posts.FormatCSV, posts.FormatImage:
			if !slices.Contains(f.Types, format) {
				f.Types = append(f.Types, format)
			}
		default:
			return libraryFilter{}, false
		}
	}
	if f.Status != string(posts.StatusDraft) && f.Status != string(posts.StatusPublished) {
		f.Status = ""
	}
	switch posts.Visibility(f.Visibility) {
	case posts.VisibilityPrivate, posts.VisibilityLink, posts.VisibilityTeam:
	default:
		f.Visibility = ""
	}
	switch v := posts.Archived(q.Get("archived")); v {
	case posts.ArchivedInclude, posts.ArchivedOnly:
		f.Archived = v
	}
	if !slices.Contains(sorts, f.Sort) {
		f.Sort = "updated"
	}
	switch q.Get("show") {
	case "collections":
		f.Kind = posts.Collection
	case "series":
		f.Kind = posts.Series
	}
	if f.Kind != "" {
		f.Q, f.Status, f.Types, f.Archived = "", "", nil, ""
		if f.Sort == "published" {
			f.Sort = "updated"
		}
	}
	f.Offset = parseOffset(q.Get("offset"))
	return f, true
}

func parseOffset(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// FromLibrary keeps the originating library's query on internal navigation. Shared links
// still use the canonical post path. A direct visit returns to the library root.
func (b base) FromLibrary(path string) string {
	query, ok := strings.CutPrefix(b.LibraryURL, b.Home+"?")
	if !ok || path == "" {
		return path
	}
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + "from=" + url.QueryEscape(query)
}

// LibraryQuery is the originating library view's query ("" for the plain
// library), for a GET form to carry as "from".
func (b base) LibraryQuery() string {
	query, _ := strings.CutPrefix(b.LibraryURL, b.Home+"?")
	if query == b.LibraryURL {
		return ""
	}
	return query
}

// The return target is always the library at home ("/" or a team root).
// Only its recognized filters survive.
func libraryReturn(r *http.Request, home string) string {
	raw := r.URL.Query().Get("from")
	if raw == "" {
		return home
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return home
	}
	f, ok := parseLibraryFilter(q)
	if !ok {
		return home
	}
	f.Home = home
	return f.url()
}

// url builds the library URL for f.
func (f libraryFilter) url() string {
	home := f.Home
	if home == "" {
		home = "/"
	}
	v := url.Values{}
	if f.Kind != "" {
		v.Set("show", f.Noun())
	}
	for _, format := range f.Types {
		v.Add("type", string(format))
	}
	for _, kv := range [][2]string{
		{"q", f.Q}, {"status", f.Status}, {"visibility", f.Visibility},
		{"archived", string(f.Archived)},
	} {
		if kv[1] != "" {
			v.Set(kv[0], kv[1])
		}
	}
	if f.Sort != "updated" {
		v.Set("sort", f.Sort)
	}
	if f.Mine {
		v.Set("scope", "mine")
	}
	if f.Grid {
		v.Set("view", "grid")
	}
	if f.Offset > 0 {
		v.Set("offset", strconv.Itoa(f.Offset))
	}
	if len(v) == 0 {
		return home
	}
	return home + "?" + v.Encode()
}

func (f libraryFilter) Noun() string {
	switch f.Kind {
	case posts.Collection:
		return "collections"
	case posts.Series:
		return "series"
	default:
		return "artifacts"
	}
}

func (f libraryFilter) Heading() string {
	if f.Kind == "" {
		return "All artifacts"
	}
	return capitalize(f.Noun())
}

func libraryFormats(s posts.Stats) []spaFormatOption {
	return []spaFormatOption{
		{Value: string(posts.FormatPage), Label: "Pages", Count: s.Pages},
		{Value: string(posts.FormatMarkdown), Label: "Markdown", Count: s.Markdown},
		{Value: string(posts.FormatMermaid), Label: "Mermaid", Count: s.Mermaid},
		{Value: string(posts.FormatSlides), Label: "Slides", Count: s.Slides},
		{Value: string(posts.FormatHTML), Label: "HTML", Count: s.HTML},
		{Value: string(posts.FormatDesign), Label: "Design previews", Count: s.Design},
		{Value: string(posts.FormatTXT), Label: "TXT", Count: s.TXT},
		{Value: string(posts.FormatLog), Label: "Log", Count: s.Log},
		{Value: string(posts.FormatJSON), Label: "JSON", Count: s.JSON},
		{Value: string(posts.FormatCSV), Label: "CSV", Count: s.CSV},
		{Value: string(posts.FormatImage), Label: "Image", Count: s.Image},
	}
}

// gridCover preserves the browser's image surface policy. A local cover
// must be under /media/ and an external cover must be an HTTP(S) URL.
func gridCover(cover string) string {
	u, err := url.Parse(cover)
	if err != nil {
		return ""
	}
	if u.Host == "" && u.Scheme == "" && strings.HasPrefix(u.Path, "/media/") && strings.HasPrefix(cover, "/media/") {
		return cover
	}
	if u.Host != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http") {
		return cover
	}
	return ""
}

// library is the signed-in home in team m: with teams off every artifact of
// the user, any status; with teams on everything the member reads in the
// team (their own in any status, members' published team and link posts),
// or only their own with scope=mine. Filtered by format, status,
func (h *Handler) search(w http.ResponseWriter, r *http.Request, _ posts.Actor, _ identity.Membership) {
	if _, ok := parseLibraryFilter(r.URL.Query()); !ok {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	b := h.documentBase("Search", "")
	b.Flash = h.takeFlash(w, r)
	h.renderReact(w, r, b)
}

// visibility and full-text query.
func (h *Handler) library(w http.ResponseWriter, r *http.Request, a posts.Actor, m identity.Membership) {
	f, ok := parseLibraryFilter(r.URL.Query())
	if !ok {
		h.renderError(w, r, http.StatusBadRequest)
		return
	}
	title := f.Heading()
	if f.Q != "" {
		title = "“" + f.Q + "” · Artifacts"
	}
	b := h.documentBase(title, "")
	if b.Flash = h.takeFlash(w, r); b.Flash != nil {
		_, b.Flash.From, _ = strings.Cut(f.url(), "?")
	}
	h.renderReact(w, r, b)
}
