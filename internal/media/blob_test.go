package media_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/media"
	"github.com/flexdinesh/arto/internal/testkit"
)

// storedKey returns the row's storage key.
func (f fixture) storedKey(t *testing.T, id string) string {
	t.Helper()
	var key string
	if err := f.db.Read.QueryRowContext(context.Background(),
		`SELECT storage_key FROM images WHERE id = $1`, id).Scan(&key); err != nil {
		t.Fatalf("stored key of %s: %v", id, err)
	}
	return key
}

// blobKeys lists every stored image blob.
func (f fixture) blobKeys(t *testing.T) []string {
	t.Helper()
	var keys []string
	for e, err := range f.env.Blobs.List(context.Background(), media.KeyPrefix) {
		if err != nil {
			t.Fatalf("list blobs: %v", err)
		}
		keys = append(keys, e.Key)
	}
	slices.Sort(keys)
	return keys
}

// startCleanup runs the blob delete worker and sweep on the env's queue.
func (f fixture) startCleanup(t *testing.T) {
	t.Helper()
	f.svc.RegisterCleanup()
	if err := f.env.Jobs.Start(context.Background()); err != nil {
		t.Fatalf("start jobs: %v", err)
	}
}

// eventually waits up to 20s for cond.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// pastGrace moves the fake clock past the sweep's grace period relative to
// the real file times blobs get.
func (f fixture) pastGrace() {
	f.clock.Advance(time.Since(f.clock.Now()) + media.DefaultOrphanGrace + time.Hour)
}

func testStoresBlob(t *testing.T, f fixture) {
	ctx := context.Background()
	data := encode(t, "png", 2, 2)
	img, _ := f.upload(t, f.alice, data, "an image")
	key := f.storedKey(t, img.ID)
	if len(key) != len(media.KeyPrefix)+32 || key[:len(media.KeyPrefix)] != media.KeyPrefix {
		t.Fatalf("row key = %q; want a fresh random key", key)
	}
	info, err := f.env.Blobs.Stat(ctx, key)
	if err != nil || info.Size != int64(len(data)) || info.ContentType != "image/png" {
		t.Fatalf("blob = %+v, %v", info, err)
	}
	// Identical bytes, by anyone, share the stored copy: no second Put.
	f.upload(t, f.bob, data, "bob's alt")
	f.upload(t, f.alice, data, "again")
	if keys := f.blobKeys(t); len(keys) != 1 || keys[0] != key {
		t.Fatalf("blobs = %v, want only %s", keys, key)
	}
}

func testDeleteReuploadNewKey(t *testing.T, f fixture) {
	ctx := context.Background()
	f.startCleanup(t)
	data := encode(t, "png", 3, 3)
	img, _ := f.upload(t, f.alice, data, "an image")
	first := f.storedKey(t, img.ID)
	if err := f.svc.Delete(ctx, f.alice, img.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the deleted image's blob to go", func() bool {
		_, err := f.env.Blobs.Stat(ctx, first)
		return errors.Is(err, blob.ErrNotFound)
	})

	again, already := f.upload(t, f.alice, data, "an image")
	if already || again.ID != img.ID {
		t.Fatalf("re-upload = %+v already=%v", again, already)
	}
	second := f.storedKey(t, again.ID)
	if second == first {
		t.Fatalf("re-upload reused storage key %s", first)
	}
	// A second delete/re-upload round while the first delete job's key is
	// long gone: the new copy survives every queued job.
	img2, _ := f.upload(t, f.bob, encode(t, "png", 4, 4), "other")
	if err := f.svc.Delete(ctx, f.bob, img2.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the other image's blob to go", func() bool { return len(f.blobKeys(t)) == 1 })
	if _, raw, err := f.open(t, f.alice, again.ID); err != nil || !bytes.Equal(raw, data) {
		t.Fatalf("re-uploaded image = %v, %d bytes", err, len(raw))
	}
	if keys := f.blobKeys(t); len(keys) != 1 || keys[0] != second {
		t.Fatalf("blobs = %v, want only %s", keys, second)
	}
}

