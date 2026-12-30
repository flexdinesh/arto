package jobs

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/riverqueue/river/riverdriver"
	"github.com/riverqueue/river/riverdriver/riverdatabasesql"
	"github.com/riverqueue/river/riverdriver/riversqlite"
)

// TestRiverMigrationsExported fails when the pinned River drivers know a
// main-line migration that arto's migration sequences do not contain exactly
// as `river migrate-get` prints it. Version 1 creates River's own ledger,
// which arto never writes: Postgres skips it; SQLite needs it because River's
// SQLite 005 rebuilds that table unconditionally. Bumping River means
// exporting its new migrations (AGENTS.md, River schema upgrades).
func TestRiverMigrationsExported(t *testing.T) {
	for _, c := range []struct {
		name     string
		driver   interface{ GetMigrationFS(line string) fs.FS }
		dir      string
		ledgerV1 bool
	}{
		{"postgres", riverdatabasesql.New(nil), "../store/migrations", false},
		{"sqlite", riversqlite.New(nil), "../store/sqlite_migrations", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ours := readMigrations(t, c.dir)
			files, err := fs.Glob(c.driver.GetMigrationFS(riverdriver.MigrationLineMain), "migration/main/*.up.sql")
			if err != nil || len(files) == 0 {
				t.Fatalf("River migrations: %v (%d files)", err, len(files))
			}
			for _, f := range files {
				prefix, _, _ := strings.Cut(filepath.Base(f), "_")
				version, err := strconv.Atoi(prefix)
				if err != nil {
					t.Fatalf("River migration %s: %v", f, err)
				}
				if version == 1 && !c.ledgerV1 {
					continue
				}
				b, err := fs.ReadFile(c.driver.GetMigrationFS(riverdriver.MigrationLineMain), f)
				if err != nil {
					t.Fatal(err)
				}
				sql := strings.TrimSpace(strings.ReplaceAll(string(b), "/* TEMPLATE: schema */", ""))
				want := fmt.Sprintf("-- River main migration %03d [up]\n%s\n", version, sql)
				if !strings.Contains(ours, want) {
					t.Errorf("River main migration %03d is not exported into %s; see AGENTS.md (River schema upgrades)", version, c.dir)
				}
			}
		})
	}
}

func readMigrations(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
		all.WriteString("\n")
	}
	return all.String()
}
