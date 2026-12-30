// Package linkpreview decides what a shared link unfurls as: the Open Graph
// metadata of a link post or the site itself, and the card image
// (internal/ogimage) each one shows. It is pure: callers pass values they
// are allowed to show (a published link post) and get URLs, metadata and
// cards back. Adapters render the
// metadata and serve the card images; every rule lives here.
package linkpreview

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/ogimage"
	"github.com/flexdinesh/arto/internal/posts"
)

// Site is the instance a preview belongs to.
type Site struct {
	Name        string // wordmark and og:site_name
	Description string // the site card's line and description
	BaseURL     string // absolute http(s), no trailing slash
}

// Host is the site's host name without a "www." prefix, or "".
func (s Site) Host() string {
	u, err := url.Parse(s.BaseURL)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}

// Absolute resolves a site-relative path against BaseURL.
func (s Site) Absolute(p string) string { return s.BaseURL + p }

// Meta is one page's link preview. Image is absolute; Width, Height and
// ImageAlt are set only for generated cards, whose size is known.
type Meta struct {
	Type        string // "article" or "website"
	SiteName    string
	Title       string
	Description string // may be empty
	URL         string // the page's absolute URL
	Image       string
	ImageAlt    string
	ImageWidth  int
	ImageHeight int
	Published   time.Time // articles only
	Modified    time.Time // articles only
}

const postPathSeparator = "--"

// PostPath is a post's page path: /p/{slug}--{id}, or /p/{id} without a slug.
func PostPath(p posts.Post) string {
	id := url.PathEscape(p.ID)
	if p.Slug == "" {
		return "/p/" + id
	}
	return "/p/" + url.PathEscape(p.Slug) + postPathSeparator + id
}

// PostIDFromPathSegment extracts the ID from either form of PostPath's last
// segment. Callers validate the result before using it for a lookup.
func PostIDFromPathSegment(segment string) string {
	if i := strings.LastIndex(segment, postPathSeparator); i > 0 {
		return segment[i+len(postPathSeparator):]
	}
	return segment
}

// Card image routes. The adapter serving them reads the ids back with
// CardName; the ?v= query only busts caches.
const (
	postCardPrefix = "/og/p/"
	cardExt        = ".png"
	// SiteCardPath is the site card's route.
	SiteCardPath = "/og/site.png"
)

// CardFile is the last path segment of a card route for name.
func CardFile(name string) string { return name + cardExt }

// CardName returns the name in a card route's last segment, and whether the
// segment is a card file.
func CardName(file string) (string, bool) {
	name, ok := strings.CutSuffix(file, cardExt)
	return name, ok && name != ""
}

// CardVersion is a short digest of a card, so its URL changes whenever the
// content or layout changes. It also keys the library's generated thumbnails.
func CardVersion(c ogimage.Card) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d:%q:%q:%q:%q:%q:%q",
		ogimage.Version, c.Site, c.Host, c.Title, c.Excerpt, c.Byline, c.Meta))
	return hex.EncodeToString(sum[:6])
}

func cardURL(route string, c ogimage.Card) string { return route + "?v=" + CardVersion(c) }

// PostCardPath is the generated card's path for p (whatever its cover).
func PostCardPath(s Site, p posts.Post, author string) string {
	return postCardPath(p.ID, PostCard(s, p, author))
}

func postCardPath(id string, card ogimage.Card) string {
	return cardURL(postCardPrefix+CardFile(url.PathEscape(id)), card)
}

// SiteCardURLPath is the site card's path with its version.
func SiteCardURLPath(s Site) string { return cardURL(SiteCardPath, SiteCard(s)) }

// PostCard is the metadata-only card for an artifact, with the owner's
// display name when known.
func PostCard(s Site, p posts.Post, author string) ogimage.Card {
	return postCard(s, p.Metadata("", ""), author)
}

func postCard(s Site, m posts.Metadata, author string) ogimage.Card {
	return ogimage.Card{
		Site: s.Name, Host: s.Host(), Title: m.DisplayTitle,
		Byline: Byline(author, m.Persona.Name), Meta: artifactFact(posts.Format(m.Format), m.Metric),
	}
}

// Byline credits a post as the post page does: "Alice’s agent using Claude
// Ops persona", or "An agent using Claude Ops persona" when the owner is
// unknown.
func Byline(author, persona string) string {
	by := "An agent"
	if author != "" {
		by = author + "’s agent"
	}
	if persona == "" {
		return by
	}
	return by + " using " + persona + " persona"
}

