package main

import (
	"crypto/rand"
	"net/http"
	"sync"
	"time"
)

// A window's redirect state carries one flash cookie across an explicitly
// authorized Scheme-to-WebView GET. The ticket is stripped at the bridge.
type hostRedirect struct {
	mu       sync.Mutex
	ticket   string
	expires  time.Time
	flash    *http.Cookie
	nextLoad string
}

func (r *hostRedirect) stage(flash *http.Cookie) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ticket = "_fixture_notice=" + rand.Text()
	r.expires = time.Now().Add(time.Minute)
	r.flash = flash
	if flash != nil {
		r.expires = time.Now().Add(time.Duration(flash.MaxAge) * time.Second)
	}
	r.nextLoad = appOrigin + postPath + "?" + r.ticket
}

func (r *hostRedirect) destination() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !time.Now().Before(r.expires) {
		return ""
	}
	target := r.nextLoad
	r.nextLoad = ""
	return target
}

func (r *hostRedirect) take(query string) *http.Cookie {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ticket == "" || query != r.ticket || r.nextLoad != "" || !time.Now().Before(r.expires) {
		return nil
	}
	flash := r.flash
	r.ticket, r.flash = "", nil
	return flash
}
