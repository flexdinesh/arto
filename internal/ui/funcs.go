package ui

import (
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/svgimage"
)

// FuncMap returns template helpers shared by the public and admin templates.
// Times are rendered in UTC; the UI states "times in UTC" where it matters.
//
//	asset "css/site.css"        → /static/css/site.css?v=…
//	isoTime t                   → 2026-10-15T14:32:00Z   (for <time datetime>)
//	clock t                     → 14:32
//	dateShort t                 → 15 Oct
//	dateLong t                  → 15 October 2026
//	dateTime t                  → 15 Oct 2026, 14:32 UTC
//	dayKey t                    → 2026-10-15             (data-day, grouping)
//	dayLabel t                  → Thursday 15 October    (year added when not this year)
//	relTime t                   → just now | 5m ago | 3h ago | 2d ago | 15 Oct | 15 Oct 2025
//	pct n max                   → 64%                    (for style="--pct: …")
//	bytes 1536                  → 1.5 KB
//	thousands 12345             → 12,345
//	plural n "post" "posts"     → 1 post | 3 posts
//	sameDay a b                 → bool
func FuncMap() template.FuncMap {
	return funcMap(time.Now)
}

func funcMap(now func() time.Time) template.FuncMap {
	m := template.FuncMap{
		"asset":           AssetURL,
		"devIcon":         devIcon,
		"iconAsset":       func(site any, name string) string { return AssetURL(iconAsset(devIcon(site), name)) },
		"staticSVG":       svgimage.StaticURL,
		"isoTime":         isoTime,
		"clock":           clock,
		"dateShort":       dateShort,
		"dateLong":        dateLong,
		"dateTime":        dateTime,
		"dayKey":          dayKey,
		"dayLabel":        func(t time.Time) string { return dayLabel(t, now()) },
		"relTime":         func(t time.Time) string { return relTime(t, now()) },
		"age":             func(t time.Time) string { return age(t, now()) },
		"pct":             pct,
		"bytes":           byteSize,
		"thousands":       thousands,
		"plural":          plural,
		"fileBytes":       func(n int64) string { return plural(int(n), "byte", "bytes") },
		"markdownPreview": splitMarkdownPreview,
		"sameDay":         func(a, b time.Time) bool { return dayKey(a) == dayKey(b) },
	}
	for k, v := range componentFuncs() {
		m[k] = v
	}
	return m
}

type markdownPreview struct {
	Properties template.HTML
	Body       template.HTML
}

// The Markdown renderer prepends a definition list with escaped keys and values.
// Splitting its sanitized HTML lets the file panel disclose those properties.
func splitMarkdownPreview(body template.HTML) markdownPreview {
	const endTag = "</dl>"
	if strings.HasPrefix(string(body), `<dl class="md-props">`) {
		if end := strings.Index(string(body), endTag); end >= 0 {
			end += len(endTag)
			return markdownPreview{Properties: body[:end], Body: body[end:]}
		}
	}
	return markdownPreview{Body: body}
}

func isoTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func clock(t time.Time) string   { return t.UTC().Format("15:04") }
func dateShort(t time.Time) string {
	return t.UTC().Format("2 Jan")
}
func dateLong(t time.Time) string { return t.UTC().Format("2 January 2006") }
func dateTime(t time.Time) string { return t.UTC().Format("2 Jan 2006, 15:04 UTC") }
func dayKey(t time.Time) string   { return t.UTC().Format("2006-01-02") }

func dayLabel(t, now time.Time) string {
	t = t.UTC()
	if t.Year() == now.UTC().Year() {
		return t.Format("Monday 2 January")
	}
	return t.Format("Monday 2 January 2006")
}

func relTime(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
	}
	if t.UTC().Year() == now.UTC().Year() {
		return dateShort(t)
	}
	return t.UTC().Format("2 Jan 2006")
}

// age is relTime for narrow places: "now", "5m", "3h", "6d", then the date.
func age(t, now time.Time) string {
	if s := relTime(t, now); s != "just now" {
		return strings.TrimSuffix(s, " ago")
	}
	return "now"
}

func pct(n, total int) string {
	if total <= 0 || n <= 0 {
		return "0%"
	}
	if n >= total {
		return "100%"
	}
	return strconv.FormatFloat(float64(n)*100/float64(total), 'f', 1, 64) + "%"
}

// FileSize is n bytes rounded for reading: 1.5 KB, 33 KB.
func FileSize(n int64) string { return byteSize(n) }

func byteSize(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	f := float64(n)
	for _, suffix := range []string{"KB", "MB", "GB"} {
		f /= unit
		if f < unit || suffix == "GB" {
			if f < 10 {
				return strconv.FormatFloat(f, 'f', 1, 64) + " " + suffix
			}
			return strconv.FormatFloat(f, 'f', 0, 64) + " " + suffix
		}
	}
	return strconv.FormatInt(n, 10) + " B"
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func plural(n int, singular, pluralForm string) string {
	if n == 1 {
		return thousands(n) + " " + singular
	}
	return thousands(n) + " " + pluralForm
}

// devIcon reports whether a page's Site uses the dev icons. Pages without a
// Site (the devui catalog) use the stable ones.
func devIcon(site any) bool {
	s, ok := site.(Site)
	return ok && s.DevIcon
}
