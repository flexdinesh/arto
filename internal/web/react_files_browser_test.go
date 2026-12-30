package web_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
	"github.com/flexdinesh/arto/internal/ui"
	"github.com/flexdinesh/arto/internal/web"
)

func TestReactFilesBrowser(t *testing.T) {
	t.Parallel()
	t.Run("local", func(t *testing.T) {
		t.Parallel()
		testkit.Each(t, runReactFiles)
	})
	t.Run("deployed", func(t *testing.T) {
		t.Parallel()
		testkit.EachDeployed(t, runReactFiles)
	})
}

func runReactFiles(t *testing.T, e *testkit.Env) {
	owner := e.Owner(t, "reader", "Reader")
	persona := e.Persona(t, owner.ID, "agent", "Agent")
	site := ui.Site{Name: "arto", Build: ui.BuildID("test")}
	opts := web.Options{Posts: e.Posts, Media: e.Media, Site: site}
	app := http.NewServeMux()
	mux := http.NewServeMux()
	ui.Register(mux)
	if e.Local {
		web.RegisterLocal(app, opts, "arto-dev")
		member := identity.Membership{Team: identity.Team{ID: e.Team()}, Role: identity.TeamAdmin}
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			app.ServeHTTP(w, r.WithContext(authn.WithLocalOwner(r.Context(), owner, member)))
		})
	} else {
		ui.RegisterPWA(mux, site, false)
		opts.Identity = e.Identity
		web.New(opts).Register(app)
		mux.Handle("/", authn.New(e.Identity, authn.Options{}).Middleware(app))
	}

	// Worker fetches do not appear in the document's resource timings.
	var requests sync.Map
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Sec-Fetch-Dest") == "worker" {
			requests.Store(r.URL.RequestURI(), true)
		}
		if strings.HasPrefix(r.URL.Path, "/_/files/") && r.Method == http.MethodGet {
			span := r.Header.Get("Range")
			if strings.HasSuffix(r.URL.Path, "/original") && span == "" {
				requests.Store("full "+r.URL.Path, true)
			} else {
				requests.Store(r.URL.Path, true)
			}
			if span != "" {
				var first, last int
				if _, err := fmt.Sscanf(span, "bytes=%d-%d", &first, &last); err != nil || last-first+1 > 256<<10 {
					t.Errorf("unbounded worker range %q", span)
				}
			}
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	b := openPilotBrowser(t, server)
	if !e.Local {
		b.call("Network.setCookie", map[string]any{
			"url": server.URL, "name": sessionCookie, "value": e.Session(t, owner.ID), "httpOnly": true, "secure": true,
		}, nil)
	}
	downloads := t.TempDir()
	b.call("Browser.setDownloadBehavior", map[string]any{"behavior": "allow", "downloadPath": downloads}, nil)
	js, err := os.ReadFile("testdata/react-files.js")
	if err != nil {
		t.Fatal(err)
	}
	chunks, err := json.Marshal(fileReaderChunks(t))
	if err != nil {
		t.Fatal(err)
	}
	b.call("Runtime.addBinding", map[string]any{"name": "pilotShown"}, nil)
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": fmt.Sprintf("window.files = (%s)(%s)", js, chunks)}, nil)

	for _, tc := range []struct {
		format             posts.Format
		name, worker, text string
	}{
		{posts.FormatCSV, "records.csv", "csv", "id,note\r\n00017,\"雪, <img>\"\r\n" + strings.Repeat("row,middle\r\n", 94) + "last,record"},
		{posts.FormatTXT, "notes.txt", "file", "\uFEFF雪 <img>\r\n" + strings.Repeat("middle\r\n", 95) + strings.Repeat("x", 256<<10) + "\r\nneedle"},
		{posts.FormatLog, "events.log", "file", "ERROR first\r\n" + strings.Repeat("INFO pending\r\n", 95) + "ERROR last\u202e"},
		{posts.FormatJSON, "values.json", "json", "{\"big\":9007199254740993,\"items\":[" + strings.Repeat("0,", 240) + "-0]}"},
		{posts.FormatImage, "figure.png", "", ""},
	} {
		in := posts.CreateInput{Actor: e.Actor(owner.ID), Persona: persona.Handle, Format: tc.format, Status: posts.StatusPublished, Visibility: posts.VisibilityPrivate}
		source := posts.FileSource{Name: tc.name, Text: &tc.text}
		original := []byte(tc.text)
		if tc.format == posts.FormatImage {
			in.AltText = "A test figure"
			original = testkit.PNG(t, 128, 64)
			encoded := base64.StdEncoding.EncodeToString(original)
			source.Text, source.DataBase64 = nil, &encoded
		} else if tc.format == posts.FormatTXT {
			// Search must reach the final line beyond the first 256 KiB range.
			upload, err := e.Posts.BeginArtifactUpload(t.Context(), in.Actor, tc.format, int64(len(original)), "")
			if err != nil {
				t.Fatal(err)
			}
			for part := range slices.Chunk(original, upload.ChunkBytes) {
				upload, err = e.Posts.PutArtifactChunk(t.Context(), in.Actor, upload.ID, upload.NextOffset, base64.StdEncoding.EncodeToString(part))
				if err != nil {
					t.Fatal(err)
				}
			}
			source.Text, source.UploadID = nil, &upload.ID
		}
		c, err := e.Posts.CreateArtifactFile(t.Context(), in, source, tc.format.FileValidator())
		if err != nil {
			t.Fatal(err)
		}
		p, err := e.Posts.Get(t.Context(), in.Actor, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		path := postPath(p)
		start := path
		if tc.format == posts.FormatCSV {
			start = "/?type=csv"
		}
		b.call("Page.navigate", map[string]any{"url": server.URL + start}, nil)
		b.read("pageshow", nil)
		switch tc.format {
		case posts.FormatCSV:
			b.eval(fmt.Sprintf("files.library(%q)", path))
			b.key("Enter", 13)
			b.eval("files.csv()")
			for _, url := range []string{ui.AssetURL("js/csv-worker.js"), fileRoute(c.ID, c.Version, false, "original")} {
				if _, ok := requests.Load(url); ok {
					t.Errorf("initial sheet started indexing the original: %s", url)
				}
			}
			b.key("ArrowDown", 40)
			b.eval("files.nextRow()")
		case posts.FormatTXT:
			b.eval("files.txt()")
			b.call("Input.insertText", map[string]any{"text": "needle"}, nil)
			b.key("Enter", 13)
			b.eval("files.match()")
			b.key("Escape", 27)
		case posts.FormatLog:
			b.eval("files.log()")
			b.key("Enter", 13)
			b.eval("files.filtered()")
		case posts.FormatJSON:
			b.eval("files.json()")
			b.key("End", 35)
			b.key("Enter", 13)
			b.eval("files.lastChild()")
		case posts.FormatImage:
			b.eval("files.image()")
			b.key("1", 49)
			b.eval("files.detail()")
			b.key("0", 48)
			b.eval("files.fit()")
		}
		if tc.worker != "" {
			action := "original"
			if tc.format == posts.FormatLog {
				action = "levels"
			}
			for _, url := range []string{ui.AssetURL("js/" + tc.worker + "-worker.js"), fileRoute(c.ID, c.Version, false, action)} {
				if _, ok := requests.Load(url); !ok {
					t.Errorf("%s: missing worker request %s", tc.format, url)
				}
			}
		}
		if tc.format == posts.FormatCSV || tc.format == posts.FormatJSON {
			b.key("u", 85)
			b.eval(fmt.Sprintf("files.source(%q)", tc.format))
			b.eval("history.back()")
			b.eval(fmt.Sprintf("files.back(%q)", tc.format))
		}
		url := fileRoute(c.ID, c.Version, false, "original")
		if _, ok := requests.Load("full " + url); ok {
			t.Errorf("%s fetched the entire original before download", tc.format)
		}
		b.eval(fmt.Sprintf("files.download(%q, %q)", path, url))
		b.key("Enter", 13)
		checkReactDownload(t, filepath.Join(downloads, tc.name), original)
	}
}

func checkReactDownload(t *testing.T, path string, original []byte) {
	t.Helper()
	// Chromium reserves the name with an empty file, then renames the
	// temporary file over it once the download completes.
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if (os.IsNotExist(err) || err == nil && len(data) == 0) && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, original) {
			t.Fatalf("%s: downloaded bytes differ from original", path)
		}
		return
	}
}

