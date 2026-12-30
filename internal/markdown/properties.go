package markdown

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const MaxProperties = 20

type property struct {
	key   string
	value string
}

// readProperties blanks recognized front matter in-place with spaces. Keeping
// the newlines and byte offsets preserves diagnostic positions in the body.
func readProperties(source []byte, a *analysis) ([]byte, []property) {
	payload, end := propertyBounds(source)
	if payload == 0 {
		return source, nil
	}
	if end < 0 {
		if a != nil {
			a.add(0, "front-matter", Error, "Close the YAML front matter with --- on its own line.")
		}
		return source, nil
	}
	props, line, col, issue := parseProperties(source[payload:end])
	if issue != "" && a != nil {
		pos := 0
		if line > 0 && line < len(a.starts) {
			pos = a.starts[line]
			for range col - 1 {
				_, size := utf8.DecodeRuneInString(a.source[pos:])
				pos += size
			}
		}
		a.add(pos, "front-matter", Error, issue)
	}
	_, after, _ := bytes.Cut(source[end:], []byte("\n"))
	stop := len(source) - len(after)
	for i := range stop {
		if source[i] != '\n' {
			source[i] = ' '
		}
	}
	return source, props
}

func propertyBounds(source []byte) (payload, end int) {
	first, rest, ok := bytes.Cut(source, []byte("\n"))
	if !ok || !bytes.Equal(bytes.TrimRight(first, " \t\r"), []byte("---")) {
		return 0, 0
	}
	payload = len(first) + 1
	offset := payload
	for len(rest) > 0 {
		line, next, _ := bytes.Cut(rest, []byte("\n"))
		if bytes.Equal(bytes.TrimRight(line, " \t\r"), []byte("---")) {
			return payload, offset
		}
		offset += len(rest) - len(next)
		rest = next
	}
	// A leading separator alone is ordinary Markdown. An opening separator
	// followed by a mapping key signals an attempted front matter block.
	for line := range bytes.SplitSeq(source[payload:], []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		if key, val, found := bytes.Cut(line, []byte(":")); found && len(bytes.TrimSpace(key)) > 0 &&
			(len(val) == 0 || val[0] == ' ' || val[0] == '\t') {
			return payload, -1
		}
		break
	}
	return 0, 0
}

func parseProperties(source []byte) ([]property, int, int, string) {
	const flat = "Use a flat YAML map with text keys and scalar values or lists of scalars."
	d := yaml.NewDecoder(bytes.NewReader(source))
	var doc yaml.Node
	if err := d.Decode(&doc); err != nil {
		if err == io.EOF {
			return nil, 0, 0, ""
		}
		return nil, 0, 0, "Fix the YAML syntax and use a flat map of scalar properties."
	}
	n := doc.Content[0]
	if n.Kind != yaml.MappingNode {
		return nil, n.Line, n.Column, flat
	}
	var trailing yaml.Node
	if d.Decode(&trailing) != io.EOF {
		return nil, n.Line, n.Column, "Use one YAML mapping in the front matter."
	}
	if len(n.Content)/2 > MaxProperties {
		return nil, n.Line, n.Column, fmt.Sprintf("Keep at most %d front matter keys.", MaxProperties)
	}
	seen := make(map[string]bool, len(n.Content)/2)
	props := make([]property, 0, len(n.Content)/2)
	for i := 0; i < len(n.Content); i += 2 {
		key, val := n.Content[i], n.Content[i+1]
		name := strings.TrimSpace(key.Value)
		if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" || name == "" {
			return nil, key.Line, key.Column, "Use a non-empty text key for each YAML property."
		}
		if seen[name] {
			return nil, key.Line, key.Column, "Use each front matter key only once."
		}
		seen[name] = true
		value, ok := propertyValue(val)
		if !ok {
			return nil, val.Line, val.Column, flat
		}
		props = append(props, property{name, value})
	}
	return props, 0, 0, ""
}

func propertyValue(n *yaml.Node) (string, bool) {
	if n.Kind == yaml.SequenceNode && n.ShortTag() == "!!seq" {
		values := make([]string, 0, len(n.Content))
		for _, item := range n.Content {
			if !propertyScalar(item) {
				return "", false
			}
			values = append(values, item.Value)
		}
		return strings.Join(values, ", "), true
	}
	return n.Value, propertyScalar(n)
}

func propertyScalar(n *yaml.Node) bool {
	if n.Kind != yaml.ScalarNode {
		return false
	}
	switch n.ShortTag() {
	case "!!str", "!!bool", "!!int", "!!float", "!!null", "!!timestamp":
		return true
	}
	return false
}

func renderProperties(props []property) string {
	if len(props) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<dl class="md-props">`)
	for _, p := range props {
		b.WriteString("<div><dt>")
		b.WriteString(html.EscapeString(p.key))
		b.WriteString("</dt><dd>")
		b.WriteString(html.EscapeString(p.value))
		b.WriteString("</dd></div>")
	}
	b.WriteString("</dl>\n")
	return b.String()
}
