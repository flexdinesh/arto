package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/markdown"
	"github.com/flexdinesh/arto/internal/postcomponent"
	"github.com/flexdinesh/arto/internal/ui"
)

//go:embed artifact.html page.html probe.js boundary.js
var files embed.FS

var pages = ui.MustParsePages(files, ".", nil, "artifact.html")

// The current web page policy. The isolated documents supply their own
// production policies through ui.RenderArtifact and ui.Handler.
const pageCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' https: http: data:; font-src 'self'; connect-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'; frame-src 'self'"

const flashValue = "eyJjIjoicG9zdC1wdWJsaXNoZWQifQ" // {"c":"post-published"}

type fixture struct {
	handler *http.ServeMux
	changes atomic.Int32
	notices atomic.Int32
	agent   atomic.Int32
}

func newFixture() (*fixture, error) {
	js, err := files.ReadFile("boundary.js")
	if err != nil {
		return nil, err
	}
	probe, err := files.ReadFile("probe.js")
	if err != nil {
		return nil, err
	}
	source := func(kind string) string { return fmt.Sprintf("const fixtureKind = %q;\n%s", kind, js) }
	sample, err := json.Marshal(postcomponent.Definition{
		Version: 1, Title: "Interactive Markdown", FallbackMarkdown: "The interactive section changes a count.",
		HTML: `<button type="button" id="count">Count: 0</button>`,
		JS:   source("markdown"),
	})
	if err != nil {
		return nil, err
	}
	md := "```arto-interactive\n" + string(sample) + "\n```\n"
	if err := markdown.ValidateComponents(md); err != nil {
		return nil, err
	}
	rendered, err := markdown.Render(md)
	if err != nil {
		return nil, err
	}
	document := `<!doctype html><html data-arto-kit="v1"><head><title>HTML artifact</title></head><body>
<button type="button" id="count">Count: 0</button><script>` + source("html") + `</script></body></html>`
	pixel := image.NewRGBA(image.Rect(0, 0, 4, 3))
	pixel.Set(1, 1, color.Black)
	var picture bytes.Buffer
	if err := png.Encode(&picture, pixel); err != nil {
		return nil, err
	}

	f := &fixture{handler: http.NewServeMux()}
	f.handler.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		renderPage(w, r, pageData{Heading: "Arto desktop fixture"})
	})
	f.handler.HandleFunc("GET "+postPath, func(w http.ResponseWriter, r *http.Request) {
		data := pageData{
			Heading: "Artifact preview", Post: true, Published: f.changes.Load() != 0,
			Markdown: template.HTML(rendered.HTML), // Produced by Arto's renderer.
		}
		if r.Method == http.MethodGet {
			if c, err := r.Cookie(flashName); err == nil && c.Value == flashValue {
				f.notices.Add(1)
				setFlash(w, "", -1)
				data.Notice = true
			}
		}
		renderPage(w, r, data)
	})
	f.handler.HandleFunc("POST "+statusPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if !authn.SameOrigin(r) {
			http.Error(w, "same origin required", http.StatusForbidden)
			return
		}
		if err := r.ParseForm(); err != nil || r.PostForm.Get("status") != "published" {
			http.Error(w, "invalid status form", http.StatusBadRequest)
			return
		}
		f.changes.Add(1)
		setFlash(w, flashValue, 60)
		http.Redirect(w, r, postPath, http.StatusSeeOther)
	})
	f.handler.HandleFunc("GET "+framePath, func(w http.ResponseWriter, r *http.Request) {
		if err := ui.RenderArtifact(w, r, document); err != nil {
			http.Error(w, "could not render artifact", http.StatusInternalServerError)
		}
	})
	f.handler.HandleFunc("GET "+imagePath, func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "image/png")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		http.ServeContent(w, r, "preview.png", time.Time{}, bytes.NewReader(picture.Bytes()))
	})
	f.handler.HandleFunc("GET /probe.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		http.ServeContent(w, r, "probe.js", time.Time{}, bytes.NewReader(probe))
	})
	f.handler.Handle("/static/", ui.Handler())
	f.handler.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		f.agent.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	return f, nil
}

type pageData struct {
	Heading   string
	Post      bool
	Published bool
	Notice    bool
	Markdown  template.HTML
}

func renderPage(w http.ResponseWriter, r *http.Request, data pageData) {
	h := w.Header()
	h.Set("Content-Security-Policy", pageCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Cache-Control", "private, no-store")
	if err := pages.Render(w, r, http.StatusOK, "page", data); err != nil {
		http.Error(w, "could not render fixture page", http.StatusInternalServerError)
	}
}

func setFlash(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: flashName, Value: value, Path: "/", MaxAge: age,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func (f *fixture) listen() (string, func(), error) {
	dir, err := os.MkdirTemp("/tmp", "arto-mygo-")
	if err != nil {
		return "", nil, err
	}
	socket := filepath.Join(dir, "ui.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		_ = l.Close()
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	srv := &http.Server{Handler: f.handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(l) }()
	return socket, func() {
		_ = srv.Close()
		_ = os.RemoveAll(dir)
	}, nil
}
