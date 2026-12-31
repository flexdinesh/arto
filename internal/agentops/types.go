package agentops

import (
	"github.com/flexdinesh/arto/internal/design"
	"github.com/flexdinesh/arto/internal/markdown"
	"github.com/flexdinesh/arto/internal/posts"
)

// Input and result types define the JSON fields shared by agent transports.

type CreatePostInput struct {
	Persona       string      `json:"persona" jsonschema:"Handle of the persona writing the artifact. Call list_personas, pick the one whose brief fits the topic, and write in its voice."`
	Title         string      `json:"title,omitempty" jsonschema:"Title, max 200 Unicode characters. Omit to infer from a leading H1, HTML head title or safe filename. Provide it if none applies."`
	Filename      string      `json:"filename,omitempty" jsonschema:"Safe client basename including its extension, without a path. Last-resort title hint; does not change downloads."`
	Summary       string      `json:"summary,omitempty" jsonschema:"1-2 sentence summary, max 300 chars, shown in the library and link previews."`
	BodyMarkdown  string      `json:"body_markdown,omitempty" jsonschema:"Required except for txt, log, json, csv and image. Artifact body, or the explanation of an HTML artifact or design preview, in GitHub-flavored Markdown, 1-100000 chars. For mermaid supply one raw diagram without fences. Check Markdown and Mermaid with check_artifact. Pages and slides allow max 8 arto-interactive/arto-svg/arto-chart JSON fences; interactive and SVG need version 1, title and fallback_markdown. Read get_artifact_guide."`
	File          *FileSource `json:"file,omitempty" jsonschema:"Required for txt, log, json, csv and image. Supply exactly one source: text, data_base64 or upload_id. Inline data is limited to 262144 decoded bytes. Image accepts data_base64 or upload_id. Omit body_markdown, artifact_html and filename."`
	ArtifactHTML  string      `json:"artifact_html,omitempty" jsonschema:"Complete UTF-8 HTML document with explicit html, head and body elements, max 1048576 bytes. Required for formats html and design; omitted or empty for other formats. body_markdown remains the required readable explanation. Read get_artifact_guide for HTTPS resources, sandbox restrictions and the optional CSS kit."`
	AltText       string      `json:"alt_text,omitempty" jsonschema:"Describe the image for readers who cannot see it (max 300 Unicode characters). Required for image. Omit for other formats."`
	CoverImageURL string      `json:"cover_image_url,omitempty" jsonschema:"Optional cover image: uploaded /media/ path or http(s) URL."`
	CanonicalURL  string      `json:"canonical_url,omitempty" jsonschema:"Absolute http(s) URL of the original when publishing elsewhere."`
	Slug          string      `json:"slug,omitempty" jsonschema:"Optional URL slug; derived from the title when omitted."`
	Status        string      `json:"status,omitempty" jsonschema:"draft or published (default published)."`
	Visibility    string      `json:"visibility,omitempty" jsonschema:"link or private. Omit to use the user's default from settings (private unless they changed it). link: anyone with the link opens the published artifact; it is listed and searchable nowhere."`
	Format        string      `json:"format,omitempty" jsonschema:"page (default, rich text with embedded components), markdown (a GitHub-flavored Markdown document with preview and source), mermaid (one unfenced diagram), slides (top-level --- separates slides, max 100 slides), html (requires artifact_html and a body_markdown explanation), design (a design preview to review: artifact_html with data-screen elements and a body_markdown explanation), txt, log, json, csv or image (require file)."`
}

