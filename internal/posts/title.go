package posts

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/markdown"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// TitleOrigin identifies the selected title input on check and creation.
type TitleOrigin string

const (
	TitleExplicit TitleOrigin = "explicit"
	TitleHeading  TitleOrigin = "heading"
	TitleHTML     TitleOrigin = "html_title"
	TitleFilename TitleOrigin = "filename"
)

func validateTitle(title string) error {
	if title == "" {
		return invalid("title", "supply a title when there is no usable heading, HTML title or filename")
	}
	if utf8.RuneCountInString(title) > MaxTitleRunes {
		return invalid("title", "must be at most 200 characters. Supply a shorter explicit title to override an inferred title")
	}
	if !utf8.ValidString(title) || strings.ContainsFunc(title, unicode.IsControl) {
		return invalid("title", "supply a valid UTF-8 title without control characters")
	}
	return nil
}

// ValidateFilename accepts a basename hint without a client path.
func ValidateFilename(name string) error {
	if name == "" {
		return nil
	}
	if name != strings.TrimSpace(name) || name == "." || name == ".." ||
		strings.ContainsAny(name, "/\\:") || strings.ContainsFunc(name, unicode.IsControl) ||
		!utf8.ValidString(name) || len(name) > 255 {
		return invalid("filename", "supply a safe basename including its extension, without a path, up to 255 UTF-8 bytes")
	}
	return nil
}

func (c *content) selectTitle(filename string) error {
	title, origin := c.title, TitleExplicit
	if title == "" {
		origin = TitleHeading
		switch c.format {
		case FormatPage, FormatMarkdown:
			title = c.rendered.LeadingTitle
		case FormatSlides:
			title = markdown.LeadingRenderedHeading(c.rendered.HTML, true)
		case FormatHTML, FormatDesign:
			title, origin = documentTitle(c.artifact), TitleHTML
		}
		title = singleLine(title)
		if title == "" {
			title, origin = singleLine(filename), TitleFilename
		}
	}
	if err := validateTitle(title); err != nil {
		if c.format.isStoredFile() && title == "" {
			return invalid("title", "supply a title or a safe file.name")
		}
		return err
	}
	c.title, c.titleOrigin = title, origin
	return nil
}

// documentTitle reads only direct HTML title children of the parsed head.
func documentTitle(source string) string {
	doc, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return ""
	}
	root := childElement(doc, atom.Html)
	if root == nil {
		return ""
	}
	head := childElement(root, atom.Head)
	if head == nil {
		return ""
	}
	title := childElement(head, atom.Title)
	if title == nil {
		return ""
	}
	var text strings.Builder
	for n := title.FirstChild; n != nil; n = n.NextSibling {
		if n.Type == html.TextNode {
			text.WriteString(n.Data)
		}
	}
	return text.String()
}

func childElement(parent *html.Node, tag atom.Atom) *html.Node {
	for n := parent.FirstChild; n != nil; n = n.NextSibling {
		if n.Type == html.ElementNode && n.DataAtom == tag {
			return n
		}
	}
	return nil
}
