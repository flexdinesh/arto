package main

import (
	"context"
	"crypto/rand"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/ui"
)

type bridge struct {
	// launch is the shell's own page for the wait before the service answers.
	launch http.Handler

	mu        sync.Mutex
	transport http.RoundTripper
	pending   navigation
	epoch     uint64
}

// The shell has one untrusted window. A handoff is bound to the URL
// that finished loading and its flash cookie to the next exact GET.
type navigation struct {
	source string
	target string
	ticket string
	flash  *http.Cookie
	until  time.Time
	failed bool
	method string
}

func (b *bridge) connect(transport http.RoundTripper) {
	b.mu.Lock()
	previous := b.transport
	b.transport = transport
	b.pending = navigation{}
	b.epoch++
	b.mu.Unlock()
	if closer, ok := previous.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func (b *bridge) connected() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.transport != nil
}

func (b *bridge) clearNavigation() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pending = navigation{}
	b.epoch++
}

func (b *bridge) handoff(source string) (navigation, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.pending
	if p.source == "" || p.source != source || !time.Now().Before(p.until) {
		return navigation{}, false
	}
	b.pending.source = ""
	return p, true
}

func (b *bridge) upstream(dest *url.URL, method string) (http.RoundTripper, *http.Cookie, uint64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	query := dest.Query()
	if !query.Has(ticketKey) {
		return b.transport, nil, b.epoch, true
	}
	p := b.pending
	if p.source != "" || p.ticket != dest.RequestURI() || method != http.MethodGet ||
		!time.Now().Before(p.until) {
		// A reload of an already-consumed navigation is a regular GET.
		// Its query is sanitized before it reaches the service.
		query.Del(ticketKey)
		dest.RawQuery = query.Encode()
		return b.transport, nil, b.epoch, method == http.MethodGet
	}
	query.Del(ticketKey)
	dest.RawQuery = query.Encode()
	b.pending = navigation{}
	return b.transport, p.flash, b.epoch, true
}

func (b *bridge) stage(epoch uint64, request *http.Request, dest *url.URL, flash *http.Cookie) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if epoch != b.epoch {
		return
	}
	p := navigation{
		source: request.URL.RequestURI(), method: request.Method,
		until: time.Now().Add(time.Minute), failed: dest == nil,
	}
	if dest != nil {
		query := dest.Query()
		query.Set(ticketKey, rand.Text())
		dest.RawQuery = query.Encode()
		p.ticket = dest.RequestURI()
		p.target = appOrigin + p.ticket
		p.flash = flash
		if flash != nil {
			p.until = time.Now().Add(time.Duration(flash.MaxAge) * time.Second)
		}
	}
	b.pending = p
}

