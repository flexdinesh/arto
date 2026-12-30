package media

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxFilenameBytes = 255
	// A title taken from alt text is its first clause of at least
	// minClauseRunes, cut at a word to at most maxTitleRunes.
	minClauseRunes = 12
	maxTitleRunes  = 60
)

// cleanFilename is the basename of a client's file name, or "" when nothing
// safe to show is left. A name is optional, so a bad one never fails an
// upload.
func cleanFilename(name string) string {
	if !utf8.ValidString(name) {
		return ""
	}
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(name)
	if name == "." || name == ".." || len(name) > maxFilenameBytes || strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}) {
		return ""
	}
	return name
}

// Title names the image in lists: its file name, else a short form of its
// alt text, else its stored name.
func (i Image) Title() string {
	if i.Filename != "" {
		return i.Filename
	}
	if title := altTitle(i.Alt); title != "" {
		return title
	}
	return i.ID + "." + i.Ext
}

func altTitle(alt string) string {
	alt = strings.TrimSpace(alt)
	for at, r := range alt {
		if !strings.ContainsRune(".,;", r) || utf8.RuneCountInString(alt[:at]) < minClauseRunes {
			continue
		}
		if rest := alt[at+1:]; rest == "" || rest[0] == ' ' {
			alt = alt[:at]
			break
		}
	}
	runes := []rune(alt)
	if len(runes) <= maxTitleRunes {
		return alt
	}
	cut := string(runes[:maxTitleRunes])
	if i := strings.LastIndexByte(cut, ' '); i > 0 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " .,;:") + "…"
}
