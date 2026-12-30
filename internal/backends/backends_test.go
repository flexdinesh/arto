package backends_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/backends"
	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/store/storetest"
)

func files(t *testing.T) config.Files {
	return config.Files{Backend: config.FilesFilesystem, Path: filepath.Join(t.TempDir(), "files")}
}

// Each engine opens with its queue, index and blob store, starts, closes
// idempotently and opens again, as a restart does.
func TestOpenStartCloseOnEachEngine(t *testing.T) {
	t.Parallel()
	for name, data := range map[string]func(t *testing.T) config.Data{
		"postgres": func(t *testing.T) config.Data {
			return config.Data{Backend: config.DataPostgres, URL: config.NewSecret(storetest.URL(t)), MaxConns: 4}
		},
		"sqlite": func(t *testing.T) config.Data {
			return config.Data{Backend: config.DataSQLite, Path: filepath.Join(t.TempDir(), "db", "arto.db")}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := config.Storage{Data: data(t), Files: files(t)}
			for range 2 {
				b, err := backends.Open(t.Context(), s, nil)
				if err != nil {
					t.Fatalf("Open = %v", err)
				}
				if b.DB == nil || b.Jobs == nil || b.Search == nil || b.Blobs == nil {
					t.Fatalf("Open = %+v, want every backend", b)
				}
				if err := b.Start(t.Context()); err != nil {
					t.Fatalf("Start = %v", err)
				}
				if err := b.DB.Ping(t.Context()); err != nil {
					t.Fatalf("Ping = %v", err)
				}
				if err := b.Blobs.Put(t.Context(), "k", strings.NewReader("x"), 1, blob.Meta{}); err != nil {
					t.Fatalf("Put = %v", err)
				}
				if err := b.Close(context.Background()); err != nil {
					t.Fatalf("Close = %v", err)
				}
				if err := b.Close(context.Background()); err != nil {
					t.Fatalf("second Close = %v", err)
				}
				if err := b.DB.Ping(t.Context()); err == nil {
					t.Fatal("database still open after Close")
				}
			}
		})
	}
}

func TestCheckRejectsUnknownBackends(t *testing.T) {
	t.Parallel()
	ok := config.Storage{Data: config.Data{Backend: config.DataSQLite}, Files: config.Files{Backend: config.FilesFilesystem}}
	if err := backends.Check(ok); err != nil {
		t.Errorf("Check(sqlite, filesystem) = %v", err)
	}
	mem := ok
	mem.Files.Backend = config.FilesMemory
	if err := backends.Check(mem); err != nil {
		t.Errorf("Check(sqlite, memory) = %v", err)
	}
	data := ok
	data.Data.Backend = "mysql"
	if err := backends.Check(data); err == nil || !strings.Contains(err.Error(), `[storage.data] backend "mysql"`) {
		t.Errorf("Check(mysql) = %v", err)
	}
	fls := ok
	fls.Files.Backend = "gcs"
	if err := backends.Check(fls); err == nil || !strings.Contains(err.Error(), `[storage.files] backend "gcs"`) {
		t.Errorf("Check(gcs) = %v", err)
	}
}

// A files backend that fails to open fails Open, and the same database
// opens again afterwards.
func TestOpenFilesFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	notDir := filepath.Join(dir, "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := config.Storage{
		Data:  config.Data{Backend: config.DataSQLite, Path: filepath.Join(dir, "db", "arto.db")},
		Files: config.Files{Backend: config.FilesFilesystem, Path: notDir},
	}
	if _, err := backends.Open(t.Context(), s, nil); err == nil || !strings.Contains(err.Error(), "open files") {
		t.Fatalf("Open with a file as files dir = %v", err)
	}
	s.Files = files(t)
	b, err := backends.Open(t.Context(), s, nil)
	if err != nil {
		t.Fatalf("Open after a failed Open = %v", err)
	}
	if err := b.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}