func (b *bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The MyGo custom protocol supplies CORS defaults before dispatch.
	w.Header().Del("Access-Control-Allow-Origin")
	w.Header().Del("Access-Control-Expose-Headers")
	if !appURL(r.URL) || !servedRoute(r.Method, r.URL) {
		http.NotFound(w, r)
		return
	}
	if !sameApp(r) {
		http.Error(w, "Arto origin required", http.StatusForbidden)
		return
	}

	apiPost := r.Method == http.MethodPost && spaForm.MatchString(r.URL.Path)
	if apiPost && !hasMediaType(r.Header, "application/x-www-form-urlencoded") {
		http.Error(w, "Expected form data", http.StatusUnsupportedMediaType)
		return
	}

	if r.URL.Path == launchPath {
		b.launch.ServeHTTP(w, r)
		return
	}
	// The launch page's assets come from this binary, so they never wait for
	// the service.
	if strings.HasPrefix(r.URL.Path, "/static/") && !b.connected() {
		ui.Handler().ServeHTTP(w, r)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	dest := *r.URL
	dest.Scheme, dest.Host, dest.Fragment = socketOrigin.Scheme, socketOrigin.Host, ""
	transport, flash, epoch, allowed := b.upstream(&dest, r.Method)
	if !allowed {
		http.Error(w, "Invalid Arto navigation", http.StatusBadRequest)
		return
	}
	if transport == nil {
		http.Error(w, "Arto is starting", http.StatusServiceUnavailable)
		return
	}
	out := r.Clone(ctx)
	out.URL, out.Host, out.RequestURI = &dest, socketOrigin.Host, ""
	out.Header = make(http.Header)
	out.TransferEncoding, out.Close = nil, false
	// WKWebView can supply a form body without a Content-Length.
	if r.ContentLength == 0 && r.Body != nil && r.Body != http.NoBody {
		out.ContentLength = -1
	}
	copyHeaders(out.Header, r.Header, "Content-Type", "Accept", "If-None-Match",
		"If-Modified-Since", "Range", "If-Range", "Sec-Fetch-Site")
	if r.Header.Get("Origin") == appOrigin {
		out.Header.Set("Origin", socketOrigin.String())
	}
	if dest.Path == notificationsPath || dest.Path == apiPrefix+notificationsPath {
		out.Header.Set(localservice.DesktopHeader, "1")
	}
	if flash != nil {
		out.AddCookie(flash)
	}
	res, err := transport.RoundTrip(out)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		log.Printf("local service %s %s: %v", r.Method, r.URL.Path, err)
		if r.Method != http.MethodHead && (uiPage(r.URL.Path) || mutation(r.URL.Path)) {
			b.stage(epoch, r, nil, nil)
			handoffResponse(w)
		} else {
			http.Error(w, "Arto service is unavailable", http.StatusBadGateway)
		}
		return
	}
	defer res.Body.Close()
	redirect := res.StatusCode >= 300 && res.StatusCode < 400
	if apiPost && (redirect || !hasMediaType(res.Header, "application/json")) {
		http.Error(w, "Expected Arto JSON", http.StatusBadGateway)
		return
	}

	if redirect && res.StatusCode != http.StatusNotModified {
		target := redirectTarget(r.Method, &dest, res.StatusCode, res.Header.Values("Location"))
		if target == nil {
			http.Error(w, "Unexpected Arto redirect", http.StatusBadGateway)
			return
		}
		if r.Method == http.MethodHead {
			w.Header().Set("Location", appOrigin+target.RequestURI())
			w.WriteHeader(res.StatusCode)
			return
		}
		b.stage(epoch, r, target, responseFlash(res))
		handoffResponse(w)
		return
	}
	copyHeaders(w.Header(), res.Header, "Content-Type", "Content-Length", "Content-Range", "Accept-Ranges",
		"Cache-Control", "ETag", "Last-Modified", "Vary", "Allow", "Content-Security-Policy",
		"Cross-Origin-Resource-Policy", "Permissions-Policy", "Referrer-Policy", "X-Content-Type-Options", "X-Frame-Options", "X-Robots-Tag")
	// Copy file verifies the attachment before releasing its bytes.
	if isOriginal(dest.Path) && (res.StatusCode == http.StatusOK || res.StatusCode == http.StatusPartialContent) {
		if _, ok := attachmentName(res.Header); ok {
			copyHeaders(w.Header(), res.Header, "Content-Disposition")
		}
	}
	w.WriteHeader(res.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, res.Body)
	}
}

func hasMediaType(h http.Header, want string) bool {
	kind, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	return len(h.Values("Content-Type")) == 1 && err == nil && kind == want
}

func sameApp(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) != 0 && (len(origins) != 1 || origins[0] != appOrigin) {
		return false
	}
	sites := r.Header.Values("Sec-Fetch-Site")
	if len(sites) != 0 && (len(sites) != 1 || (sites[0] != "none" && sites[0] != "same-origin")) {
		return false
	}
	return r.Method != http.MethodPost || len(origins) == 1
}

func responseFlash(res *http.Response) *http.Cookie {
	for _, cookie := range res.Cookies() {
		if cookie.Name == flashName && cookie.Domain == "" && cookie.Path == "/" &&
			cookie.HttpOnly && cookie.SameSite == http.SameSiteLaxMode && cookie.MaxAge > 0 && cookie.MaxAge <= 60 {
			return cookie
		}
	}
	return nil
}

func handoffResponse(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	w.WriteHeader(http.StatusOK)
}

func copyHeaders(dst, src http.Header, names ...string) {
	for _, name := range names {
		for _, value := range src.Values(name) {
			dst.Add(name, value)
		}
	}
}
