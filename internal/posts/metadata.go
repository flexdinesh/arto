package posts

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/markdown"
)

// PersonaRef is the persona information visible to an artifact reader.
type PersonaRef struct {
	Handle string `json:"handle"`
	Name   string `json:"name"`
}

// Metric is the primary quantity for a format. A zero value can be measured;
// unavailable metrics are omitted.
type Metric struct {
	Kind   string `json:"kind"`
	Value  int    `json:"value"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

func primaryMetric(format Format, words, lines, slides, screens, bytes int) *Metric {
	switch format {
	case FormatPage, FormatMarkdown:
		return &Metric{Kind: "words", Value: words}
	case FormatMermaid, FormatTXT, FormatLog:
		return &Metric{Kind: "lines", Value: lines}
	case FormatSlides:
		return &Metric{Kind: "slides", Value: slides}
	case FormatDesign:
		return &Metric{Kind: "screens", Value: screens}
	case FormatHTML, FormatJSON:
		return &Metric{Kind: "source_bytes", Value: bytes}
	}
	return nil
}

func (p Post) primaryMetric() *Metric {
	if p.Format == FormatImage && p.File != nil {
		return &Metric{Kind: "dimensions", Width: p.File.Width, Height: p.File.Height}
	}
	if p.Format == FormatCSV && p.File != nil && p.File.CSV != nil {
		return &Metric{Kind: "rows", Value: p.File.CSV.Rows}
	}
	return primaryMetric(p.Format, p.WordCount, p.sourceLineCount, p.slideCount, p.screenCount, p.ArtifactBytes)
}

// FileMetadata exposes the original's facts without its storage key or bytes.
type FileMetadata struct {
	Name            string          `json:"name"`
	SizeBytes       int64           `json:"byte_count"`
	SHA256          string          `json:"sha256"`
	MIME            string          `json:"mime,omitempty"`
	Width           int             `json:"width,omitempty"`
	Height          int             `json:"height,omitempty"`
	Image           *ImageFacts     `json:"image,omitempty"`
	OriginalWarning string          `json:"original_warning,omitempty"`
	Lines           int             `json:"lines"`
	LevelCounts     map[string]int  `json:"level_counts,omitempty"`
	JSONRoot        string          `json:"root_type,omitempty"`
	JSONCount       *int            `json:"top_level_count,omitempty"`
	JSONDepth       *int            `json:"max_depth,omitempty"`
	CSV             *CSVStats       `json:"csv,omitempty"`
	LogCounts       *LogLevelCounts `json:"-"`
}

func sourceLines(s string) int {
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

// Metadata is the shared reader-safe projection. Callers supply effective
// visibility for their mode and attach URLs using their transport's policy.
type Metadata struct {
	ID             string        `json:"id" jsonschema:"Stable artifact ID."`
	Title          string        `json:"title" jsonschema:"Stored title. Older artifacts can have a blank title."`
	DisplayTitle   string        `json:"display_title" jsonschema:"Title to show, with a read-only fallback for older untitled artifacts."`
	Summary        string        `json:"summary"`
	AltText        string        `json:"alt_text,omitempty"`
	Slug           string        `json:"slug"`
	CoverImageURL  string        `json:"cover_image_url"`
	CanonicalURL   string        `json:"canonical_url"`
	Format         string        `json:"format" jsonschema:"page, markdown, mermaid, slides, html, design, txt, log, json, csv or image."`
	Author         string        `json:"author" jsonschema:"Display name of the person who wrote the artifact."`
	Mine           bool          `json:"mine" jsonschema:"True when the connected user wrote it."`
	Persona        PersonaRef    `json:"persona"`
	Status         string        `json:"status" jsonschema:"draft or published."`
	Visibility     string        `json:"visibility" jsonschema:"link (anyone with the link once published) or private (only the user)."`
	Version        int           `json:"version" jsonschema:"Current version; pass as expected_version when updating."`
	CreatedAt      string        `json:"created_at"`
	UpdatedAt      string        `json:"updated_at"`
	PublishedAt    string        `json:"published_at,omitempty" jsonschema:"Time of first publication; absent if never published."`
	ArchivedAt     string        `json:"archived_at,omitempty" jsonschema:"Time it was archived; absent unless archived. Archived artifacts stay out of the library and search."`
	WordCount      int           `json:"word_count"`
	ReadingMinutes int           `json:"reading_minutes"`
	Metric         *Metric       `json:"metric,omitempty"`
	File           *FileMetadata `json:"file,omitempty"`
}

func (p Post) Metadata(userID, visibility string) Metadata {
	return Metadata{
		ID: p.ID, Title: p.Title, DisplayTitle: p.DisplayTitle(), Summary: p.Summary, AltText: p.AltText, Slug: p.Slug,
		CoverImageURL: p.CoverImageURL, CanonicalURL: p.CanonicalURL,
		Format: string(p.Format), Author: p.AuthorName, Mine: p.AuthorID == userID,
		Persona: PersonaRef{Handle: p.Persona.Handle, Name: p.Persona.Name},
		Status:  string(p.Status), Visibility: visibility, Version: p.Version,
		CreatedAt: metadataTime(p.CreatedAt), UpdatedAt: metadataTime(p.UpdatedAt), PublishedAt: metadataTime(p.PublishedAt),
		ArchivedAt: metadataTime(p.ArchivedAt),
		WordCount:  p.WordCount, ReadingMinutes: p.ReadingMinutes,
		Metric: p.primaryMetric(),
		File:   p.File,
	}
}

func metadataTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// DisplayTitle gives older untitled rows a bounded label without changing
// their stored title or reading arbitrary source as a title.
func (p Post) DisplayTitle() string {
	if strings.TrimSpace(p.Title) != "" {
		return p.Title
	}
	if summary := singleLine(p.Summary); summary != "" {
		return titleExcerpt(summary)
	}
	if lead := p.displayLead(); lead != "" {
		return lead
	}
	switch p.Format {
	case FormatMarkdown:
		return "Untitled Markdown"
	case FormatMermaid:
		return "Untitled Mermaid"
	case FormatTXT:
		return "Untitled TXT"
	case FormatLog:
		return "Untitled log"
	case FormatJSON:
		return "Untitled JSON"
	case FormatCSV:
		return "Untitled CSV"
	case FormatImage:
		return "Untitled image"
	case FormatSlides:
		return "Untitled Slides"
	case FormatHTML:
		return "Untitled HTML"
	case FormatDesign:
		return "Untitled design preview"
	default:
		return "Untitled Page"
	}
}

func (p Post) displayLead() string {
	const maxExcerptHTML = 8192
	body := p.BodyHTML
	count := 0
	for i := range body {
		if count == maxExcerptHTML {
			body = body[:i]
			break
		}
		count++
	}
	return titleExcerpt(markdown.Lead(body, excerptRunes))
}

func titleExcerpt(text string) string {
	if utf8.RuneCountInString(text) <= excerptRunes {
		return text
	}
	return truncateWords(text, excerptRunes-1)
}

// HasMatchingHeading leaves a matching authored H1 as the visible heading.
func (p Post) HasMatchingHeading() bool {
	return p.Title != "" && (p.Format == FormatPage || p.IsSlides()) &&
		singleLine(markdown.LeadingRenderedHeading(p.BodyHTML, p.IsSlides())) == p.Title
}
