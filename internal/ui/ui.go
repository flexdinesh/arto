// Package ui embeds arto's shared static assets (CSS, JS, fonts, icons),
// serves them under /static/, and provides fingerprinted asset URLs,
// template helpers, shared partials and page rendering for the web, admin
// and account adapters.
package ui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed static
var staticFS embed.FS

// hashLen is the number of hex characters of the content hash used as the
// cache-busting fingerprint.
const hashLen = 12

const (
	cacheImmutable = "public, max-age=31536000, immutable"
	cacheShort     = "public, max-age=300"
)

type asset struct {
	data        []byte
	hash        string
	contentType string
	gzipped     func() []byte // nil when compressing does not pay
}

// assets maps a path relative to static/ (e.g. "css/site.css") to its bytes,
// plus the generated app icons (icons/*.png). Built once at init; read-only
// afterwards.
var assets = mustLoad(staticFS)

// cssURL matches url("…"), url('…') and url(…) references inside CSS.
var cssURL = regexp.MustCompile(`url\(\s*(["']?)([^"')]+)(["']?)\s*\)`)

func mustLoad(fsys fs.FS) map[string]asset {
	out, err := load(fsys)
	if err == nil {
		err = addAppIcons(out)
	}
	if err != nil {
		panic(fmt.Sprintf("ui: loading embedded assets: %v", err))
	}
	for p, a := range out {
		if compressible(a.contentType) {
			a.gzipped = sync.OnceValue(func() []byte { return compress(a.data) })
			out[p] = a
		}
	}
	return out
}

// compressible reports whether an asset is text. Fonts and PNGs are already
// compressed.
func compressible(contentType string) bool {
	return strings.HasPrefix(contentType, "text/") || contentType == "image/svg+xml" || contentType == "application/json"
}

// compress returns data gzipped, or nil when that is no smaller.
func compress(data []byte) []byte {
	var buf bytes.Buffer
	w, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil
	}
	if _, err := w.Write(data); err != nil || w.Close() != nil || buf.Len() >= len(data) {
		return nil
	}
	return buf.Bytes()
}

// acceptsGzip reports whether the client takes gzip (RFC 9110 12.5.3).
func acceptsGzip(r *http.Request) bool {
	accepts := false
	for part := range strings.SplitSeq(strings.Join(r.Header.Values("Accept-Encoding"), ","), ",") {
		coding, params, _ := strings.Cut(part, ";")
		name := strings.TrimSpace(coding)
		if !strings.EqualFold(name, "gzip") && name != "*" {
			continue
		}
		weight, ok := strings.CutPrefix(strings.ReplaceAll(params, " ", ""), "q=")
		q, err := strconv.ParseFloat(weight, 64)
		allowed := !ok || (err == nil && q > 0)
		if name != "*" {
			return allowed
		}
		accepts = allowed
	}
	return accepts
}

