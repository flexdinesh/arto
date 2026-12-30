package main

import (
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/localservice"
)

const (
	appOrigin                 = "mygo://localhost"
	apiPrefix                 = "/_/api/v1"
	notificationsPath         = "/settings/notifications"
	openPath                  = "/_desktop/open"
	downloadPath              = "/_desktop/download"
	launchPath                = "/_desktop/launch"
	ticketKey                 = "_arto_navigation"
	flashName                 = "arto_flash"
	framePath                 = "/static/interactive.html"
	publishNotificationPrefix = "arto-publish:"
)

var (
	idPattern         = regexp.MustCompile(`^[a-z0-9]{1,64}$`)
	legacyPostPage    = regexp.MustCompile(`^/p/([a-z0-9]{1,64})(?:/([a-z0-9-]{1,200}))?$`)
	canonicalPostPage = regexp.MustCompile(`^/p/[a-z0-9-]{1,200}--([a-z0-9]{1,64})$`)
	revision          = regexp.MustCompile(`^/p/([a-z0-9]{1,64})/revisions/([1-9][0-9]*)(/diff)?$`)
	postManagement    = regexp.MustCompile(`^/p/[a-z0-9]{1,64}/(?:metadata/edit|add-to)$`)
	mediaViewer       = regexp.MustCompile(`^/media/[a-z0-9]{1,64}/view$`)
	spaRead           = regexp.MustCompile(`^/_/api/v1/(?:session|library|search|recent|artifacts/(?:[a-z0-9-]{1,200}--)?[a-z0-9]{1,64}(?:/(?:source|details))?)$`)
	managementRead    = regexp.MustCompile(`^/_/api/v1/(?:groups|media(?:/[a-z0-9]{1,64})?|artifacts/[a-z0-9]{1,64}/revisions/[1-9][0-9]*(?:/diff)?)$`)
	spaForm           = regexp.MustCompile(`^/_/api/v1/(?:groups/[a-z0-9]{1,64}|artifacts/[a-z0-9]{1,64}/(?:metadata|add-to))$`)
	artifact          = regexp.MustCompile(`^/_/artifacts/[a-z0-9]{1,64}$`)
	groupPage         = regexp.MustCompile(`^/[cs]/[a-z0-9]{1,64}$`)
	preview           = regexp.MustCompile(`^/_/images/[a-z0-9]{1,64}/(?:revisions/)?[1-9][0-9]*/(?:thumbnail|preview|detail|animation)$`)
	fileRead          = regexp.MustCompile(`^/_/files/[a-z0-9]{1,64}/(?:revisions/)?[1-9][0-9]*/(?:page|levels)$`)
	original          = regexp.MustCompile(`^/_/(?:source/([a-z0-9]{1,64})|files/([a-z0-9]{1,64})/[1-9][0-9]*/original)$`)
	revisionOriginal  = regexp.MustCompile(`^/_/files/([a-z0-9]{1,64})/revisions/([1-9][0-9]*)/original$`)
	file              = regexp.MustCompile(`^/(?:media|_/thumbs)/[a-z0-9]{1,64}\.[a-z0-9]+$`)
	persona           = regexp.MustCompile(`^/settings/personas(?:/[a-z0-9_-]{1,64})?$`)
	postWrite         = regexp.MustCompile(`^/p/([a-z0-9]{1,64})/(status|delete)$`)
	mediaWrite        = regexp.MustCompile(`^/media/[a-z0-9]{1,64}/delete$`)
	personaWrite      = regexp.MustCompile(`^/settings/personas(?:/[a-z0-9_-]{1,64}(?:/(?:archive|unarchive|delete))?)?$`)
)

func artifactLink(identity, raw string) string {
	id, ok := strings.CutPrefix(raw, identity+"://artifact/")
	if ok && idPattern.MatchString(id) {
		return "/p/" + id
	}
	return ""
}

func appURL(u *url.URL) bool {
	return u.Scheme == "mygo" && u.Host == "localhost" && u.User == nil && u.Opaque == ""
}

