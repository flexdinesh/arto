package ui

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"slices"
	"time"
)

// The installable shell: web app manifest, service worker, the offline page
// it falls back to and the launch page it opens on while a slow server
// answers. Sources live in pwa/ (not static/) because the worker must be
// served from the root to control scope "/".
//
//go:embed pwa
var pwaFS embed.FS

// PWA routes.
const (
	ManifestPath      = "/manifest.webmanifest"
	ServiceWorkerPath = "/sw.js"
	OfflinePath       = "/offline"
	LaunchPath        = "/launch"
	BuildPath         = "/_/build"
)

// offlineCSP lets the offline and launch pages load only their own
// stylesheet, fonts, scripts and icons, from this origin.
const offlineCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
	"font-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// precacheAssets are what the offline and launch pages render with: the
// stylesheet, the upright Geist and Geist Mono faces it pulls in, the
// theme script, pull to reload (so pulling the offline page tries again) and
// the launch page's own script. The worker adds the site's favicon.
var precacheAssets = []string{
	"css/app.css",
	"fonts/geist-latin-wght-normal.woff2",
	"fonts/geist-latin-ext-wght-normal.woff2",
	"fonts/geist-mono-latin-wght-normal.woff2",
	"js/theme.js",
	"js/pull-reload.js",
	"js/launch.js",
}

type pwa struct {
	manifest, worker, offline, launch []byte
}

// RegisterPWA mounts the installable app shell on mux:
// GET /manifest.webmanifest, GET /sw.js, GET /offline, GET /launch,
// GET /favicon.ico and GET /_/build, the site's build for js/update.js (HEAD too). None needs a
// session: the manifest, worker, icon and build hold no user data and the pages are
// static. teams says whether the rail names a team. It panics
// if the embedded sources do not build, a defect tests catch.
func RegisterPWA(mux *http.ServeMux, site Site, teams bool) {
	p, err := buildPWA(site.WithDefaults(), teams)
	if err != nil {
		panic(fmt.Sprintf("ui: building PWA shell: %v", err))
	}
	mux.HandleFunc("GET "+ManifestPath, func(w http.ResponseWriter, r *http.Request) {
		serveShell(w, r, p.manifest, "application/manifest+json", cacheShort)
	})
	mux.HandleFunc("GET "+ServiceWorkerPath, func(w http.ResponseWriter, r *http.Request) {
		serveShell(w, r, p.worker, "text/javascript; charset=utf-8", "no-cache")
	})
	mux.HandleFunc("GET "+OfflinePath, func(w http.ResponseWriter, r *http.Request) { servePage(w, r, p.offline) })
	mux.HandleFunc("GET "+LaunchPath, func(w http.ResponseWriter, r *http.Request) { servePage(w, r, p.launch) })
	favicon := assets[iconAsset(site.DevIcon, faviconICO)]
	mux.HandleFunc("GET "+FaviconPath, func(w http.ResponseWriter, r *http.Request) {
		serveShell(w, r, favicon.data, favicon.contentType, cacheShort)
	})
	mux.HandleFunc("GET "+BuildPath, func(w http.ResponseWriter, r *http.Request) {
		serveShell(w, r, []byte(site.Build), "text/plain; charset=utf-8", "no-store")
	})
}

// BuildID names what the server sends to browsers: its version and every
// embedded asset. Pages carry it (ui-update), so a page left open can tell
// that the server has been updated since. Servers of one build share it.
func BuildID(version string) string {
	var b bytes.Buffer
	fmt.Fprintln(&b, version)
	for _, name := range slices.Sorted(maps.Keys(assets)) {
		fmt.Fprintln(&b, name, assets[name].hash)
	}
	return hashOf(b.Bytes())
}

// LocalLaunch serves the local app's launch page: the desktop window shows it
// while the local service starts, with Handler for its assets.
func LocalLaunch(site Site) (http.Handler, error) {
	page, err := renderShellPage("launch.html", launchPage{Site: site.WithDefaults(), Local: true})
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { servePage(w, r, page) }), nil
}

// servePage answers with a static shell page. It names no user, so any cache
// may keep it and revalidate.
func servePage(w http.ResponseWriter, r *http.Request, page []byte) {
	w.Header().Set("Content-Security-Policy", offlineCSP)
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Referrer-Policy", "same-origin")
	serveShell(w, r, page, "text/html; charset=utf-8", "no-cache")
}

