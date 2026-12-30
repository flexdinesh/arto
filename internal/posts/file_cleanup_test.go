package posts_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/blob/s3test"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/testkit"
)

func TestFileCleanupBackends(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"memory", "filesystem", "s3"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			env := testkit.NewSQLite(t, testkit.Options{Start: time.Now()})
			var blobs *blob.Store
			var err error
			switch backend {
			case "memory":
				blobs = env.Blobs
			case "filesystem":
				blobs, err = blob.OpenFilesystem(t.TempDir())
			case "s3":
				blobs, err = blob.OpenS3(ctx, s3test.Config(t))
			}
			if err != nil {
				t.Fatal(err)
			}
			if blobs != env.Blobs {
				t.Cleanup(func() { _ = blobs.Close() })
			}
			svc := posts.NewService(env.DB, env.Search, posts.Options{Blobs: blobs, Now: env.Clock.Now})
			u := env.Owner(t, "author", "Author")
			env.Persona(t, u.ID, "writer", "Writer")
			a := env.Actor(u.ID)
			keep := filePost(t, svc, a, posts.VisibilityPrivate, posts.StatusDraft, textFile("keep.txt", "original"))
			gone := filePost(t, svc, a, posts.VisibilityPrivate, posts.StatusDraft, textFile("gone.txt", "delete me"))
			keepKey, goneKey := oneFileKey(t, env, keep.ID, 1), oneFileKey(t, env, gone.ID, 1)
			if _, err := env.DB.Write.ExecContext(ctx, `DELETE FROM posts WHERE id = $1`, gone.ID); err != nil {
				t.Fatal(err)
			}
			// One deliberate failed digest check leaves a put but no new revision.
			bad := textFile("failure.txt", "bad")
			bad.SHA256 = strings.Repeat("0", 64)
			if _, err := svc.UpdateFile(ctx, posts.UpdateInput{Actor: a, ID: keep.ID, ExpectedVersion: 1}, &bad); err == nil {
				t.Fatal("attached bytes with the wrong digest")
			}

			const mediaKey = "media/11111111111111111111111111111111"
			const activeKey = "artifact-files/original/22222222222222222222222222222222"
			const previewKey = "artifact-files/preview/33333333333333333333333333333333"
			const orphanIndex = "artifact-files/index/44444444444444444444444444444444"
			for _, key := range []string{mediaKey, activeKey, previewKey, orphanIndex} {
				if err := blobs.Put(ctx, key, strings.NewReader("fixture"), 7, blob.Meta{}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := env.DB.Write.ExecContext(ctx, `INSERT INTO post_file_puts (storage_key, expires_at) VALUES ($1, $2)`,
				activeKey, env.DB.TimeArg(env.Clock.Now().Add(26*time.Hour))); err != nil {
				t.Fatal(err)
			}
			sweep := func(want int) {
				t.Helper()
				if n, err := svc.SweepFileOrphans(ctx); err != nil || n != want {
					t.Fatalf("sweep: %d, %v; want %d", n, err, want)
				}
			}
			sweep(0)
			env.Clock.Advance(25 * time.Hour)
			sweep(4) // deleted post, failed digest, unreferenced index and preview
			for _, key := range []string{goneKey, orphanIndex, previewKey} {
				if _, err := blobs.Stat(ctx, key); !errors.Is(err, blob.ErrNotFound) {
					t.Fatalf("deleted key still exists: %v", err)
				}
			}
			for _, key := range []string{keepKey, mediaKey, activeKey} {
				if _, err := blobs.Stat(ctx, key); err != nil {
					t.Fatalf("protected key removed: %v", err)
				}
			}
			env.Clock.Advance(2 * time.Hour)
			sweep(1)
			sweep(0)
			readFile(t, svc, a, keep.ID, 1, false, "original")
		})
	}
}

func TestFileCleanupRetainsSQLiteRecoveryBytes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	env := testkit.NewSQLite(t, testkit.Options{Start: time.Now()})
	u := env.Owner(t, "author", "Author")
	env.Persona(t, u.ID, "writer", "Writer")
	a := env.Actor(u.ID)
	blobs, err := blob.OpenFilesystem(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = blobs.Close() })
	svc := posts.NewService(env.DB, env.Search, posts.Options{Blobs: blobs, Now: env.Clock.Now})
	p := filePost(t, svc, a, posts.VisibilityPrivate, posts.StatusDraft, textFile("snapshot.txt", "before snapshot"))
	k1 := oneFileKey(t, env, p.ID, 1)
	replacement := textFile("snapshot-current.txt", "snapshot current")
	if _, err := svc.UpdateFile(ctx, posts.UpdateInput{Actor: a, ID: p.ID, ExpectedVersion: 1}, &replacement); err != nil {
		t.Fatal(err)
	}
	k2 := oneFileKey(t, env, p.ID, 2)
	dir := filepath.Join(filepath.Dir(env.SQLitePath), "backups")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(dir, "arto-schema14-fixture.db")
	if _, err := env.DB.Write.ExecContext(ctx, `VACUUM INTO $1`, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteFile(ctx, a, p.ID); err != nil {
		t.Fatal(err)
	}
	env.Clock.Advance(25 * time.Hour)
	if n, err := svc.SweepFileOrphans(ctx); err != nil || n != 0 {
		t.Fatalf("retained sweep: %d, %v", n, err)
	}
	restore := filepath.Join(t.TempDir(), "private", "restored.db")
	if err := os.Mkdir(filepath.Dir(restore), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(restore, data, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenSQLite(ctx, restore)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	restored := posts.NewService(db, posts.NewSQLiteIndex(db), posts.Options{Blobs: blobs})
	readFile(t, restored, a, p.ID, 1, true, "before snapshot")
	readFile(t, restored, a, p.ID, 2, false, "snapshot current")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(snapshot); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.SweepFileOrphans(ctx); err != nil || n != 2 {
		t.Fatalf("sweep after snapshot retirement: %d, %v", n, err)
	}
	for _, key := range []string{k1, k2} {
		if _, err := blobs.Stat(ctx, key); !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("deleted artifact copy still present: %v", err)
		}
	}
}
