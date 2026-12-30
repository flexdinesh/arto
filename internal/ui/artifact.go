package ui

import (
	"bytes"
	_ "embed"
	"fmt"
	"net/http"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Keep the kit independent of app.css: arbitrary agent class names must not
// depend on Tailwind's scan of application templates. Token values still have
// one source, shared with the application stylesheet.
//
//go:embed css/tokens.css
var artifactTokens string

//go:embed css/artifact-kit-v1.css
var artifactKitV1 string

// artifactCSP applies even when someone visits the document URL directly.
// The opaque origin keeps app DOM, cookies and storage inaccessible. HTTPS
// requests remain subject to normal CORS; no proxy or credentials are provided.
const artifactCSP = "default-src 'none'; script-src 'unsafe-inline' https: blob:; " +
	"style-src 'unsafe-inline' https:; img-src https: data: blob:; " +
	"font-src https: data:; media-src https: data: blob:; connect-src https:; " +
	"frame-src 'none'; object-src 'none'; worker-src 'none'; base-uri 'none'; " +
	"form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts"

// RenderArtifact serves authored code only as an isolated document, never as
// application template markup. Callers must authorize the post before calling
// this function. Source preparation finishes before any response is written.
func RenderArtifact(w http.ResponseWriter, r *http.Request, source string) error {
	if r.Context().Err() != nil {
		return r.Context().Err()
	}
	document, err := prepareArtifact(source)
	if err != nil {
		return err
	}
	if r.Context().Err() != nil {
		return r.Context().Err()
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", artifactCSP)
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), clipboard-read=(), clipboard-write=(), display-capture=(), fullscreen=()")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	// Manage's surrounding middleware denies framing. This response is the
	// isolated frame, so permit the app itself while denying other ancestors.
	h.Set("X-Frame-Options", "SAMEORIGIN")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return nil
	}
	_, err = w.Write(document)
	return err
}

func prepareArtifact(source string) ([]byte, error) {
	doc, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return nil, fmt.Errorf("ui: parse artifact: %w", err)
	}
	var root, head *html.Node
	for n := doc.FirstChild; n != nil; n = n.NextSibling {
		if n.Type == html.ElementNode && n.DataAtom == atom.Html && n.Namespace == "" {
			root = n
			break
		}
	}
	if root != nil {
		for n := root.FirstChild; n != nil; n = n.NextSibling {
			if n.Type == html.ElementNode && n.DataAtom == atom.Head && n.Namespace == "" {
				head = n
				break
			}
		}
	}
	if root == nil || head == nil {
		return nil, fmt.Errorf("ui: artifact must contain html and head elements")
	}
	kit := ""
	for _, a := range root.Attr {
		if a.Key == "data-arto-kit" {
			kit = a.Val
		}
	}
	if kit != "" && kit != "v1" {
		return nil, fmt.Errorf("ui: unsupported artifact kit %q", kit)
	}
	bootstrap, ok := assets["js/artifact-runtime.js"]
	if !ok || bytes.Contains(bytes.ToLower(bootstrap.data), []byte("</script")) {
		return nil, fmt.Errorf("ui: invalid artifact environment bootstrap")
	}
	// Insert before authored head contents: custom CSS can override the kit,
	// and the environment listener exists before any authored scripts execute.
	before := head.FirstChild
	charset := &html.Node{Type: html.ElementNode, Data: "meta", DataAtom: atom.Meta, Attr: []html.Attribute{{Key: "charset", Val: "utf-8"}}}
	head.InsertBefore(charset, before)
	if kit == "v1" {
		tokens := strings.Replace(artifactTokens, "@theme static {", ":root {", 1)
		tokens = strings.Replace(tokens, "--*: initial;", "", 1)
		head.InsertBefore(artifactTextNode(atom.Style, tokens), before)
		fonts, err := html.ParseFragment(bytes.NewReader(interactiveFonts(assets)), head)
		if err != nil {
			return nil, fmt.Errorf("ui: artifact fonts: %w", err)
		}
		for _, font := range fonts {
			head.InsertBefore(font, before)
		}
		head.InsertBefore(artifactTextNode(atom.Style, artifactKitV1), before)
	}
	head.InsertBefore(artifactTextNode(atom.Script, string(bootstrap.data)), before)
	var out bytes.Buffer
	if err := html.Render(&out, doc); err != nil {
		return nil, fmt.Errorf("ui: serialize artifact: %w", err)
	}
	return out.Bytes(), nil
}

func artifactTextNode(kind atom.Atom, text string) *html.Node {
	n := &html.Node{Type: html.ElementNode, Data: kind.String(), DataAtom: kind}
	n.AppendChild(&html.Node{Type: html.TextNode, Data: text})
	return n
}
