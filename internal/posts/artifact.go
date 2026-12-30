package posts

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// validateArtifact checks the authoring contract, not whether the program is
// safe or correct. The transport must always serve source in an opaque-origin
// sandbox. Source is never sanitized or normalized before storage.
func validateArtifact(format Format, source string) error {
	if !format.hasDocument() {
		if source != "" {
			return invalid("artifact_html", "must be empty unless format is html or design; clear artifact_html explicitly when changing format")
		}
		return nil
	}
	if strings.TrimSpace(source) == "" {
		return invalid("artifact_html", "required for "+string(format)+" format: provide a complete HTML document")
	}
	if len(source) > MaxArtifactHTMLBytes {
		return invalid("artifact_html", fmt.Sprintf("must be at most %d bytes", MaxArtifactHTMLBytes))
	}
	if !utf8.ValidString(source) || strings.ContainsRune(source, '\x00') {
		return invalid("artifact_html", "must be valid UTF-8 without null characters")
	}
	// A tokenizer distinguishes actual document elements from lookalikes in
	// comments, raw script text and escaped strings. Browsers may repair other
	// markup mistakes; requiring the document elements keeps the API explicit.
	z := html.NewTokenizer(strings.NewReader(source))
	stage := 0
	for {
		switch z.Next() {
		case html.ErrorToken:
			if z.Err() != io.EOF || stage != 3 {
				return invalid("artifact_html", "must be a complete HTML document with html, head and body elements in order")
			}
			return nil
		case html.StartTagToken, html.SelfClosingTagToken:
			token := z.Token()
			next := 0
			switch token.Data {
			case "html":
				next = 1
				for _, attr := range token.Attr {
					if attr.Key == "data-arto-kit" && attr.Val != "" && attr.Val != "v1" {
						return invalid("artifact_html", "data-arto-kit must be v1 or omitted")
					}
				}
			case "head":
				next = 2
			case "body":
				next = 3
			}
			if next != 0 {
				if next != stage+1 {
					return invalid("artifact_html", "must be a complete HTML document with html, head and body elements in order")
				}
				stage = next
			}
		}
	}
}