func cleanPath(u *url.URL) bool {
	return u.EscapedPath() == u.Path && path.Clean(u.Path) == u.Path && !strings.ContainsRune(u.Path, '\\')
}

func isOriginal(p string) bool {
	return original.MatchString(p) || revisionOriginal.MatchString(p)
}

func postPageID(p string) string {
	if match := canonicalPostPage.FindStringSubmatch(p); len(match) > 0 {
		return match[1]
	}
	// These action paths would otherwise inherit legacy reader privileges.
	if match := legacyPostPage.FindStringSubmatch(p); len(match) > 0 && match[2] != "add-to" && match[2] != "visibility" {
		return match[1]
	}
	return ""
}

// The local settings API mirrors the document paths. Form actions stay
// on their original document routes and never become API endpoints.
func settingsPage(p string) bool {
	return p == "/settings" || p == "/settings/agents" || p == notificationsPath || persona.MatchString(p)
}

func uiPage(p string) bool {
	switch p {
	case "/", "/media", "/groups/new":
		return true
	}
	return postPageID(p) != "" || revision.MatchString(p) || postManagement.MatchString(p) ||
		mediaViewer.MatchString(p) || settingsPage(p) || groupPage.MatchString(p)
}

func mutation(p string) bool {
	return p == notificationsPath || postWrite.MatchString(p) || mediaWrite.MatchString(p) || personaWrite.MatchString(p)
}

func navigationAllowed(u *url.URL) bool {
	return appURL(u) && cleanPath(u) &&
		(uiPage(u.Path) || mutation(u.Path) || artifact.MatchString(u.Path) || u.Path == framePath || u.Path == launchPath)
}

func servedRoute(method string, u *url.URL) bool {
	if !cleanPath(u) {
		return false
	}
	// API calls and file pages are subresources only. Keep API writes out of
	// mutation so they cannot trigger a navigation or form handoff.
	if spaForm.MatchString(u.Path) {
		return method == http.MethodGet || method == http.MethodPost
	}
	if page, ok := strings.CutPrefix(u.Path, apiPrefix); ok && settingsPage(page) {
		// Appearance uses the session only. The profile API is deployed-only.
		return method == http.MethodGet && page != "/settings"
	}
	if method == http.MethodGet && (spaRead.MatchString(u.Path) || managementRead.MatchString(u.Path) || fileRead.MatchString(u.Path)) {
		return true
	}
	switch method {
	case http.MethodGet, http.MethodHead:
		return u.Path == launchPath || uiPage(u.Path) || artifact.MatchString(u.Path) ||
			file.MatchString(u.Path) || preview.MatchString(u.Path) || isOriginal(u.Path) || strings.HasPrefix(u.Path, "/static/")
	case http.MethodPost:
		return mutation(u.Path)
	}
	return false
}

func redirectTarget(method string, from *url.URL, status int, locations []string) *url.URL {
	if len(locations) != 1 {
		return nil
	}
	raw := locations[0]
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return nil
	}
	dest, err := url.Parse(raw)
	if err != nil || dest.Host != "" || dest.Fragment != "" || strings.Contains(raw, "#") ||
		!cleanPath(dest) {
		return nil
	}
	query, err := url.ParseQuery(dest.RawQuery)
	if err != nil || query.Has(ticketKey) {
		return nil
	}
	if (method == http.MethodGet || method == http.MethodHead) && status == http.StatusMovedPermanently {
		sourcePost, destPost := postPageID(from.Path), postPageID(dest.Path)
		if sourcePost != "" && sourcePost == destPost &&
			dest.Path != from.Path && dest.Path != "/p/"+destPost && dest.RawQuery == from.RawQuery {
			return dest
		}
	}
	if method != http.MethodPost || status != http.StatusSeeOther {
		return nil
	}
	if from.Path == notificationsPath && dest.Path == from.Path && !dest.ForceQuery && dest.RawQuery == "" {
		return dest
	}
	if post := postWrite.FindStringSubmatch(from.Path); len(post) > 0 {
		if dest.Path == "/" && !dest.ForceQuery && libraryQuery(query) {
			return dest
		}
		if post[2] == "status" && postPageID(dest.Path) == post[1] &&
			dest.Path != "/p/"+post[1] && viewQuery(query) {
			return dest
		}
	}
	if mediaWrite.MatchString(from.Path) && dest.Path == "/media" && dest.RawQuery == "" {
		return dest
	}
	if personaWrite.MatchString(from.Path) && persona.MatchString(dest.Path) &&
		len(query) == 1 && len(query["notice"]) == 1 {
		switch query.Get("notice") {
		case "persona-created", "persona-saved", "persona-deleted", "persona-archived", "persona-unarchived":
			return dest
		}
	}
	return nil
}

