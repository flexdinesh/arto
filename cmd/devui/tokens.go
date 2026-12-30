package main

import (
	"fmt"
	"html/template"
	"regexp"
	"strings"
)

// Tier is one of tokens.css's three tiers, in source order: the first :root
// block (primitives), @theme (semantic) and the :root block after it
// (motion and component).
type Tier struct {
	Name   string
	Groups []Group
}

// Group is a run of tokens under one source comment: Title is its head
// ("accent"), About the whole comment.
type Group struct {
	Title, About string
	Tokens       []Token
}

// Token is one custom property. Kind picks its specimen in the catalog.
// LineHeight and Tracking name the --text-* sub-properties, when set.
type Token struct {
	Name, Value, Note    string
	Kind                 string
	LineHeight, Tracking string
}

// Themed reports whether the value differs between the light and dark
// scheme, so its specimen shows both.
func (t Token) Themed() bool { return strings.Contains(t.Value, "light-dark(") }

// Var is the token as a CSS value for a specimen's custom property. The name
// matched tokenName, so it is safe in a style attribute.
func (t Token) Var() template.CSS { return template.CSS("var(" + t.Name + ")") }

// LineHeightVar and TrackingVar are the sub-properties as CSS values
// ("normal" when the role sets none).
func (t Token) LineHeightVar() template.CSS { return subVar(t.LineHeight) }
func (t Token) TrackingVar() template.CSS   { return subVar(t.Tracking) }

func subVar(name string) template.CSS {
	if name == "" {
		return "normal"
	}
	return template.CSS("var(" + name + ")")
}

var (
	tokenName   = regexp.MustCompile(`^--[a-z0-9]+(-[a-z0-9]+)*$`)
	subProperty = regexp.MustCompile(`^(--text-[a-z0-9-]+?)--(line-height|letter-spacing)$`)
	colourValue = regexp.MustCompile(`^(#|oklch\(|rgba?\(|hsla?\(|color-mix\(|light-dark\()`)
	numbering   = regexp.MustCompile(`^[0-9]+\.\s*`)
)

var tierNames = []string{"Primitives", "Semantic", "Component and motion"}

// parseTokens reads the :root and @theme blocks of tokens.css. Nested rules
// (data-theme overrides, media queries) are skipped.
func parseTokens(src string) ([]Tier, error) {
	var tiers []Tier
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("unclosed comment at byte %d", i)
			}
			i += end + 4
		case isSpace(src[i]):
			i++
		default:
			open := strings.IndexByte(src[i:], '{')
			if open < 0 {
				return tiers, nil
			}
			selector := strings.TrimSpace(src[i : i+open])
			body, next, err := block(src, i+open)
			if err != nil {
				return nil, err
			}
			if selector == ":root" || strings.HasPrefix(selector, "@theme") {
				if len(tiers) == len(tierNames) {
					return nil, fmt.Errorf("more than %d token blocks", len(tierNames))
				}
				tiers = append(tiers, Tier{Name: tierNames[len(tiers)], Groups: declarations(body, len(tiers))})
			}
			i = next
		}
	}
	if len(tiers) != len(tierNames) {
		return nil, fmt.Errorf("found %d token blocks, want %d (primitives :root, @theme, component :root)", len(tiers), len(tierNames))
	}
	return tiers, nil
}

// block returns the body of the brace block opening at src[open] and the
// index after its closing brace.
func block(src string, open int) (body string, next int, err error) {
	depth := 0
	for i := open; i < len(src); i++ {
		switch {
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return "", 0, fmt.Errorf("unclosed comment at byte %d", i)
			}
			i += end + 3
		case src[i] == '{':
			depth++
		case src[i] == '}':
			depth--
			if depth == 0 {
				return src[open+1 : i], i + 1, nil
			}
		}
	}
	return "", 0, fmt.Errorf("unclosed block at byte %d", open)
}

// declarations groups a block's top-level custom properties under the
// comment lines above them. A comment on a declaration's own line is its note.
func declarations(body string, tier int) []Group {
	var groups []Group
	type at struct{ group, token int }
	byName := map[string]at{}
	sameLine := false // the last thing read was a token, no newline since
	for i := 0; i < len(body); {
		switch {
		case strings.HasPrefix(body[i:], "/*"):
			end := strings.Index(body[i+2:], "*/")
			text := strings.TrimSpace(body[i+2 : i+2+end])
			i += end + 4
			if sameLine {
				g := &groups[len(groups)-1]
				g.Tokens[len(g.Tokens)-1].Note = text
				continue
			}
			about := numbering.ReplaceAllString(strings.Trim(strings.Join(strings.Fields(text), " "), "- "), "")
			title := about
			if i := strings.IndexAny(title, ":("); i > 0 {
				title = strings.TrimSpace(title[:i])
			}
			if title == about {
				about = ""
			}
			groups = append(groups, Group{Title: title, About: about})
		case body[i] == '\n':
			sameLine = false
			i++
		case isSpace(body[i]):
			i++
		case body[i] == '}':
			i++
		default:
			semi := strings.IndexByte(body[i:], ';')
			brace := strings.IndexByte(body[i:], '{')
			if brace >= 0 && (semi < 0 || brace < semi) {
				_, next, err := block(body, i+brace)
				if err != nil {
					return groups
				}
				i = next
				continue
			}
			if semi < 0 {
				return groups
			}
			name, value, _ := strings.Cut(body[i:i+semi], ":")
			name, value = strings.TrimSpace(name), strings.Join(strings.Fields(value), " ")
			i += semi + 1
			if m := subProperty.FindStringSubmatch(name); m != nil {
				if pos, ok := byName[m[1]]; ok {
					tok := &groups[pos.group].Tokens[pos.token]
					if m[2] == "line-height" {
						tok.LineHeight = name
					} else {
						tok.Tracking = name
					}
				}
				continue
			}
			if !tokenName.MatchString(name) {
				continue
			}
			if len(groups) == 0 {
				groups = append(groups, Group{})
			}
			g := &groups[len(groups)-1]
			g.Tokens = append(g.Tokens, Token{Name: name, Value: value, Kind: kind(name, value, tier)})
			byName[name] = at{len(groups) - 1, len(g.Tokens) - 1}
			sameLine = true
		}
	}
	var out []Group
	for _, g := range groups {
		if len(g.Tokens) > 0 {
			out = append(out, g)
		}
	}
	return out
}

func kind(name, value string, tier int) string {
	has := func(p ...string) bool {
		for _, s := range p {
			if strings.HasPrefix(name, s) {
				return true
			}
		}
		return false
	}
	switch {
	case has("--color-") || (tier == 0 && colourValue.MatchString(value)):
		return "color"
	case has("--text-", "--size-"):
		return "text"
	case has("--font-weight-"):
		return "weight"
	case has("--font-", "--default-"):
		return "font"
	case has("--tracking-"):
		return "tracking"
	case has("--leading-"):
		return "leading"
	case has("--shadow-"):
		return "shadow"
	case has("--radius-"):
		return "radius"
	case has("--spacing-") || (tier == 2 && (strings.HasSuffix(value, "rem") || strings.HasPrefix(value, "var(--spacing-"))):
		return "length"
	}
	return "value"
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
