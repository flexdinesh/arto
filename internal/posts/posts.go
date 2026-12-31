// Package posts implements the post domain: validation, persistence, feeds,
// search and revisions.
package posts

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/design"
	"github.com/flexdinesh/arto/internal/markdown"
)

// Status is a post's publication state.
type Status string

const (
	StatusDraft     Status = "draft"
	StatusPublished Status = "published"
)

func (s Status) valid() bool { return s == StatusDraft || s == StatusPublished }

// Visibility decides who reads a published post, in ADR 0042 order:
// private (its author) < team (members of the post's team) < link (anyone
// with the link; listed and searchable nowhere outside the author's library).
type Visibility string

const (
	VisibilityPrivate Visibility = "private"
	// VisibilityTeam exists only with Options.Teams: members of the post's
	// team read it once published.
	VisibilityTeam Visibility = "team"
	VisibilityLink Visibility = "link"
)

// VisibilityMessage is the validation message for a value outside allowed,
// e.g. "must be private or link"; transports show it as is.
func VisibilityMessage(allowed []Visibility) string {
	names := make([]string, len(allowed))
	for i, v := range allowed {
		names[i] = string(v)
	}
	switch n := len(names); n {
	case 0:
		return "must be empty"
	case 1:
		return "must be " + names[0]
	default:
		return "must be " + strings.Join(names[:n-1], ", ") + " or " + names[n-1]
	}
}

// Format is how a post reads.
type Format string

const (
	FormatPage     Format = "page"
	FormatSlides   Format = "slides"
	FormatHTML     Format = "html"
	FormatDesign   Format = "design"
	FormatMarkdown Format = "markdown"
	FormatMermaid  Format = "mermaid"
)

// hasDocument reports whether artifact_html holds the format's source.
func (f Format) hasDocument() bool { return f == FormatHTML || f == FormatDesign }

func (f Format) valid() bool {
	switch f {
	case FormatPage, FormatSlides, FormatHTML, FormatDesign, FormatMarkdown, FormatMermaid, FormatTXT, FormatLog, FormatJSON, FormatCSV, FormatImage:
		return true
	default:
		return false
	}
}

const formatMessage = "must be page, slides, html, design, markdown, mermaid, txt, log, json, csv or image"

var (
	ErrNotFound = errors.New("posts: not found")
	ErrConflict = errors.New("posts: conflict")
)

// Actor is the user acting in one team (ADR 0042). Both fields are
// required: an empty one is a *ValidationError on "user" or "team". Every
// team-scoped op checks in SQL that UserID is an enabled member of TeamID.
type Actor struct{ UserID, TeamID string }

// Scope selects which of the team's posts a list, search or count covers.
type Scope string

const (
	// ScopeMine is the actor's own posts in the team; "" means mine.
	ScopeMine Scope = "mine"
	// ScopeTeam is everything the actor may read in the team: their own
	// posts and the team's published team and link posts. With teams off it
	// is the actor's own posts.
	ScopeTeam Scope = "team"
)

// Archived selects archived posts in a list or search (ADR 0065). The zero
// value leaves them out.
type Archived string

const (
	ArchivedInclude Archived = "include"
	ArchivedOnly    Archived = "only"
)

// ValidationError reports an invalid input field. Use errors.As to detect it.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalid(field, msg string) error { return &ValidationError{Field: field, Message: msg} }

