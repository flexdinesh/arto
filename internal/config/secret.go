package config

import (
	"fmt"
	"log/slog"
)

// redacted replaces a set secret wherever it is printed or logged.
const redacted = "[redacted]"

// Secret holds a value that must never be printed or logged, such as a
// database URL with a password or an OAuth client secret. Every formatting,
// logging and text-encoding path prints "[redacted]" (or nothing when
// empty); only Reveal returns the value.
type Secret struct{ value string }

// NewSecret wraps v.
func NewSecret(v string) Secret { return Secret{value: v} }

// Reveal returns the secret value. Pass it only to the code that uses it.
func (s Secret) Reveal() string { return s.value }

// IsSet reports whether the secret is non-empty.
func (s Secret) IsSet() bool { return s.value != "" }

// String returns "[redacted]", or "" for an empty secret.
func (s Secret) String() string {
	if s.value == "" {
		return ""
	}
	return redacted
}

// Format prints String for every verb, including %#v, %q and %x.
func (s Secret) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(s.String())) }

// LogValue keeps the value out of slog output.
func (s Secret) LogValue() slog.Value { return slog.StringValue(s.String()) }

// MarshalText keeps the value out of JSON and TOML encodings.
func (s Secret) MarshalText() ([]byte, error) { return []byte(s.String()), nil }