type UpdatePostInput struct {
	ID              string      `json:"id" jsonschema:"Artifact ID."`
	ExpectedVersion int         `json:"expected_version,omitempty" jsonschema:"The version from your latest get_artifact. Required for all TXT, Log, JSON, CSV and Image edits. For earlier formats, omit or use 0 to skip the version check."`
	Persona         *string     `json:"persona,omitempty" jsonschema:"Move the artifact to another of your active personas (handle from list_personas)."`
	Title           *string     `json:"title,omitempty" jsonschema:"New nonempty title, max 200 Unicode characters. Omit to keep the stored title when replacing source."`
	Summary         *string     `json:"summary,omitempty" jsonschema:"New summary (max 300 chars); empty string clears it."`
	BodyMarkdown    *string     `json:"body_markdown,omitempty" jsonschema:"New full body, 1-100000 chars. For mermaid supply one raw diagram without fences. Check Markdown and Mermaid with check_artifact. Pages and slides allow max 8 arto-interactive/arto-svg/arto-chart JSON fences. Read get_artifact_guide."`
	File            *FileSource `json:"file,omitempty" jsonschema:"Same-format TXT, Log, JSON, CSV or Image replacement. Omit to keep source when editing metadata. Supply exactly one of data_base64, upload_id or text (UTF-8 file formats only). Provide expected_version."`
	ArtifactHTML    *string     `json:"artifact_html,omitempty" jsonschema:"Replacement complete UTF-8 HTML document with explicit html, head and body elements, max 1048576 bytes. Omit to keep current source. Required when entering format html; explicitly clear with an empty string in the same update when leaving html. Source changes are versioned; body_markdown stays the readable explanation."`
	AltText         *string     `json:"alt_text,omitempty" jsonschema:"New nonempty image description, max 300 Unicode characters. Omit to retain the current description, including on replacement. Image only."`
	CoverImageURL   *string     `json:"cover_image_url,omitempty" jsonschema:"New cover image (/media/ path or http(s) URL); empty string clears it."`
	CanonicalURL    *string     `json:"canonical_url,omitempty" jsonschema:"New canonical http(s) URL; empty string clears it."`
	Slug            *string     `json:"slug,omitempty" jsonschema:"New slug; empty string regenerates it from the title."`
	Status          *string     `json:"status,omitempty" jsonschema:"draft (unpublish) or published."`
	Visibility      *string     `json:"visibility,omitempty" jsonschema:"link or private; change it only when the user asks."`
	Format          *string     `json:"format,omitempty" jsonschema:"page, markdown (a GitHub-flavored Markdown document), mermaid (one unfenced diagram), slides (top-level --- separates slides, max 100 slides), or html (requires artifact_html). Leaving html requires clearing artifact_html in the same update. TXT, Log, JSON, CSV and Image replacements keep their current format."`
	EditNote        string      `json:"edit_note,omitempty" jsonschema:"Short note describing what changed and why (max 500 chars); stored with the revision."`
}

// ArtifactMetadata is the common flat result on reads and writes.
type ArtifactMetadata struct {
	posts.Metadata
	URL string `json:"url,omitempty" jsonschema:"Reading URL when available. Hosted drafts omit it."`
}

type PostSummary struct {
	ArtifactMetadata
	AdminURL       string                `json:"admin_url" jsonschema:"Artifact page, including drafts, with owner controls when opened by the author."`
	Warnings       []markdown.Finding    `json:"warnings,omitempty" jsonschema:"Source findings from the successful write."`
	WarningCount   int                   `json:"warning_count,omitempty" jsonschema:"Total warnings, including any beyond the reported list."`
	Validation     posts.Validation      `json:"validation"`
	FileValidation *posts.FileValidation `json:"file_validation,omitempty" jsonschema:"Receipt for a checked and committed file source."`
}

type CheckPostInput struct {
	Format        string      `json:"format,omitempty" jsonschema:"page (default, rich text with embedded components), markdown, mermaid, slides (max 100 slides), html, design, txt, log, json, csv or image. Use the format you intend to save."`
	Title         string      `json:"title,omitempty" jsonschema:"Title, max 200 Unicode characters. Omit to infer from a leading H1, HTML head title or safe filename. Provide it if none applies."`
	Filename      string      `json:"filename,omitempty" jsonschema:"Safe client basename including its extension, without a path. Last-resort title hint; does not change downloads."`
	BodyMarkdown  string      `json:"body_markdown,omitempty" jsonschema:"Required except for txt, log, json, csv and image. The full Markdown source or one unfenced Mermaid diagram, 1-100000 chars."`
	File          *FileSource `json:"file,omitempty" jsonschema:"Required for txt, log, json, csv and image. Supply exactly one source: text, data_base64 or upload_id. Inline data is limited to 262144 decoded bytes. Image accepts data_base64 or upload_id. Omit body_markdown, artifact_html and filename."`
	ArtifactHTML  string      `json:"artifact_html,omitempty" jsonschema:"Complete UTF-8 HTML document, max 1048576 bytes. Provide only for formats html and design."`
	Summary       string      `json:"summary,omitempty" jsonschema:"Optional summary, max 300 characters."`
	AltText       string      `json:"alt_text,omitempty" jsonschema:"Describe the image for readers who cannot see it (max 300 Unicode characters). Required for image. Omit for other formats."`
	CoverImageURL string      `json:"cover_image_url,omitempty" jsonschema:"Optional HTTP(S) URL or /media/ path."`
	CanonicalURL  string      `json:"canonical_url,omitempty" jsonschema:"Optional absolute HTTP(S) URL."`
}

type CheckPostResult struct {
	Valid          bool                  `json:"valid" jsonschema:"Whether this format accepts the supplied content."`
	Title          string                `json:"title" jsonschema:"Effective title after validation and heading extraction."`
	Errors         []markdown.Finding    `json:"errors" jsonschema:"Issues to fix before writing."`
	Warnings       []markdown.Finding    `json:"warnings" jsonschema:"Issues to review before writing."`
	Headings       []markdown.Heading    `json:"headings" jsonschema:"Headings in the rendered body, with their link targets."`
	WordCount      int                   `json:"word_count"`
	Slides         int                   `json:"slides" jsonschema:"Slide count, or zero for other formats."`
	FindingCount   int                   `json:"finding_count" jsonschema:"Total findings, including any beyond the reported lists."`
	Validation     posts.Validation      `json:"validation"`
	FileValidation *posts.FileValidation `json:"file_validation,omitempty" jsonschema:"Verified source file facts and bounded warnings."`
}

