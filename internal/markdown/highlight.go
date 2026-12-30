package markdown

import (
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// These bound the work of one source view, whatever the source: some of
// chroma's patterns are slow on unusual input. Beyond them the source is
// still shown whole, without colours.
const (
	maxHighlightBytes = 128 << 10
	highlightBudget   = 250 * time.Millisecond
)

// SourceLines splits source into its lines (a final newline ends the last one)
// and returns each as escaped HTML. lang "markdown" and "html" add token spans
// with chroma's class names, "json" the same for complete lines of valid JSON;
// any other lang is plain text.
func SourceLines(lang, source string) []string {
	source = strings.ReplaceAll(source, "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(source, "\n"), "\n")
	if lang == "json" {
		for i, line := range lines {
			lines[i] = jsonLine(line)
		}
		return lines
	}
	colored := chromaLines(lang, source)
	if len(colored) == len(lines) {
		return colored
	}
	for i, line := range lines {
		lines[i] = html.EscapeString(line)
	}
	return lines
}

func chromaLines(lang, source string) []string {
	if len(source) > maxHighlightBytes || (lang != "markdown" && lang != "html") {
		return nil
	}
	lexer := lexers.Get(lang)
	if lexer == nil {
		return nil
	}
	next, err := lexer.Tokenise(nil, source)
	if err != nil {
		return nil
	}
	// chroma.Coalesce would merge tokens for us, but not give the time back
	// while it does.
	var tokens []chroma.Token
	started := time.Now()
	for token := next(); token != chroma.EOF; token = next() {
		if time.Since(started) > highlightBudget {
			return nil
		}
		if n := len(tokens); n > 0 && tokens[n-1].Type == token.Type {
			tokens[n-1].Value += token.Value
			continue
		}
		tokens = append(tokens, token)
	}
	rows := chroma.SplitTokensIntoLines(tokens)
	lines := make([]string, len(rows))
	for i, row := range rows {
		var b strings.Builder
		for _, token := range row {
			writeToken(&b, tokenClass(token.Type), strings.TrimSuffix(token.Value, "\n"))
		}
		lines[i] = b.String()
	}
	return lines
}

// tokenClass is the CSS class chroma's HTML formatter gives a token type.
func tokenClass(t chroma.TokenType) string {
	for t != 0 {
		if class, ok := chroma.StandardTypes[t]; ok {
			return class
		}
		t = t.Parent()
	}
	return ""
}

func writeToken(b *strings.Builder, class, text string) {
	if text == "" {
		return
	}
	if class == "" {
		b.WriteString(html.EscapeString(text))
		return
	}
	b.WriteString(`<span class="` + class + `">` + html.EscapeString(text) + `</span>`)
}

// jsonTokens finds strings (with the colon that makes one a key), literals
// and numbers. Chroma's lexer needs the enclosing object to tell keys from
// values, which a page of a long file does not have.
var jsonTokens = regexp.MustCompile(`("(?:[^"\\]|\\.)*")(\s*:)?|\b(?:true|false|null)\b|-?\d[\d.eE+-]*`)

func jsonLine(line string) string {
	var b strings.Builder
	at := 0
	for _, m := range jsonTokens.FindAllStringSubmatchIndex(line, -1) {
		writeToken(&b, "", line[at:m[0]])
		end, class := m[1], "kc"
		switch {
		case m[4] >= 0: // a key; its colon stays plain
			end, class = m[3], "nt"
		case m[2] >= 0:
			class = "s2"
		case line[m[0]] == '-' || line[m[0]] <= '9':
			class = "m"
		}
		writeToken(&b, class, line[m[0]:end])
		at = end
	}
	writeToken(&b, "", line[at:])
	return b.String()
}