// SiteCard is the card for pages that are not a link post:
// sign-in, and so every private or unknown link a signed-out visitor follows.
// It names nothing but the site.
func SiteCard(s Site) ogimage.Card {
	c := ogimage.Card{Site: s.Name, Host: s.Host(), Excerpt: s.Description}
	if c.Excerpt == "" {
		c.Title = s.Name
	}
	return c
}

// Post is the preview of p, which must be published with visibility link. author is
// the owner's display name, or "" when unknown. A raster cover is the image;
// otherwise the generated card is.
func Post(s Site, p posts.Post, author string) Meta {
	meta := p.Metadata("", "")
	card := postCard(s, meta, author)
	desc := strings.TrimSpace(meta.Summary)
	if desc == "" || strings.TrimSpace(meta.Title) == "" {
		// A supplied summary already provides the display title on legacy rows.
		desc = card.Meta
	}
	m := Meta{
		Type: "article", SiteName: s.Name, Title: meta.DisplayTitle, Description: desc,
		URL: s.Absolute(PostPath(p)), Published: p.PublishedAt, Modified: p.UpdatedAt,
	}
	if p.Format != posts.FormatImage {
		if cover, ok := CoverImage(s, p.CoverImageURL); ok {
			m.Image = cover
			return m
		}
	}
	m.Image, m.ImageAlt = s.Absolute(postCardPath(p.ID, card)), card.Title
	m.ImageWidth, m.ImageHeight = ogimage.Width, ogimage.Height
	return m
}

// SiteMeta is the site's preview for the page at path (sign-in, sign-up).
func SiteMeta(s Site, pagePath string) Meta {
	return Meta{
		Type: "website", SiteName: s.Name, Title: s.Name, Description: s.Description, URL: s.Absolute(pagePath),
		Image: s.Absolute(SiteCardURLPath(s)), ImageAlt: s.Name, ImageWidth: ogimage.Width, ImageHeight: ogimage.Height,
	}
}

// rasterExts are the cover formats link previews show; SVG is not one.
var rasterExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

// CoverImage returns the absolute URL of a cover a link preview can show: a
// site-relative /media/ image or an https image whose path ends in a raster
// extension. SVG, plain http and extension-less covers report false.
func CoverImage(s Site, cover string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(cover))
	if err != nil || cover == "" {
		return "", false
	}
	if !rasterExts[strings.ToLower(path.Ext(u.Path))] {
		return "", false
	}
	switch {
	case u.Scheme == "" && u.Host == "" && strings.HasPrefix(u.Path, "/media/"):
		return s.Absolute(u.String()), true
	case u.Scheme == "https" && u.Host != "":
		return u.String(), true
	}
	return "", false
}

// FormatLabel names an artifact format in the library and shared previews.
func FormatLabel(format posts.Format) string {
	switch format {
	case posts.FormatMarkdown:
		return "Markdown"
	case posts.FormatMermaid:
		return "Mermaid"
	case posts.FormatSlides:
		return "Slides"
	case posts.FormatHTML:
		return "HTML"
	case posts.FormatDesign:
		return "Design preview"
	case posts.FormatLog:
		return "Log"
	case posts.FormatTXT:
		return "TXT"
	case posts.FormatJSON:
		return "JSON"
	case posts.FormatCSV:
		return "CSV"
	case posts.FormatImage:
		return "Image"
	case posts.FormatPage, "":
		return "Page"
	default:
		return string(format)
	}
}

// MetricLabel describes a measured primary fact in its original unit.
func MetricLabel(metric *posts.Metric) string {
	if metric == nil {
		return ""
	}
	switch metric.Kind {
	case "words":
		return plural(metric.Value, "word", "words")
	case "lines":
		return plural(metric.Value, "line", "lines")
	case "slides":
		return plural(metric.Value, "slide", "slides")
	case "screens":
		return plural(metric.Value, "screen", "screens")
	case "rows":
		return plural(metric.Value, "data row", "data rows")
	case "source_bytes":
		return plural(metric.Value, "byte", "bytes")
	case "dimensions":
		return fmt.Sprintf("%d × %d", metric.Width, metric.Height)
	default:
		return ""
	}
}

func artifactFact(format posts.Format, metric *posts.Metric) string {
	label := FormatLabel(format)
	if fact := MetricLabel(metric); fact != "" {
		label += " · " + fact
	}
	return label
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