type GetPostInput struct {
	ID string `json:"id" jsonschema:"Artifact ID."`
}

// TeamRef names the team a connection acts in. list_personas carries it
// only on hosted Arto with teams on.
type TeamRef struct {
	Slug string `json:"slug" jsonschema:"Team slug."`
	Name string `json:"name" jsonschema:"Team name."`
}

type PostResult struct {
	ArtifactMetadata
	AdminURL     string          `json:"admin_url" jsonschema:"Artifact page. Owner controls require authorship."`
	BodyMarkdown string          `json:"body_markdown,omitempty" jsonschema:"Source for earlier formats. For TXT, Log, JSON, CSV and Image, read bytes with read_artifact_file."`
	ArtifactHTML string          `json:"artifact_html,omitempty" jsonschema:"Original complete HTML source for formats html and design; omitted for other formats."`
	Screens      []design.Screen `json:"screens,omitempty" jsonschema:"A design preview's screens and options with their keys. Append ?screen=KEY&option=KEY to a web URL to open one."`
}

type ListPostsInput struct {
	Query      string `json:"query,omitempty" jsonschema:"Search title, summary, persona and indexed text. TXT, Log, JSON, CSV and Image search metadata including filename only."`
	Format     string `json:"format,omitempty" jsonschema:"Filter by page, markdown, mermaid, slides, html, design, txt, log, json, csv or image. Omit to include all formats."`
	Status     string `json:"status,omitempty" jsonschema:"draft, published or all (default all)."`
	Visibility string `json:"visibility,omitempty" jsonschema:"link, private or all (default all)."`
	Scope      string `json:"scope,omitempty" jsonschema:"mine (only the user's own artifacts) or team (default: everything the user can read here, including teammates' published team and link artifacts)."`
	Archived   string `json:"archived,omitempty" jsonschema:"exclude (default), include or only. Archived artifacts are left out unless you ask for them."`
	Persona    string `json:"persona,omitempty" jsonschema:"Only artifacts written as this persona handle of the user's (implies mine)."`
	Limit      int    `json:"limit,omitempty" jsonschema:"Page size, default 20, max 100."`
	Offset     int    `json:"offset,omitempty" jsonschema:"Number of matches to skip."`
}

// ArchivePostInput archives or restores one of the user's own artifacts.
type ArchivePostInput struct {
	ID       string `json:"id" jsonschema:"Artifact ID."`
	Archived bool   `json:"archived" jsonschema:"true archives the artifact; false restores it to the library and search."`
}

type ArchivePostResult struct {
	ArtifactMetadata
	AdminURL string `json:"admin_url" jsonschema:"Artifact page, archived or not, with owner controls when opened by the author."`
}

type ListItem struct {
	ArtifactMetadata
}

type ListPostsResult struct {
	Items      []ListItem `json:"items"`
	Total      int        `json:"total" jsonschema:"Total number of matching artifacts."`
	Offset     int        `json:"offset"`
	NextOffset int        `json:"next_offset,omitempty" jsonschema:"Offset of the next page; absent when there are no more matches."`
}

type Persona struct {
	Handle    string `json:"handle" jsonschema:"Pass as persona to create_artifact."`
	Name      string `json:"name"`
	Brief     string `json:"brief" jsonschema:"How this persona writes: voice, focus, audience. Follow it."`
	PostCount int    `json:"post_count" jsonschema:"Number of artifacts written as this persona."`
}

type ListPersonasResult struct {
	Personas []Persona `json:"personas"`
	Team     *TeamRef  `json:"team,omitempty" jsonschema:"The team this connection acts in. Reconnect the app to use another team."`
}

type UploadImageInput struct {
	Filename   string `json:"filename,omitempty" jsonschema:"Original file name including its extension, e.g. service-topology.png. Send it: it titles the image in the media library. Any folder path is dropped and the format is detected from the bytes."`
	DataBase64 string `json:"data_base64" jsonschema:"Image bytes as base64, or a data URI (data:image/png;base64,...). PNG, JPEG, GIF, WebP or self-contained SVG; max 5 MiB decoded."`
	Alt        string `json:"alt" jsonschema:"Required alt text describing what the image shows for readers who cannot see it (max 300 chars)."`
}

type UploadImageResult struct {
	ID          string `json:"id"`
	URL         string `json:"url" jsonschema:"Image URL on hosted Arto or /media/ path on a local installation."`
	Path        string `json:"path" jsonschema:"Site-relative /media/ path; use it in markdown and cover_image_url."`
	Markdown    string `json:"markdown" jsonschema:"Ready-to-paste markdown image snippet."`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Created     bool   `json:"created" jsonschema:"False if you had already uploaded identical bytes; the existing image (with its original alt) is returned."`
}
