package posts

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/markdown"
)

// Limits that agents are told about (MCP tool schemas and posting guide);
// mcpserver's tests check its descriptions against these.
const (
	MaxBodyRunes         = 100_000
	MaxTitleRunes        = markdown.MaxTitleRunes
	MaxSummaryRunes      = 300
	MaxEditNoteRunes     = 500
	MaxSlugLen           = 80
	MaxSlides            = 100
	MaxArtifactHTMLBytes = 1 << 20
)

const (
	maxNameRunes  = 64
	maxBriefRunes = 2000
	maxHandleLen  = 32
	maxViaRunes   = 128
	maxURLLen     = 2048
)

var (
	handleRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)
	mediaPathRe = regexp.MustCompile(`^/media/[A-Za-z0-9._-]+$`)
)

func normalizeHandle(h string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(h), "@"))
}

func validateHandle(field, h string) error {
	if !handleRe.MatchString(h) {
		return invalid(field, "must be 2-32 chars of a-z, 0-9, _ or -, starting with a letter or digit")
	}
	return nil
}

// requireActor rejects an actor without a user or a team.
func requireActor(a Actor) error {
	if a.UserID == "" {
		return invalid("user", "required")
	}
	if a.TeamID == "" {
		return invalid("team", "required")
	}
	return nil
}

// requireOwner rejects an empty owner: every op acts for one user.
func requireOwner(ownerID string) error {
	if ownerID == "" {
		return invalid("owner", "required")
	}
	return nil
}

func normalizeVia(via string) (string, error) {
	via = singleLine(via)
	return via, checkLen("via", via, maxViaRunes)
}

// normalize validates and normalizes in: handle per handleRe, name 1-64 runes
// on one line, brief up to 2000 runes of trimmed multi-line text.
func (in PersonaInput) normalize() (PersonaInput, error) {
	out := PersonaInput{
		Handle: normalizeHandle(in.Handle),
		Name:   singleLine(in.Name),
		Brief:  strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(in.Brief, "\r\n", "\n"), "\r", "\n")),
	}
	if err := validateHandle("handle", out.Handle); err != nil {
		return PersonaInput{}, err
	}
	if out.Name == "" {
		return PersonaInput{}, invalid("name", "required")
	}
	if err := checkLen("name", out.Name, maxNameRunes); err != nil {
		return PersonaInput{}, err
	}
	if err := checkLen("brief", out.Brief, maxBriefRunes); err != nil {
		return PersonaInput{}, err
	}
	return out, nil
}

// handleFromName derives a persona handle from a display name: lowercase,
// runs of other characters become "-", trimmed to 32 chars; "me" if nothing
// usable remains.
func handleFromName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	h := strings.Trim(b.String(), "-_")
	if len(h) > maxHandleLen {
		h = strings.TrimRight(h[:maxHandleLen], "-_")
	}
	if !handleRe.MatchString(h) {
		return "me"
	}
	return h
}

// suffixHandle returns base with "-n" appended, shortening base to stay
// within the handle length.
func suffixHandle(base string, n int) string {
	suffix := "-" + strconv.Itoa(n)
	if len(base)+len(suffix) > maxHandleLen {
		base = strings.TrimRight(base[:maxHandleLen-len(suffix)], "-_")
	}
	return base + suffix
}

// singleLine trims and collapses all whitespace runs to one space.
func singleLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func checkLen(field, s string, maxRunes int) error {
	if utf8.RuneCountInString(s) > maxRunes {
		return tooLong(field, maxRunes)
	}
	return nil
}

// tooLong states the limit so every transport can show it as is.
func tooLong(field string, max int) error {
	return invalid(field, "must be at most "+strconv.Itoa(max)+" characters")
}

// validateURL accepts "", absolute http(s) URLs and, if allowMedia, /media/ paths.
func validateURL(field, raw string, allowMedia bool) error {
	if raw == "" {
		return nil
	}
	if len(raw) > maxURLLen {
		return tooLong(field, maxURLLen)
	}
	if allowMedia && mediaPathRe.MatchString(raw) {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		if allowMedia {
			return invalid(field, "must be an http(s) URL or a /media/ path")
		}
		return invalid(field, "must be an http(s) URL")
	}
	return nil
}

func validateBody(body string) error {
	if strings.TrimSpace(body) == "" {
		return invalid("body_markdown", "required")
	}
	return checkLen("body_markdown", body, MaxBodyRunes)
}

// slugify returns a lowercase ASCII kebab slug of at most 80 chars.
func slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.TrimRight(b.String(), "-")
	if len(slug) > MaxSlugLen {
		slug = slug[:MaxSlugLen]
		if i := strings.LastIndexByte(slug, '-'); i > MaxSlugLen/2 {
			slug = slug[:i]
		}
		slug = strings.TrimRight(slug, "-")
	}
	return slug
}

// deriveSlug builds a slug from the title, or the first words of the body.
func deriveSlug(title, bodyText string) string {
	src := title
	if src == "" {
		words := strings.Fields(bodyText)
		src = strings.Join(words[:min(len(words), 8)], " ")
	}
	if s := slugify(src); s != "" {
		return s
	}
	return "post"
}
