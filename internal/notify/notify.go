// Package notify tells a post's author, and with teams on the post team's
// other members for a team or link post, about its first publish with jobs
// enqueued in the publish transaction (ADR 0030, ADR 0042). Deployed, it
// owns Web Push for users' devices: the instance's VAPID keys, per-session
// browser subscriptions and the deliveries (jobs of kind push_deliver, ADR
// 0012). Local, Native shows desktop notices (jobs of kind native_notice).
//
// A subscription belongs to the session that turned it on, so signing out
// (or anything else that ends the session) stops that device's
// notifications. Every operation is scoped to the acting user; team
// deliveries also require current, enabled membership of the post's team,
// checked in SQL when queued and again when sent. Sending is done by a
// Sender the composition root supplies; notify knows no transport.
package notify

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/store"
)

// ErrNotFound is returned for a device that does not exist or is another
// user's, by SendTest when this session has no device, and by the team
// preference operations for a team the user is not an active member of (or
// any team while teams are off).
var ErrNotFound = errors.New("notify: not found")

// ValidationError reports an invalid input field. Message is complete and
// shown as is.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalid(field, msg string) error { return &ValidationError{Field: field, Message: msg} }

const (
	// JobTTL is how long a notification keeps trying to reach a device.
	JobTTL = 24 * time.Hour

	maxEndpointLen = 2048
	titleRunes     = 80
	bodyRunes      = 120
	labelRunes     = 64

	// ViaWeb is the credential of a change the owner made in the browser.
	ViaWeb = "web"
)

// Keys is the instance's VAPID key pair, base64url encoded.
type Keys struct {
	Public  string
	Private string
}

// Options configures a Service. Jobs is required; zero values elsewhere use
// real time, random IDs, the known push services and a discarding logger.
type Options struct {
	// Jobs queues deliveries; RegisterDelivery adds their worker to it.
	Jobs  *jobs.Queue
	Now   func() time.Time
	NewID func() string
	// AllowEndpoint reports whether the server may send to a subscription
	// endpoint. The default admits https endpoints of the browser push
	// services (Google, Mozilla, Apple, Microsoft) only: the server POSTs to
	// whatever URL a browser hands it.
	AllowEndpoint func(*url.URL) bool
	Logger        *slog.Logger
	// Concurrency bounds sends in flight in this process; default 4.
	Concurrency int
	// Teams follows [teams] enabled: on, a team-visible first publish also
	// notifies the post team's other members. Off, nothing reaches anyone but
	// the author and team preferences are ErrNotFound (dormant).
	Teams bool
}

// Service is the notify API. It is safe for concurrent use.
type Service struct {
	db          *store.DB
	jobs        *jobs.Queue
	now         func() time.Time
	newID       func() string
	allow       func(*url.URL) bool
	logger      *slog.Logger
	concurrency int
	teams       bool
}

// New returns a Service over db.
func New(db *store.DB, opts Options) *Service {
	s := &Service{
		db: db, jobs: opts.Jobs, now: opts.Now, newID: opts.NewID, allow: opts.AllowEndpoint,
		logger: opts.Logger, concurrency: opts.Concurrency, teams: opts.Teams,
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.newID == nil {
		s.newID = newID
	}
	if s.allow == nil {
		s.allow = PushServiceEndpoint
	}
	if s.logger == nil {
		s.logger = slog.New(slog.DiscardHandler)
	}
	if s.concurrency <= 0 {
		s.concurrency = 4
	}
	return s
}

func (s *Service) clock() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

var idEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return idEncoding.EncodeToString(b[:])[:12]
}

// pushHosts are the browser push services: an exact host, or a parent
// domain when it starts with a dot.
var pushHosts = []string{
	"fcm.googleapis.com",                // Chrome, Edge (Chromium), Android
	"android.googleapis.com",            // older Chrome subscriptions
	"updates.push.services.mozilla.com", // Firefox
	".push.apple.com",                   // Safari, iOS home screen apps
	".notify.windows.com",               // Edge (legacy WNS)
}

// PushServiceEndpoint is the default AllowEndpoint: https on the default
// port to a known browser push service.
func PushServiceEndpoint(u *url.URL) bool {
	if u.Scheme != "https" || u.Port() != "" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range pushHosts {
		if host == h || (strings.HasPrefix(h, ".") && strings.HasSuffix(host, h) && len(host) > len(h)) {
			return true
		}
	}
	return false
}

func requireUser(userID string) error {
	if userID == "" {
		return invalid("user", "is required")
	}
	return nil
}

func requireTeam(teamID string) error {
	if teamID == "" {
		return invalid("team", "is required")
	}
	return nil
}

func requireSession(key []byte) error {
	if len(key) == 0 {
		return invalid("session", "is required")
	}
	return nil
}

func (s *Service) validEndpoint(endpoint string) error {
	if endpoint == "" {
		return invalid("endpoint", "is required")
	}
	if len(endpoint) > maxEndpointLen {
		return invalid("endpoint", fmt.Sprintf("must be at most %d characters", maxEndpointLen))
	}
	u, err := url.Parse(endpoint)
	if err != nil || !u.IsAbs() || !s.allow(u) {
		return invalid("endpoint", "This browser’s push service isn’t supported. Try Chrome, Edge, Firefox or Safari.")
	}
	return nil
}

func validKey(field, v string, n int, prefix byte) error {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(v, "="))
	if err != nil || len(b) != n || (prefix != 0 && b[0] != prefix) {
		return invalid(field, "is not a valid push subscription key")
	}
	return nil
}

// truncate shortens s to n runes on a word boundary, with an ellipsis.
func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	cut := string([]rune(s)[:n-1])
	if i := strings.LastIndexByte(cut, ' '); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:-") + "…"
}

// DeviceLabel names a browser from its User-Agent, e.g. "Chrome on Android".
func DeviceLabel(userAgent string) string {
	ua := userAgent
	browser := "Browser"
	switch {
	case strings.Contains(ua, "Edg/") || strings.Contains(ua, "EdgA/") || strings.Contains(ua, "EdgiOS/"):
		browser = "Edge"
	case strings.Contains(ua, "Firefox/") || strings.Contains(ua, "FxiOS/"):
		browser = "Firefox"
	case strings.Contains(ua, "Chrome/") || strings.Contains(ua, "CriOS/"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	}
	os := ""
	switch {
	case strings.Contains(ua, "iPhone"):
		os = "iPhone"
	case strings.Contains(ua, "iPad"):
		os = "iPad"
	case strings.Contains(ua, "Android"):
		os = "Android"
	case strings.Contains(ua, "Mac OS X") || strings.Contains(ua, "Macintosh"):
		os = "macOS"
	case strings.Contains(ua, "Windows"):
		os = "Windows"
	case strings.Contains(ua, "CrOS"):
		os = "ChromeOS"
	case strings.Contains(ua, "Linux"):
		os = "Linux"
	}
	if os == "" {
		return browser
	}
	return truncate(browser+" on "+os, labelRunes)
}
