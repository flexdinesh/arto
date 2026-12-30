package localinstall

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Upgrade checks inspect the SQLite file the local configuration names; a
// Postgres backend has none.
func TestLocalDatabaseFollowsConfig(t *testing.T) {
	data := t.TempDir()
	got, err := localDatabase(data)
	if err != nil || got != filepath.Join(data, "arto.db") {
		t.Fatalf("default = %q, %v", got, err)
	}
	file := filepath.Join(data, "config.toml")
	if err := os.WriteFile(file, []byte("[storage.data]\npath = \"db/custom.db\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := localDatabase(data); err != nil || got != filepath.Join(data, "db", "custom.db") {
		t.Fatalf("configured = %q, %v", got, err)
	}
	if err := os.WriteFile(file, []byte("[storage.data]\nbackend = \"postgres\"\nurl = \"postgres://x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := localDatabase(data); err != nil || got != "" {
		t.Fatalf("postgres = %q, %v, want no SQLite file", got, err)
	}
	if err := checkSchema(t.Context(), "", "1.0.0", 1); err != nil {
		t.Fatalf("postgres schema check = %v, want skipped", err)
	}
	if err := os.WriteFile(file, []byte("unknown = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := localDatabase(data); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("invalid config = %v", err)
	}
}
