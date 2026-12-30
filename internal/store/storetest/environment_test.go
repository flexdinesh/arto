package storetest

import (
	"database/sql"
	"testing"
)

func TestMaintenanceURL(t *testing.T) {
	for _, raw := range []string{"", "postgres://", "https://host/db", "postgres://host", "%"} {
		if _, err := maintenanceURL(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, raw := range []string{"postgres://user:password@host:5432/postgres?sslmode=disable", "postgresql://host/maintenance"} {
		u, err := maintenanceURL(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := withDatabase(u, "fresh"); got == raw {
			t.Fatal("database not replaced")
		}
	}
}

func TestFreshAndEmptyDatabases(t *testing.T) {
	t.Parallel()
	first, second := URL(t), URL(t)
	if first == second {
		t.Fatal("database reused")
	}
	_ = Open(t)
	raw := EmptyURL(t)
	empty, err := sql.Open("pgx", raw)
	if err != nil {
		t.Fatal(err)
	}
	defer empty.Close()
	var tables int
	if err := empty.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'").Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("empty schema tables=%d err=%v", tables, err)
	}
	admin, _ := start(t)
	var count int
	// Verify empty databases are created separately from the migrated template.
	if raw == first || raw == second {
		t.Fatal("empty database reused")
	}
	if err := admin.QueryRow("SELECT count(*) FROM pg_database WHERE datname = $1", template).Scan(&count); err != nil || count != 1 {
		t.Fatalf("unique template missing: count=%d err=%v", count, err)
	}
}