func fileReaderChunks(t *testing.T) map[string]string {
	t.Helper()
	w := httptest.NewRecorder()
	ui.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/static/spa/manifest.json", nil))
	var entries map[string]struct {
		Name           string
		DynamicImports []string
		File           string
		IsDynamicEntry bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	chunks := make(map[string]string)
	for name, chunk := range entries {
		// Vite emits the image viewer as a shared chunk because media imports
		// it too. The artifact route must still load it dynamically.
		if strings.HasPrefix(name, "src/routes/_app/p.$id.tsx?") {
			for _, key := range chunk.DynamicImports {
				if dep := entries[key]; dep.Name == "image" {
					chunks["image"] = "/static/spa/" + dep.File
				}
			}
		}
		if !strings.HasPrefix(name, "src/readers/") || !chunk.IsDynamicEntry {
			continue
		}
		name = strings.TrimSuffix(strings.TrimPrefix(name, "src/readers/"), ".tsx")
		name = strings.TrimSuffix(name, "/index")
		chunks[name] = "/static/spa/" + chunk.File
	}
	for _, name := range []string{"text", "csv", "json", "image", "source", "json/source"} {
		if chunks[name] == "" {
			t.Fatalf("missing lazy %s reader in embedded manifest", name)
		}
	}
	return chunks
}