// Only allow return filters produced by web.libraryFilter.url. No redirect
// destinations, navigation tickets or nested return queries.
func libraryQuery(query url.Values) bool {
	for key, values := range query {
		if key != "type" && len(values) != 1 {
			return false
		}
		for _, value := range values {
			switch key {
			case "q":
				if value != "" && utf8.RuneCountInString(value) <= 200 {
					continue
				}
			case "offset":
				if n, err := strconv.Atoi(value); err == nil && n > 0 && strconv.Itoa(n) == value {
					continue
				}
			default:
				if slices.Contains(libraryOptions[key], value) {
					continue
				}
			}
			return false
		}
	}
	return true
}

var libraryOptions = map[string][]string{
	"type":       {"page", "markdown", "slides", "mermaid", "html", "design", "txt", "log", "csv", "json", "image"},
	"status":     {"draft", "published"},
	"visibility": {"private", "team", "link"},
	"sort":       {"created", "published", "title"},
	"scope":      {"mine"},
	"view":       {"grid"},
	"show":       {"collections", "series"},
}

func viewQuery(query url.Values) bool {
	for key, values := range query {
		if len(values) != 1 {
			return false
		}
		switch key {
		case "group":
			if idPattern.MatchString(values[0]) {
				continue
			}
		case "from":
			if filters, err := url.ParseQuery(values[0]); err == nil && len(filters) > 0 && libraryQuery(filters) {
				continue
			}
		case "view":
			switch values[0] {
			case "source", "html":
				continue
			}
		case "panel":
			switch values[0] {
			case "about", "details", "revisions", "contents", "none":
				continue
			}
		}
		return false
	}
	return true
}

// Only the top-frame preload knows the window key. These actions must
// also follow a native user gesture and never reach the local HTTP service.
func nativeIntent(u *url.URL, key string, userInitiated bool) (string, string) {
	if !userInitiated || !appURL(u) || !cleanPath(u) || u.Fragment != "" || (u.Path != openPath && u.Path != downloadPath) {
		return "", ""
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["key"]) != 1 || q.Get("key") != key || len(q["url"]) != 1 {
		return "", ""
	}
	switch u.Path {
	case downloadPath:
		if path := downloadTarget(q); path != "" {
			return downloadPath, path
		}
	case openPath:
		if external, ok := safeExternal(q.Get("url")); len(q) == 2 && ok {
			return openPath, external.String()
		}
	}
	return "", ""
}

func safeExternal(raw string) (*url.URL, bool) {
	if len(raw) > 8192 || strings.ContainsRune(raw, '\\') || strings.ContainsFunc(raw, unicode.IsSpace) ||
		strings.ContainsFunc(raw, unicode.IsControl) {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Opaque != "" ||
		u.Hostname() == "" {
		return nil, false
	}
	switch strings.ToLower(strings.TrimSuffix(u.Hostname(), ".")) {
	case "arto.local", "agent.arto.local":
		return nil, false
	}
	return u, true
}

// socketOrigin is fixed independently of the webview's request authority.
var socketOrigin = mustOrigin(localservice.Origin)

func mustOrigin(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return u
}
