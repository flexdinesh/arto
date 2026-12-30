package web

import (
	"fmt"
	"strings"

	"golang.org/x/net/html"
)

type slideEntry struct {
	Number int
	Title  string
}

// slideOutline uses only metadata emitted on the numbered sections by
// RenderSlides. A component's fallback headings never become destinations.
func slideOutline(bodyHTML string) []slideEntry {
	var slides []slideEntry
	z := html.NewTokenizer(strings.NewReader(bodyHTML))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return slides
		case html.StartTagToken:
			tag, more := z.TagName()
			if string(tag) != "section" {
				continue
			}
			var class, title string
			for more {
				var k, v []byte
				k, v, more = z.TagAttr()
				switch string(k) {
				case "class":
					class = string(v)
				case "data-slide-title":
					title = string(v)
				}
			}
			if class == "slide" {
				n := len(slides) + 1
				if title == "" {
					title = fmt.Sprintf("Slide %d", n)
				}
				slides = append(slides, slideEntry{Number: n, Title: title})
			}
		}
	}
}

// tocItem is one entry of a post's table of contents.
type tocItem struct {
	ID    string
	Text  string
	Level int // 2 or 3
}

// tableOfContents lists the h2 and h3 headings of a rendered post body that
// carry an id (internal/markdown adds them). Posts with fewer than two such
// headings get none: a contents list with one entry is noise.
func tableOfContents(bodyHTML string) []tocItem {
	var items []tocItem
	var cur *tocItem
	var text strings.Builder
	inAnchor := false
	skipDepth := 0
	z := html.NewTokenizer(strings.NewReader(bodyHTML))
	for {
		switch z.Next() {
		case html.ErrorToken:
			if len(items) < 2 {
				return nil
			}
			return items
		case html.StartTagToken:
			name, hasAttr := z.TagName()
			if skipDepth > 0 {
				if string(name) == "div" {
					skipDepth++
				}
				continue
			}
			if string(name) == "div" {
				for hasAttr {
					var k, v []byte
					k, v, hasAttr = z.TagAttr()
					if string(k) == "class" && strings.Contains(" "+string(v)+" ", " post-component__fallback ") {
						skipDepth = 1
					}
				}
				continue
			}
			if cur != nil && string(name) == "a" {
				for hasAttr {
					var k, v []byte
					k, v, hasAttr = z.TagAttr()
					if string(k) == "class" && string(v) == "heading-anchor" {
						inAnchor = true
					}
				}
				continue
			}
			level := headingLevel(string(name))
			if level == 0 || cur != nil {
				continue
			}
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				if string(k) == "id" && len(v) > 0 {
					cur = &tocItem{ID: string(v), Level: level}
				}
			}
			text.Reset()
		case html.TextToken:
			if cur != nil && !inAnchor {
				text.Write(z.Text())
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if string(name) == "a" {
				inAnchor = false
			}
			if skipDepth > 0 {
				if string(name) == "div" {
					skipDepth--
				}
				continue
			}
			if cur != nil && headingLevel(string(name)) == cur.Level {
				cur.Text = strings.Join(strings.Fields(text.String()), " ")
				if cur.Text != "" {
					items = append(items, *cur)
				}
				cur = nil
			}
		}
	}
}

func headingLevel(tag string) int {
	switch tag {
	case "h2":
		return 2
	case "h3":
		return 3
	}
	return 0
}
