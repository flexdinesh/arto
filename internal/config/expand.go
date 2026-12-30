package config

import (
	"fmt"
	"strings"
)

// expand replaces ${VAR} in v, the value of key, with the variable's value.
// "$${" is a literal "${"; any other "$" is kept as is. An unset variable
// is an error naming key and variable; a set but empty one expands to "".
func expand(key, v string, lookup func(string) (string, bool)) (string, error) {
	if !strings.Contains(v, "$") {
		return v, nil
	}
	var b strings.Builder
	for i := 0; i < len(v); {
		switch {
		case strings.HasPrefix(v[i:], "$${"):
			b.WriteString("${")
			i += 3
		case strings.HasPrefix(v[i:], "${"):
			end := strings.IndexByte(v[i+2:], '}')
			if end < 0 {
				return "", fmt.Errorf("%s: unterminated ${ (write $${ for a literal ${)", key)
			}
			name := v[i+2 : i+2+end]
			if !validVarName(name) {
				return "", fmt.Errorf("%s: ${%s} is not a valid environment variable reference: use letters, digits and underscores, not starting with a digit (write $${ for a literal ${)", key, name)
			}
			value, ok := lookup(name)
			if !ok {
				return "", fmt.Errorf("%s references environment variable %s, which is not set", key, name)
			}
			b.WriteString(value)
			i += 2 + end + 1
		default:
			b.WriteByte(v[i])
			i++
		}
	}
	return b.String(), nil
}

func validVarName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