func serveShell(w http.ResponseWriter, r *http.Request, data []byte, contentType, cache string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", cache)
	h.Set("ETag", `"`+hashOf(data)+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func buildPWA(site Site, teams bool) (pwa, error) {
	manifest, err := buildManifest(site)
	if err != nil {
		return pwa{}, err
	}
	offline, err := renderShellPage("offline.html", site)
	if err != nil {
		return pwa{}, err
	}
	launch, err := renderShellPage("launch.html", launchPage{Site: site, Teams: teams})
	if err != nil {
		return pwa{}, err
	}
	worker, err := buildWorker(site, offline, launch)
	if err != nil {
		return pwa{}, err
	}
	return pwa{manifest: manifest, worker: worker, offline: offline, launch: launch}, nil
}

type manifestIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
}

type webManifest struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	ShortName       string         `json:"short_name"`
	StartURL        string         `json:"start_url"`
	Scope           string         `json:"scope"`
	Display         string         `json:"display"`
	BackgroundColor string         `json:"background_color"`
	ThemeColor      string         `json:"theme_color"`
	Icons           []manifestIcon `json:"icons"`
}

func buildManifest(site Site) ([]byte, error) {
	ground := palette(site.DevIcon).Ground
	m := webManifest{
		ID:              "/",
		Name:            site.Name,
		ShortName:       site.Name,
		StartURL:        "/",
		Scope:           "/",
		Display:         "standalone",
		BackgroundColor: ground,
		ThemeColor:      ground,
	}
	for _, ic := range appIcons {
		if ic.purpose == "" {
			continue // apple-touch-icon and the badge are linked elsewhere
		}
		m.Icons = append(m.Icons, manifestIcon{
			Src:     AssetURL(iconAsset(site.DevIcon, ic.name)),
			Sizes:   fmt.Sprintf("%dx%d", ic.size, ic.size),
			Type:    "image/png",
			Purpose: ic.purpose,
		})
	}
	return json.MarshalIndent(m, "", "  ")
}

// launchPage is launch.html's data: Local is the desktop app's page, Teams
// adds the team's place in the rail.
type launchPage struct {
	Site         Site
	Local, Teams bool
}

// renderShellPage renders a whole-document template in pwa/.
func renderShellPage(name string, data any) ([]byte, error) {
	t, err := template.New("").Funcs(FuncMap()).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	if t, err = t.ParseFS(pwaFS, "pwa/"+name); err != nil {
		return nil, err
	}
	bindRender(t)
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// buildWorker prepends the worker's build constants to pwa/sw.js. The cache
// name hashes the pages, the precache list and the worker itself, so any
// change installs a new cache and drops the old one.
func buildWorker(site Site, offline, launch []byte) ([]byte, error) {
	src, err := pwaFS.ReadFile("pwa/sw.js")
	if err != nil {
		return nil, err
	}
	precache := []string{OfflinePath, LaunchPath}
	for _, name := range append(slices.Clone(precacheAssets), iconAsset(site.DevIcon, faviconSVG)) {
		a, ok := assets[name]
		if !ok || len(a.data) == 0 {
			return nil, fmt.Errorf("precached asset %s is missing", name)
		}
		precache = append(precache, AssetURL(name))
	}
	consts := []struct {
		name  string
		value any
	}{
		{"OFFLINE", OfflinePath},
		{"LAUNCH", LaunchPath},
		{"PRECACHE", precache},
		{"ICON", AssetURL(iconAsset(site.DevIcon, "icons/icon-192.png"))},
		{"BADGE", AssetURL(iconAsset(site.DevIcon, "icons/badge-96.png"))},
	}
	var head bytes.Buffer
	for _, c := range consts {
		v, err := json.Marshal(c.value)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&head, "const %s = %s;\n", c.name, v)
	}
	version := hashOf(bytes.Join([][]byte{head.Bytes(), src, offline, launch}, []byte{0}))
	out := fmt.Appendf(nil, "const CACHE = %q;\n", "arto-"+version)
	out = append(out, head.Bytes()...)
	return append(out, src...), nil
}
