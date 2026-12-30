// Package storetest provides migrated Postgres and SQLite databases for tests.
// The first Postgres call uses ARTO_TEST_DATABASE_URL when supplied or starts
// a throwaway testcontainers server. The URL must identify a dedicated test
// service with database-creation privileges. Each process migrates a unique
// template; every test gets its own copy. Service teardown removes templates.
package storetest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"flag"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver
	"github.com/testcontainers/testcontainers-go"
	tclog "github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/flexdinesh/arto/internal/store"
)

// PostgresImage is the server image tests run against. compose.dev.yml uses
// the same one (a test checks).
const PostgresImage = "postgres:18-alpine"

var template = "arto_template_" + hex.EncodeToString(randomBytes())

func randomBytes() []byte {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// The Docker banner and container progress would bury failures in every
// failing package's output; -v keeps them. Errors still come back. Set
// before any test runs: testcontainers reads the global logger whenever it
// starts a container, so a write from a running test would race another
// helper's (s3test) container start.
func init() { tclog.SetDefault(verboseLogger{tclog.Default()}) }

type verboseLogger struct{ tclog.Logger }

func (l verboseLogger) Printf(format string, v ...any) {
	if flag.Parsed() && testing.Verbose() {
		l.Logger.Printf(format, v...)
	}
}

var server struct {
	once  sync.Once
	base  *url.URL // the server's maintenance database
	admin *sql.DB
	err   error
}

// Open returns a fresh migrated database, closed and dropped on cleanup.
func Open(t testing.TB) *store.DB {
	t.Helper()
	return OpenURL(t, URL(t))
}

// OpenURL opens the Postgres database at url (from URL), closed on cleanup.
// Opening a URL again gives another set of pools, as a restarted process has.
func OpenURL(t testing.TB, url string) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), url, store.Options{MaxConns: 6})
	if err != nil {
		t.Fatalf("storetest: open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("storetest: close: %v", err)
		}
	})
	return db
}

// URL returns the URL of a fresh migrated database, dropped on cleanup.
func URL(t testing.TB) string {
	t.Helper()
	return create(t, "TEMPLATE "+template)
}

// EmptyURL returns the URL of a fresh database without any schema, dropped
// on cleanup.
func EmptyURL(t testing.TB) string {
	t.Helper()
	return create(t, "TEMPLATE template0")
}

func create(t testing.TB, from string) string {
	t.Helper()
	admin, base := start(t)
	name := "t_" + randomHex(t)
	ctx := context.Background()
	// Identifiers cannot be bound; name is generated hex.
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name+" "+from); err != nil {
		t.Fatalf("storetest: create database: %v", err)
	}
	// Registered first, so it runs after the cleanups that close pools.
	t.Cleanup(func() {
		if _, err := admin.ExecContext(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("storetest: drop database: %v", err)
		}
	})
	return withDatabase(base, name)
}

func start(t testing.TB) (*sql.DB, *url.URL) {
	t.Helper()
	server.once.Do(func() {
		server.base, server.admin, server.err = boot(context.Background())
	})
	if server.err != nil {
		t.Fatalf("storetest: Postgres test server: %v", server.err)
	}
	return server.admin, server.base
}

// boot starts the server and migrates the template. The container lives
// until the test process exits (testcontainers' reaper removes it).
func boot(ctx context.Context) (*url.URL, *sql.DB, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	raw, supplied := os.LookupEnv("ARTO_TEST_DATABASE_URL")
	if !supplied {
		c, err := postgres.Run(ctx, PostgresImage,
			postgres.WithDatabase("postgres"),
			postgres.WithUsername("arto"),
			postgres.WithPassword("arto"),
			postgres.BasicWaitStrategies(),
			// Durability is pointless for throwaway data.
			testcontainers.WithTmpfs(map[string]string{"/var/lib/postgresql": "rw"}),
			testcontainers.WithCmdArgs("-c", "synchronous_commit=off", "-c", "full_page_writes=off",
				"-c", "max_connections=400"),
		)
		if err != nil {
			return nil, nil, fmt.Errorf("start container: %w", err)
		}
		raw, err = c.ConnectionString(ctx, "sslmode=disable")
		if err != nil {
			return nil, nil, fmt.Errorf("connection string: %w", err)
		}
	}
	base, err := maintenanceURL(raw)
	if err != nil {
		return nil, nil, err
	}
	admin, err := sql.Open("pgx", raw)
	if err != nil {
		return nil, nil, fmt.Errorf("open admin pool: %w", err)
	}
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+template); err != nil {
		return nil, nil, fmt.Errorf("create template: %w", err)
	}
	// Migrate, then disconnect: a template cannot be copied while in use.
	db, err := store.Open(ctx, withDatabase(base, template), store.Options{MaxConns: 2})
	if err != nil {
		return nil, nil, fmt.Errorf("migrate template: %w", err)
	}
	if err := db.Close(); err != nil {
		return nil, nil, fmt.Errorf("close template: %w", err)
	}
	return base, admin, nil
}

func withDatabase(base *url.URL, name string) string {
	u := *base
	u.Path = "/" + name
	return u.String()
}

func randomHex(t testing.TB) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("storetest: random name: %v", err)
	}
	return hex.EncodeToString(b)
}

// maintenanceURL rejects invalid supplied configuration without starting Docker.
func maintenanceURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" || u.Path == "" || u.Path == "/" {
		return nil, fmt.Errorf("ARTO_TEST_DATABASE_URL must be a Postgres maintenance URL with host and database")
	}
	return u, nil
}