func load(fsys fs.FS) (map[string]asset, error) {
	root, err := fs.Sub(fsys, "static")
	if err != nil {
		return nil, err
	}
	out := make(map[string]asset)
	var css, js []string
	err = fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(root, p)
		if err != nil {
			return err
		}
		out[p] = asset{data: data, hash: hashOf(data), contentType: contentType(p)}
		switch {
		case strings.HasPrefix(p, "spa/"):
			// Vite already rewrote and fingerprinted this entire graph.
			return nil
		case path.Ext(p) == ".css":
			css = append(css, p)
		case path.Ext(p) == ".js" && strings.HasPrefix(p, "js/"):
			js = append(js, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Fingerprint relative url() references in stylesheets (fonts, images) so
	// they can be cached immutably too; then re-hash the rewritten CSS.
	for _, p := range css {
		a := out[p]
		a.data = rewriteCSSURLs(p, a.data, out)
		a.hash = hashOf(a.data)
		out[p] = a
	}
	// Likewise fingerprint relative imports between our own ES modules, so a
	// module loaded with ?v= never pulls in a stale dependency. Rewriting
	// changes hashes that importers embed, so repeat from the original sources
	// until the hashes settle; each round settles at least one more level of
	// the (acyclic) import graph.
	orig := make(map[string][]byte, len(js))
	for _, p := range js {
		orig[p] = out[p].data
	}
	for range len(js) + 1 {
		changed := false
		for _, p := range js {
			a := out[p]
			data := rewriteJSImports(p, orig[p], out)
			if h := hashOf(data); h != a.hash {
				a.data, a.hash, changed = data, h, true
				out[p] = a
			}
		}
		if !changed {
			break
		}
	}
	// The sandbox bootstrap is inlined so its opaque origin needs no script
	// fetch. Its document fingerprint changes whenever the bootstrap changes.
	if document, ok := out["interactive.html"]; ok {
		bootstrap, ok := out["js/interactive-runtime.js"]
		if !ok {
			return nil, fmt.Errorf("ui: interactive runtime bootstrap is missing")
		}
		if bytes.Contains(bytes.ToLower(bootstrap.data), []byte("</script")) {
			return nil, fmt.Errorf("ui: interactive bootstrap contains an HTML script terminator")
		}
		document.data = bytes.Replace(document.data, []byte("<!-- interactive-runtime -->"),
			append(append([]byte("<script>"), bootstrap.data...), []byte("</script>")...), 1)
		document.data = bytes.Replace(document.data, []byte("<!-- interactive-fonts -->"), interactiveFonts(out), 1)
		document.hash = hashOf(document.data)
		out["interactive.html"] = document
	}
	return out, nil
}

// Inline the two upright Latin faces in the shared cached runtime document.
// Author code cannot fetch even our fonts; data URLs preserve that boundary.
// Unsupported glyphs and italics use the faces' normal browser fallbacks.
func interactiveFonts(all map[string]asset) []byte {
	var css strings.Builder
	css.WriteString("<style>")
	for _, font := range []struct{ file, family, weight string }{
		{"geist-latin-wght-normal.woff2", "Geist", "100 900"},
		{"jetbrains-mono-latin-wght-normal.woff2", "JetBrains Mono", "100 800"},
	} {
		if data, ok := all["fonts/"+font.file]; ok {
			fmt.Fprintf(&css, "@font-face{font-family:%q;src:url(data:font/woff2;base64,%s) format('woff2');font-weight:%s;font-style:normal;font-display:swap}",
				font.family, base64.StdEncoding.EncodeToString(data.data), font.weight)
		}
	}
	css.WriteString("</style>")
	return []byte(css.String())
}

// interactiveCSP permits only our hashed bootstrap and locally constructed
// blob scripts, never network scripts or connections. The header sandbox
// preserves the opaque origin even if the runtime is opened as a top page.
func interactiveCSP() string {
	sum := sha256.Sum256(assets["js/interactive-runtime.js"].data)
	return "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "' blob:; " +
		"style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; " +
		"frame-src 'none'; object-src 'none'; worker-src 'none'; base-uri 'none'; form-action 'none'; " +
		"frame-ancestors 'self'; sandbox allow-scripts"
}

// jsImport matches static and dynamic relative module specifiers:
// from "./x.js", import "./x.js", import("./x.js").
var jsImport = regexp.MustCompile(`((?:\bfrom|\bimport)\s*\(?\s*)(["'])(\.\.?/[^"'?#]+\.m?js)(["'])`)

func rewriteJSImports(jsPath string, data []byte, all map[string]asset) []byte {
	dir := path.Dir(jsPath)
	return jsImport.ReplaceAllFunc(data, func(m []byte) []byte {
		sub := jsImport.FindSubmatch(m)
		a, ok := all[path.Clean(path.Join(dir, string(sub[3])))]
		if !ok {
			return m
		}
		return fmt.Appendf(nil, "%s%s%s?v=%s%s", sub[1], sub[2], sub[3], a.hash, sub[4])
	})
}

func rewriteCSSURLs(cssPath string, data []byte, all map[string]asset) []byte {
	dir := path.Dir(cssPath)
	return cssURL.ReplaceAllFunc(data, func(m []byte) []byte {
		sub := cssURL.FindSubmatch(m)
		ref := string(sub[2])
		if strings.Contains(ref, ":") || strings.HasPrefix(ref, "/") || strings.ContainsAny(ref, "?#") {
			return m // data:, absolute, or already-qualified URLs stay as written
		}
		target := path.Clean(path.Join(dir, ref))
		a, ok := all[target]
		if !ok {
			return m
		}
		return fmt.Appendf(nil, "url(%s%s?v=%s%s)", sub[1], ref, a.hash, sub[3])
	})
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:hashLen]
}

var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".txt":   "text/plain; charset=utf-8",
	".json":  "application/json",
}

func contentType(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if ct, ok := contentTypes[ext]; ok {
		return ct
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

func normalize(name string) string {
	name = strings.TrimPrefix(name, "/")
	return strings.TrimPrefix(name, "static/")
}

// AssetURL returns the public URL for a static asset, fingerprinted with a
// prefix of its content hash: AssetURL("css/site.css") ==
// "/static/css/site.css?v=0123456789ab". Leading "/" and "static/" are
// accepted. Vite names retain their own fingerprints. Unknown names return
// the unversioned path so a typo shows up as a 404 in the browser.
func AssetURL(name string) string {
	name = normalize(name)
	a, ok := assets[name]
	if !ok || strings.HasPrefix(name, "spa/") {
		return "/static/" + name
	}
	return "/static/" + name + "?v=" + a.hash
}

// Handler serves embedded assets under /static/. Hashed Vite files and URLs
// with a matching ?v= hash are immutable. Other files get a short max-age.
// All responses carry an ETag. Text goes out
// gzipped, compressed once per process, to clients that take it.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name, ok := strings.CutPrefix(r.URL.Path, "/static/")
		if !ok || name == "" || !fs.ValidPath(name) {
			http.NotFound(w, r)
			return
		}
		a, ok := assets[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", a.contentType)
		h.Set("X-Content-Type-Options", "nosniff")
		if name == "interactive.html" {
			h.Set("Content-Security-Policy", interactiveCSP())
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		}
		data, etag := a.data, a.hash
		if a.gzipped != nil {
			h.Set("Vary", "Accept-Encoding")
			// A range is cut from the plain bytes.
			if r.Header.Get("Range") == "" && acceptsGzip(r) {
				if gz := a.gzipped(); gz != nil {
					data, etag = gz, a.hash+"-gzip"
					h.Set("Content-Encoding", "gzip")
					h.Set("Content-Length", strconv.Itoa(len(gz)))
				}
			}
		}
		h.Set("ETag", `"`+etag+`"`)
		if v := r.URL.Query().Get("v"); v == a.hash || viteAsset.MatchString(name) {
			h.Set("Cache-Control", cacheImmutable)
		} else {
			h.Set("Cache-Control", cacheShort)
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	})
}

// Register mounts the asset handler on mux at GET /static/.
func Register(mux *http.ServeMux) {
	mux.Handle("GET /static/", Handler())
}