func testCrashLeavesSweptOrphan(t *testing.T, f fixture) {
	ctx := context.Background()
	kept, _ := f.upload(t, f.alice, encode(t, "png", 1, 2), "kept")
	keptKey := f.storedKey(t, kept.ID)
	// Bytes put under a fresh key with no row naming them: the state a
	// crash between Upload's Put and its commit leaves.
	lost := encode(t, "png", 5, 5)
	if err := f.env.Blobs.Put(ctx, media.KeyPrefix+"0123456789abcdef0123456789abcdef", bytes.NewReader(lost),
		int64(len(lost)), blob.Meta{ContentType: "image/png"}); err != nil {
		t.Fatalf("put orphan: %v", err)
	}
	keys := f.blobKeys(t)
	if len(keys) != 2 {
		t.Fatalf("blobs = %v, want the kept one and an orphan", keys)
	}
	if n, err := f.svc.SweepOrphans(ctx); err != nil || n != 0 {
		t.Fatalf("sweep within grace = %d, %v; want nothing (an upload may still commit)", n, err)
	}
	f.pastGrace()
	if n, err := f.svc.SweepOrphans(ctx); err != nil || n != 1 {
		t.Fatalf("sweep past grace = %d, %v; want the orphan", n, err)
	}
	if keys := f.blobKeys(t); len(keys) != 1 || keys[0] != keptKey {
		t.Fatalf("blobs after sweep = %v, want only the referenced %s", keys, keptKey)
	}
	if _, raw, err := f.open(t, f.alice, kept.ID); err != nil || len(raw) == 0 {
		t.Fatalf("kept image = %v", err)
	}
}

func testConcurrentUploadsOneBlob(t *testing.T, f fixture) {
	ctx := context.Background()
	data := encode(t, "png", 6, 6)
	const uploads = 8
	var wg sync.WaitGroup
	errs := make(chan error, uploads)
	for i := range uploads {
		owner := f.alice
		if i%2 == 1 {
			owner = f.bob
		}
		wg.Go(func() {
			_, _, err := f.svc.Upload(ctx, owner, media.UploadInput{Data: data, Alt: "same bytes"})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent upload: %v", err)
		}
	}
	if n := f.count(t, "image_owners"); n != 2 {
		t.Fatalf("owners = %d, want 2", n)
	}
	img, _ := f.upload(t, f.alice, data, "again")
	key := f.storedKey(t, img.ID)
	// Copies that lost the insert race were queued for deletion.
	f.startCleanup(t)
	eventually(t, "unused copies to go", func() bool { return len(f.blobKeys(t)) == 1 })
	if keys := f.blobKeys(t); keys[0] != key {
		t.Fatalf("kept blob %s, row names %s", keys[0], key)
	}
	for _, owner := range []media.Owner{f.alice, f.bob} {
		if _, raw, err := f.open(t, owner, img.ID); err != nil || !bytes.Equal(raw, data) {
			t.Fatalf("open as %v = %v", owner, err)
		}
	}
}

// While a SQLite upgrade snapshot exists, a restore could bring back rows
// naming deleted blobs: deletes and the sweep keep every blob until the
// snapshot is removed, then the sweep reclaims them.
func TestBlobsRetainedWhileSnapshotsExist(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := testkit.NewSQLite(t, testkit.Options{})
	f := newFixture(t, env)
	backups := filepath.Join(filepath.Dir(env.SQLitePath), "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(backups, "arto-schema4-20261209T000000Z-1.db")
	if err := os.WriteFile(snapshot, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.startCleanup(t)
	img, _ := f.upload(t, f.alice, encode(t, "png", 2, 3), "an image")
	key := f.storedKey(t, img.ID)
	if err := f.svc.Delete(ctx, f.alice, img.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the delete job to finish", func() bool {
		var pending int
		if err := f.db.Read.QueryRowContext(ctx, `SELECT count(*) FROM river_job
			WHERE kind = 'media_blob_delete' AND state <> 'completed'`).Scan(&pending); err != nil {
			t.Fatal(err)
		}
		return pending == 0
	})
	if _, err := f.env.Blobs.Stat(ctx, key); err != nil {
		t.Fatalf("blob deleted while a snapshot exists: %v", err)
	}
	f.pastGrace()
	if n, err := f.svc.SweepOrphans(ctx); err != nil || n != 0 {
		t.Fatalf("sweep with a snapshot = %d, %v; want nothing", n, err)
	}
	if err := os.Remove(snapshot); err != nil {
		t.Fatal(err)
	}
	if n, err := f.svc.SweepOrphans(ctx); err != nil || n != 1 {
		t.Fatalf("sweep after the snapshot is removed = %d, %v; want the retained blob", n, err)
	}
	if _, err := f.env.Blobs.Stat(ctx, key); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("retained blob after sweep: %v", err)
	}
}
