package web

import (
	"html/template"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/ui"
)

const (
	libraryPageSize = 25

	// searchLimit is how many live results the global search shows,
	// recentLimit how many artifacts it offers before a query and groupLimit
	// how many collections and series lead the results.
	searchLimit = 8
	groupLimit  = 3
	recentLimit = 5
	// searchPageLimit is how many artifacts the Search destination asks for.
	searchPageLimit = 25
	// recentCount is how many recently updated artifacts the navigation lists:
	// all of them as a page on small screens, the first five in the sidebar.
	recentCount   = 8
	mediaPageSize = 48
	maxQueryRunes = 200
	maxFormBytes  = 4 << 10
)

var (
	idRe   = regexp.MustCompile(`^[a-z0-9]{1,64}$`)
	slugRe = regexp.MustCompile(`^[a-z0-9-]{1,200}$`)
)

// validID accepts post ids (lowercase base32) and media ids (hex).
func validID(id string) bool { return idRe.MatchString(id) }

// via is recorded on revisions written from the app.
const via = "web"

func accessLabel(v string) string {
	if v == "link" {
		return "Unlisted"
	}
	return capitalize(v)
}

func funcs() template.FuncMap {
	return template.FuncMap{
		"groupIcon":   groupIcon,
		"partNumber":  func(i int) int { return i + 1 },
		"minutes":     func(p posts.Post) int { return max(1, p.ReadingMinutes) },
		"label":       label,
		"summary":     artifactSummary,
		"metric":      artifactMetric,
		"fileName":    fileName,
		"capitalize":  capitalize,
		"formatLabel": formatLabel,
		"formatName":  formatName,
		"designIcons": func() []string { return designIcons },
		"displayURL": func(s string) string {
			s = strings.TrimPrefix(s, "https://")
			return strings.TrimPrefix(s, "http://")
		},
	}
}

// formatLabel names a format in prose.
func formatLabel(format posts.Format) string {
	return linkpreview.FormatLabel(format)
}

// formatName is the format token used by the format partial.
func formatName(format posts.Format) string {
	if format == "" {
		return string(posts.FormatPage)
	}
	return string(format)
}

// label is the shared reader-facing title. Revisions still show stored titles.
func label(p posts.Post) string {
	return p.DisplayTitle()
}

func artifactSummary(p posts.Post) string {
	if p.Title == "" && strings.Join(strings.Fields(p.Summary), " ") != "" {
		// DisplayTitle already uses the supplied summary for this legacy row.
		return ""
	}
	return p.Summary
}

// artifactMetric is the list form of the primary fact: grouped digits and
// rounded sizes. Link previews keep linkpreview.MetricLabel's exact text.
func artifactMetric(p posts.Post) string {
	metric := p.Metadata("", "").Metric
	if metric == nil {
		return ""
	}
	if metric.Kind == "source_bytes" {
		return ui.FileSize(int64(metric.Value))
	}
	label := linkpreview.MetricLabel(metric)
	if n := strconv.Itoa(metric.Value); strings.HasPrefix(label, n+" ") {
		return thousands(metric.Value) + label[len(n):]
	}
	return label
}

func fileName(p posts.Post) string {
	if p.File != nil {
		return p.File.Name
	}
	name := p.Slug
	if name == "" {
		name = p.ID
	}
	switch {
	case p.IsMermaid():
		return name + ".mmd"
	case p.HasDocument():
		return name + ".html"
	}
	return name + ".md"
}

// capRunes cuts s to at most n runes.
func capRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func capitalize(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}
