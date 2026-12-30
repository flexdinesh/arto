package posts

import (
	"context"
	"encoding/hex"
	"strings"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/store"
)

const fileOrphanGrace = 24 * time.Hour

type fileSweepArgs struct{}

func (fileSweepArgs) Kind() string { return "artifact_file_sweep" }

// RegisterFileCleanup registers the hourly, idempotent cleanup worker.
// Register before the app starts the queue.
func (s *Service) RegisterFileCleanup() {
	if s.jobs == nil || s.blobs == nil {
		return
	}
	jobs.Register(s.jobs, jobs.WorkFunc[fileSweepArgs](func(ctx context.Context, _ *jobs.Job[fileSweepArgs]) error {
		_, err := s.SweepFileOrphans(ctx)
		return err
	}), jobs.WorkerOptions{Timeout: 30 * time.Minute})
	s.jobs.Periodic(time.Hour, func() jobs.Args { return fileSweepArgs{} }, jobs.PeriodicOptions{})
}

// SweepFileOrphans reclaims only this store's artifact namespaces, including
// abandoned puts and copies left by every post deletion path. A descriptor
// survives as long as its post does, covering all of its historical versions.
func (s *Service) SweepFileOrphans(ctx context.Context) (int, error) {
	ctx = blob.PrivateContext(ctx)
	if s.blobs == nil {
		return 0, ErrFileStorage
	}
	now := s.clock()
	err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM post_file_puts WHERE expires_at <= $1`, s.db.TimeArg(now))
		return err
	})
	if err != nil {
		return 0, fileIOError(ctx, err)
	}
	retain, err := s.db.HasUpgradeSnapshots()
	if err != nil || retain {
		return 0, fileIOError(ctx, err)
	}
	n := 0
	for _, prefix := range []string{fileOriginals, fileIndexes, filePreviews} {
		for entry, err := range s.blobs.List(ctx, prefix) {
			if err != nil {
				return n, fileIOError(ctx, err)
			}
			if !entry.ModTime.Before(now.Add(-fileOrphanGrace)) || !artifactKey(entry.Key, prefix) {
				continue
			}
			// One query observes the handoff from reservation to descriptor.
			// With neither row present, this key can never be attached later.
			var referenced bool
			err = s.db.Read.QueryRowContext(ctx, `SELECT
				EXISTS (SELECT 1 FROM post_file_puts WHERE storage_key = $1) OR
				EXISTS (SELECT 1 FROM post_file_sources WHERE storage_key = $1 OR index_key = $1 OR preview_key = $1) OR
				EXISTS (SELECT 1 FROM post_file_image_assets WHERE storage_key = $1)`,
				entry.Key).Scan(&referenced)
			if err != nil {
				return n, fileIOError(ctx, err)
			}
			if referenced {
				continue
			}
			retain, err := s.db.HasUpgradeSnapshots()
			if err != nil || retain {
				return n, fileIOError(ctx, err)
			}
			if err := s.blobs.Delete(ctx, entry.Key); err != nil {
				return n, fileIOError(ctx, err)
			}
			n++
		}
	}
	return n, nil
}

func artifactKey(key, prefix string) bool {
	suffix, ok := strings.CutPrefix(key, prefix)
	if !ok || len(suffix) != 32 || strings.ToLower(suffix) != suffix {
		return false
	}
	_, err := hex.DecodeString(suffix)
	return err == nil
}
