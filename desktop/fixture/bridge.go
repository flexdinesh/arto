package main

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const (
	appOrigin  = "mygo://localhost"
	socketHost = "arto.invalid"
	originHTTP = "http://" + socketHost
	flashName  = "arto_flash"
	postID     = "fixture"
	postPath   = "/p/" + postID
	statusPath = postPath + "/status"
	framePath  = "/_/artifacts/" + postID
	imagePath  = "/media/preview.png"
)

func socketTransport(socket string) *http.Transport {
	dialer := net.Dialer{Timeout: 2 * time.Second}
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
		ResponseHeaderTimeout: 5 * time.Second,
	}
}

func appURL(u *url.URL) bool {
	return u.Scheme == "mygo" && u.Host == "localhost" && u.User == nil && u.Opaque == ""
}

func navigationAllowed(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && appURL(u) && u.EscapedPath() == u.Path &&
		(u.Path == "/" || u.Path == postPath || u.Path == statusPath ||
			u.Path == framePath || u.Path == "/static/interactive.html")
}

func servedRoute(method string, u *url.URL) bool {
	if u.EscapedPath() != u.Path {
		return false
	}
	p := u.Path
	switch method {
	case http.MethodPost:
		return p == statusPath
	case http.MethodGet, http.MethodHead:
		if strings.HasPrefix(p, "/static/") {
			return p == path.Clean(p) && !strings.ContainsRune(p, '\\')
		}
		return p == "/" || p == postPath || p == framePath || p == imagePath || p == "/probe.js"
	default:
		return false
	}
}

func sameApp(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) != 0 && (len(origins) != 1 || origins[0] != appOrigin) {
		return false
	}
	sites := r.Header.Values("Sec-Fetch-Site")
	if len(sites) > 1 {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "none", "same-origin":
	default:
		return false
	}
	return r.Method != http.MethodPost || len(origins) == 1
}

func schemeBridge(transport http.RoundTripper, redirects *hostRedirect) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// MyGo supplies CORS defaults before dispatch. Same-app resources
		// require no cross-origin grants.
		w.Header().Del("Access-Control-Allow-Origin")
		w.Header().Del("Access-Control-Expose-Headers")
		if !appURL(r.URL) || !servedRoute(r.Method, r.URL) {
			http.NotFound(w, r)
			return
		}
		if !sameApp(r) {
			log.Printf("scheme blocked %s %s: Origin=%q Sec-Fetch-Site=%q", r.Method, r.URL.Path, r.Header.Values("Origin"), r.Header.Get("Sec-Fetch-Site"))
			http.Error(w, "app origin required", http.StatusForbidden)
			return
		}
		// Construct the URL and Host from constants. Constructing the request
		// with a nonempty unknown-size body preserves WKWebView form bodies
		// when the scheme request has no Content-Length.
		dest := *r.URL
		dest.Scheme, dest.Host, dest.Fragment = "http", socketHost, ""
		out := r.Clone(r.Context())
		out.URL, out.Host, out.RequestURI = &dest, socketHost, ""
		out.Header = make(http.Header)
		out.TransferEncoding, out.Close = nil, false
		if r.ContentLength == 0 && r.Body != nil && r.Body != http.NoBody {
			out.ContentLength = -1
		}
		copyHeaders(out.Header, r.Header, "Content-Type", "Accept", "If-None-Match", "If-Modified-Since", "Range", "If-Range", "Sec-Fetch-Site")
		if r.Header.Get("Origin") == appOrigin {
			out.Header.Set("Origin", originHTTP)
		}
		if r.Method == http.MethodGet && r.URL.Path == postPath {
			if redirects != nil {
				if c := redirects.take(dest.RawQuery); c != nil {
					out.AddCookie(c)
				}
				if strings.HasPrefix(dest.RawQuery, "_fixture_notice=") {
					dest.RawQuery = ""
				}
			} else if c, err := r.Cookie(flashName); err == nil {
				out.AddCookie(c)
			}
		}
		res, err := transport.RoundTrip(out)
		if err != nil {
			log.Printf("Unix transport %s %s: %v", r.Method, r.URL.Path, err)
			http.Error(w, "fixture service unavailable", http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		if res.StatusCode >= 300 && res.StatusCode < 400 && res.StatusCode != http.StatusNotModified {
			loc := res.Header.Values("Location")
			if len(loc) != 1 || loc[0] != postPath || res.StatusCode != http.StatusSeeOther ||
				r.Method != http.MethodPost || r.URL.Path != statusPath {
				http.Error(w, "unexpected redirect", http.StatusBadGateway)
				return
			}
			if redirects != nil {
				var flash *http.Cookie
				for _, cookie := range res.Cookies() {
					if validFlash(cookie) && cookie.MaxAge > 0 && cookie.MaxAge <= 60 {
						flash = cookie
						break
					}
				}
				redirects.stage(flash)
				// Finish the current navigation before the host loads the
				// validated GET. No active content or browser cookies here.
				h := w.Header()
				h.Set("Cache-Control", "private, no-store")
				h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
				h.Set("Content-Type", "text/plain; charset=utf-8")
				h.Set("X-Content-Type-Options", "nosniff")
				h.Set("X-Frame-Options", "DENY")
				w.WriteHeader(http.StatusOK)
				return
			}
			w.Header().Set("Location", appOrigin+postPath)
		}
		if redirects == nil &&
			((r.Method == http.MethodPost && r.URL.Path == statusPath && res.StatusCode == http.StatusSeeOther) ||
				(r.Method == http.MethodGet && r.URL.Path == postPath && res.StatusCode == http.StatusOK)) {
			for _, cookie := range res.Cookies() {
				if validFlash(cookie) {
					w.Header().Add("Set-Cookie", cookie.String())
				}
			}
		}
		copyHeaders(w.Header(), res.Header, "Content-Type", "Content-Length", "Content-Range", "Accept-Ranges",
			"Cache-Control", "ETag", "Last-Modified", "Vary", "Allow", "Content-Security-Policy",
			"Permissions-Policy", "Referrer-Policy", "X-Content-Type-Options", "X-Frame-Options", "X-Robots-Tag")
		w.WriteHeader(res.StatusCode)
		_, _ = io.Copy(w, res.Body)
	})
}

func validFlash(cookie *http.Cookie) bool {
	return cookie.Name == flashName && cookie.Domain == "" && cookie.Path == "/" &&
		cookie.HttpOnly && cookie.SameSite == http.SameSiteLaxMode
}

func copyHeaders(dst, src http.Header, names ...string) {
	for _, name := range names {
		for _, value := range src.Values(name) {
			dst.Add(name, value)
		}
	}
}
