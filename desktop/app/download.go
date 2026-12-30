package main

import (
	"context"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"
)

// The preload supplies the top-level page and the clicked link. Never
// authorize WebKit downloads generally, including from authored frames.
func downloadTarget(q url.Values) string {
	if len(q) != 3 || len(q["from"]) != 1 {
		return ""
	}
	from := q.Get("from")
	u, err := url.Parse(q.Get("url"))
	if err != nil || !appURL(u) || !cleanPath(u) || q.Get("url") != appOrigin+u.Path {
		return ""
	}
	if page := revision.FindStringSubmatch(from); page != nil {
		file := revisionOriginal.FindStringSubmatch(u.Path)
		version, err := strconv.Atoi(page[2])
		if file == nil || file[1] != page[1] || err != nil {
			return ""
		}
		// A diff shows the named revision and its immediate predecessor.
		if file[2] == page[2] || (page[3] == "/diff" && file[2] == strconv.Itoa(version-1)) {
			return u.Path
		}
		return ""
	}
	id := postPageID(from)
	match := original.FindStringSubmatch(u.Path)
	if id == "" || match == nil || (match[1] != id && match[2] != id) {
		return ""
	}
	return u.Path
}

func attachmentName(h http.Header) (string, bool) {
	if len(h.Values("Content-Disposition")) != 1 {
		return "", false
	}
	kind, params, err := mime.ParseMediaType(h.Get("Content-Disposition"))
	name := params["filename"]
	if err != nil || kind != "attachment" || name == "." || name == ".." ||
		strings.ContainsAny(name, `/\:`) || strings.ContainsFunc(name, unicode.IsControl) ||
		strings.ContainsFunc(name, func(r rune) bool { return unicode.Is(unicode.Bidi_Control, r) }) {
		return "", false
	}
	return name, true
}

func (h *host) download(path string) {
	err := h.bridge.saveOriginal(h.ctx, path, func(name string) (string, error) {
		dir, err := mygo.App.Path(mygo.PathDownloads)
		if err != nil {
			return "", err
		}
		return mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: h.window, Title: "Save original", DefaultPath: filepath.Join(dir, name),
		})
	})
	if err != nil && h.ctx.Err() == nil {
		log.Printf("save original: %v", err)
		_, _ = mygo.Dialog.Message(mygo.MessageOptions{
			Parent: h.window, Type: mygo.MessageError, Title: "Download failed",
			Message: "Couldn’t save the original file.", Detail: "Reload the artifact and try again.",
		})
	}
}

// Get the suggested name without holding a stream open during the dialog.
// Recheck access and version after confirmation, without redirects, cookies,
// ranges or any other headers from the page.
func (b *bridge) saveOriginal(ctx context.Context, path string, choose func(string) (string, error)) error {
	b.mu.Lock()
	transport := b.transport
	b.mu.Unlock()
	if transport == nil || !isOriginal(path) {
		return errors.New("original unavailable")
	}
	name, err := readOriginal(ctx, transport, path, "", "")
	if err != nil {
		return err
	}
	dest, err := choose(name)
	if err != nil || dest == "" {
		return err
	}
	_, err = readOriginal(ctx, transport, path, name, dest)
	return err
}

func readOriginal(ctx context.Context, transport http.RoundTripper, path, expected, dest string) (string, error) {
	method := http.MethodHead
	if dest != "" {
		method = http.MethodGet
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, socketOrigin.String()+path, nil)
	if err != nil {
		return "", err
	}
	res, err := transport.RoundTrip(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	name, ok := attachmentName(res.Header)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Range") != "" || !ok || name == "" {
		return "", errors.New("expected complete Arto attachment")
	}
	if method == http.MethodHead {
		return name, nil
	}
	if name != expected {
		return "", errors.New("attachment changed")
	}
	return name, saveFile(dest, res)
}

// Publish only a complete transfer. Renaming a private sibling also avoids
// following a symlink at the selected destination.
func saveFile(dest string, res *http.Response) error {
	f, err := os.CreateTemp(filepath.Dir(dest), ".arto-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	n, err := io.Copy(f, res.Body)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if res.ContentLength >= 0 && n != res.ContentLength {
		return io.ErrUnexpectedEOF
	}
	return os.Rename(f.Name(), dest)
}