// Persona is a voice its owner writes as. PostCount counts all of its posts,
// any status; Brief and PostCount are only populated by the persona ops, not
// on a Post.
type Persona struct {
	Handle    string
	Name      string
	Brief     string
	Archived  bool
	PostCount int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// PersonaInput creates or replaces a persona's editable fields.
type PersonaInput struct {
	Handle string
	Name   string
	Brief  string
}

// Post is a stored post. BodyHTML is sanitized; BodyText is its plain text
// for search and word counts (markdown.Rendered.Text). AuthorID is the
// writing user's id and AuthorName their display name.
type Post struct {
	ID           string
	AuthorID     string
	AuthorName   string
	Slug         string
	Title        string
	Summary      string
	AltText      string
	BodyMarkdown string
	// ArtifactHTML is untrusted, executable source. Only single-post reads
	// populate it; listings omit it. It must only be served in a sandbox.
	ArtifactHTML    string
	ArtifactBytes   int
	File            *FileMetadata
	sourceLineCount int
	slideCount      int
	screenCount     int
	BodyHTML        string
	BodyText        string
	Persona         Persona
	CoverImageURL   string
	CanonicalURL    string
	Status          Status
	Visibility      Visibility
	// TeamID is the post's team; a post never changes team.
	TeamID         string
	Format         Format
	Version        int
	WordCount      int
	ReadingMinutes int
	CreatedAt      time.Time
	UpdatedAt      time.Time
	PublishedAt    time.Time // zero if never published
	ArchivedAt     time.Time // zero unless archived
	// Findings and FindingCount describe the submitted source on create or
	// update. They are transient and omitted from reads.
	Findings     []markdown.Finding
	FindingCount int
	Validation   Validation
}

const excerptRunes = 200

// Excerpt returns the summary, or a word-boundary prefix of the body's
// running text (markdown.Lead: no code, diagrams or footnotes). A title-less
// post with no running text (only a code block, say) falls back to its body
// text, since the excerpt is what names it on a card; a titled one gets "".
func (p Post) Excerpt() string { return excerpt(p.Title, p.Summary, p.BodyHTML, p.BodyText) }

func excerpt(title, summary, bodyHTML, bodyText string) string {
	if summary != "" {
		return summary
	}
	if lead := markdown.Lead(bodyHTML, excerptRunes); lead != "" || title != "" {
		return truncateWords(lead, excerptRunes)
	}
	return truncateWords(bodyText, excerptRunes)
}

// IsSlides reports whether the post is a slide deck.
func (p Post) IsSlides() bool { return p.Format == FormatSlides }

// IsHTML reports whether the post opens as a sandboxed HTML artifact.
func (p Post) IsHTML() bool { return p.Format == FormatHTML }

// IsDesign reports whether the post is a design preview: a sandboxed HTML
// document read one screen at a time.
func (p Post) IsDesign() bool { return p.Format == FormatDesign }

// HasDocument reports whether the source is ArtifactHTML, not BodyMarkdown.
func (p Post) HasDocument() bool { return p.Format.hasDocument() }

// Screens lists a design preview's screens; nil for other formats and for
// listings, which omit the source.
func (p Post) Screens() []design.Screen {
	if !p.IsDesign() || p.ArtifactHTML == "" {
		return nil
	}
	screens, err := design.Parse(p.ArtifactHTML)
	if err != nil {
		return nil
	}
	return screens
}

// IsMermaid reports whether the body is a standalone Mermaid file.
func (p Post) IsMermaid() bool { return p.Format == FormatMermaid }

// IsFile reports whether readers can inspect and download the original source.
func (p Post) IsFile() bool { return p.IsMarkdown() || p.IsMermaid() || p.Format.IsReadableFile() }

// IsMarkdown reports whether the post is a Markdown document.
func (p Post) IsMarkdown() bool { return p.Format == FormatMarkdown }

// Slides returns the number of slides in a deck; 0 for a page.
func (p Post) Slides() int {
	if !p.IsSlides() {
		return 0
	}
	return markdown.SlideCount(p.BodyHTML)
}

// IsPublished reports whether the post is published.
func (p Post) IsPublished() bool { return p.Status == StatusPublished }

// IsArchived reports whether the post is left out of the library and search.
func (p Post) IsArchived() bool { return !p.ArchivedAt.IsZero() }

// IsLink reports whether anyone with the link may read the post once it is
// published.
func (p Post) IsLink() bool { return p.Visibility == VisibilityLink }

// IsTeam reports whether members of the post's team may read it once it is
// published.
func (p Post) IsTeam() bool { return p.Visibility == VisibilityTeam }

func truncateWords(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	cut := string(runes[:n])
	if i := strings.LastIndexByte(cut, ' '); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:-") + "…"
}

func readingMinutes(words int) int {
	return max(1, (words+219)/220)
}

// CreateInput creates a post by Actor in its team as one of the actor's
// active personas. Status defaults to published; Visibility defaults to the
// actor's default in the team (see DefaultVisibility); Format defaults to page. Via names the credential making the change
// (e.g. "web", "oauth:connection-id") and is recorded on the revision.
type CreateInput struct {
	Actor         Actor
	Persona       string
	Title         string
	Filename      string
	Summary       string
	AltText       string `json:",omitempty"`
	BodyMarkdown  string
	ArtifactHTML  string
	Slug          string
	CoverImageURL string
	CanonicalURL  string
	Status        Status
	Visibility    Visibility
	Format        Format
	Via           string
}

// UpdateInput changes the actor's own post. Nil fields are left unchanged.
// ExpectedVersion 0 skips the optimistic concurrency check. Persona moves the
// post to another active persona; Format re-renders the body in the new
// format. PreserveSlug keeps the address when Slug is omitted. Via is
// recorded on the revision.
type UpdateInput struct {
	Actor           Actor
	ID              string
	ExpectedVersion int
	Persona         *string
	Title           *string
	Summary         *string
	AltText         *string `json:",omitempty"`
	BodyMarkdown    *string
	ArtifactHTML    *string
	Slug            *string
	PreserveSlug    bool
	CoverImageURL   *string
	CanonicalURL    *string
	Status          *Status
	Visibility      *Visibility
	Format          *Format
	EditNote        string
	Via             string
}

// Revision is a snapshot written on every create, update, status and
// visibility change. TeamID and TeamName record a team audience as it was
// at that version (the name is a snapshot, not a lookup).
type Revision struct {
	PostID        string
	Version       int
	Title         string
	Summary       string
	AltText       string
	Slug          string
	CoverImageURL string
	CanonicalURL  string
	// MetadataRecorded is false for older snapshots without address or URL fields.
	MetadataRecorded bool
	BodyMarkdown     string
	// ArtifactHTML is populated by Revision, not the Revisions listing.
	ArtifactHTML string
	Status       Status
	Visibility   Visibility
	TeamID       string
	TeamName     string
	Format       Format
	EditNote     string
	Via          string
	CreatedAt    time.Time
}

// Page is a feed page. NextCursor is empty at the end.
type Page struct {
	Posts      []Post
	NextCursor string
}

// FeedQuery selects published posts in the actor's team under Scope,
// newest first. Persona filters by handle.
type FeedQuery struct {
	Actor   Actor
	Scope   Scope
	Cursor  string
	Persona string
	Limit   int
}

// SearchQuery searches published posts in the actor's team under Scope.
type SearchQuery struct {
	Actor    Actor
	Scope    Scope
	Archived Archived
	Q        string
	Cursor   string
	Limit    int
}

// SearchHit is a search result. Snippet is HTML-escaped text with matches
// wrapped in <mark>; it is safe to embed as HTML.
type SearchHit struct {
	Post
	Snippet string
}

// SearchPage is a page of search hits. NextCursor is empty at the end.
type SearchPage struct {
	Hits       []SearchHit
	NextCursor string
}

// AdminQuery lists posts in the actor's team under Scope, any status the
// actor may read. Sort is one of updated (default), created, published,
// title. Status is "", draft or published; Visibility is one of
// Service.Visibilities or ""; with teams off, private also matches team
// posts, which then read as private to their author. Set Format for one
// format or Formats to match any selected format. Leave both empty for
// all active formats. Persona filters by handle.
type AdminQuery struct {
	Actor      Actor
	Scope      Scope
	Q          string
	Status     string
	Visibility string
	Format     string
	Formats    []Format
	Persona    string
	Archived   Archived
	Sort       string
	Offset     int
	Limit      int
}

// AdminPage is a page of admin results with the total match count.
type AdminPage struct {
	Posts []Post
	Total int
}

// Stats summarizes the posts in an actor's team under a scope. Personas
// counts the actor's own, archived ones included. Archived posts are left out
// of every other count.
type Stats struct {
	Collections int
	Series      int
	Posts       int
	Published   int
	Drafts      int
	Link        int
	Private     int
	Pages       int
	Slides      int
	HTML        int
	Design      int
	Markdown    int
	Mermaid     int
	TXT         int
	Log         int
	JSON        int
	CSV         int
	Image       int
	Personas    int
	LastPostAt  time.Time // zero if no posts
}
