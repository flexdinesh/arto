package web

import (
	"html/template"
	"net/url"
	"strings"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

// base is the data every document's layout reads. Focus drops the header for
// the focus view.
type base struct {
	Site        ui.Site
	Title       string // full <title>
	Description string
	Local       bool
	User        identity.User     // signed-in user; zero ID when there is none
	SignIn      string            // login link back to this page; empty when signed in
	LibraryURL  string            // originating library view for signed-in navigation
	Flash       *flash            // one-shot notice after a change; nil when none
	Focus       bool              // the focus view: the artifact alone
	Preview     *linkpreview.Meta // link preview tags; nil on pages that are not shared
	Teams       bool              // teams are on (deployed, [teams] enabled)
	Home        string            // the acting team's library path (teamRoot with teams on, else "/")
}

// audience is how a visibility reads: Kind "private", "link" or "team"
// with the team's name when given. With teams off a team post reads as
// private and names no team.
type audience struct{ Kind, Team string }

// Vis is visibility v as a chip shows it; team names the team ("" where the
// page's team context already says it, as on rows and artifact pages).
func (b base) Vis(v posts.Visibility, team string) audience {
	switch {
	case v == posts.VisibilityLink:
		return audience{Kind: "link"}
	case v == posts.VisibilityTeam && b.Teams:
		return audience{Kind: "team", Team: team}
	default:
		return audience{Kind: "private"}
	}
}

type errorView struct {
	base
	Code    int
	Heading string
	Text    string
}

type postView struct {
	base
	GroupNav      *groupNav
	Post          posts.Post
	Body          template.HTML
	Heading       string // shared display title
	CanonicalHost string
	Edited        bool
	TOC           []tocItem
	SlideOutline  []slideEntry
	Byline        byline
	Path          string // the artifact's canonical path
	Panel         string // side panel: "", "about", "details" or "contents"
	File          fileView
	Source        []sourceLine // the source page's lines
}

// URL is the artifact page with the given panel open ("" for the default;
// an HTML artifact's About panel closes with "none").
func (v postView) URL(panel string) string { return v.url("", panel) }

func (v postView) url(view, panel string) string {
	q := url.Values{}
	if v.GroupNav != nil && v.GroupNav.Opened {
		q.Set("group", v.GroupNav.ID)
	}
	if v.Focus {
		q.Set("focus", "1")
	}
	if view != "" {
		q.Set("view", view)
	}
	if panel != "" {
		q.Set("panel", panel)
	}
	if len(q) == 0 {
		return v.FromLibrary(v.Path)
	}
	return v.FromLibrary(v.Path + "?" + q.Encode())
}

// SourceURL is the source page, which keeps the open panel for the way
// back; "" when the artifact itself shows its source.
func (v postView) SourceURL() string {
	if !hasSourceView(v.Post.Format) {
		return ""
	}
	return v.url("source", v.panelQuery())
}

// CloseSourceURL is the artifact the source page was opened from.
func (v postView) CloseSourceURL() string { return v.URL(v.panelQuery()) }

// panelQuery is the panel parameter that opens the current panel again.
func (v postView) panelQuery() string {
	switch {
	case v.Post.IsHTML() && v.Panel == "about":
		return ""
	case v.Post.IsHTML() && v.Panel == "":
		return "none"
	}
	return v.Panel
}

// DownloadURL is the original file.
func (v postView) DownloadURL() string {
	if v.Post.Format.IsReadableFile() {
		return storedFilePath(v.Post.ID, v.Post.Version, false) + "/original"
	}
	return "/_/source/" + v.Post.ID
}

// CopyFileURL is the original to copy as text, "" for an image and for
// files over the readers' copy limit.
func (v postView) CopyFileURL() string {
	if f := v.Post.File; v.Post.Format == posts.FormatImage || f != nil && f.SizeBytes > maxCopyBytes {
		return ""
	}
	return v.DownloadURL()
}

// DownloadNote warns about an original before it is saved.
func (v postView) DownloadNote() string {
	switch f := v.Post.File; {
	case v.Post.Format == posts.FormatImage:
		return "The original may contain embedded location or device information."
	case f != nil && f.CSV != nil && f.CSV.FormulaCells > 0:
		return "Contains formula-like cells. Spreadsheet apps may evaluate them."
	}
	return ""
}

// FocusURL opens the artifact alone.
func (v postView) FocusURL() string {
	v.Focus = true
	return v.URL("")
}

func (v postView) ExitFocusURL() string {
	v.Focus = false
	return v.URL("")
}

// HasMarkdownH1 reports whether the sanitized Markdown body provides the page heading.
func (v postView) HasMarkdownH1() bool {
	body := string(v.Body)
	return strings.Contains(body, "<h1 ") || strings.Contains(body, "<h1>")
}

// PanelToggle opens Details or closes the current panel.
func (v postView) PanelToggle() string {
	switch {
	case v.Panel != "" && v.Post.IsHTML():
		return v.URL("none")
	case v.Panel != "":
		return v.URL("")
	default:
		return v.URL("details")
	}
}

// byline credits a post to its author's agent and persona.
type byline struct {
	Author string // author's display name; "" when unknown
}

func postURL(p posts.Post) string { return linkpreview.PostPath(p) }
