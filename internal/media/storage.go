package media

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/store"
)

const (
	// sweepEvery is how often the orphan sweep runs.
	sweepEvery = time.Hour
	// sweepTimeout bounds one sweep run.
	sweepTimeout = 30 * time.Minute
)

// BlobDeleteArgs deletes one stored copy whose row is gone or never used it.
type BlobDeleteArgs struct {
	Key string `json:"key"`
}

// Kind names blob delete jobs.
func (BlobDeleteArgs) Kind() string { return "media_blob_delete" }

// BlobSweepArgs runs one orphan sweep.
type BlobSweepArgs struct{}

// Kind names orphan sweep jobs.
func (BlobSweepArgs) Kind() string { return "media_blob_sweep" }

func (s *Service) enqueueDelete(ctx context.Context, tx *store.WriteTx, key string) error {
	if err := s.jobs.EnqueueTx(ctx, tx, BlobDeleteArgs{Key: key}, nil); err != nil {
		return fmt.Errorf("media: queue blob delete: %w", err)
	}
	return nil
}

// RegisterCleanup adds the blob delete worker and the hourly orphan sweep to
// the service's queue. Call it before the queue starts.
func (s *Service) RegisterCleanup() {
	jobs.Register(s.jobs, jobs.WorkFunc[BlobDeleteArgs](func(ctx context.Context, job *jobs.Job[BlobDeleteArgs]) error {
		return s.deleteBlob(ctx, job.Args.Key)
	}), jobs.WorkerOptions{Concurrency: 2})
	jobs.Register(s.jobs, jobs.WorkFunc[BlobSweepArgs](func(ctx context.Context, _ *jobs.Job[BlobSweepArgs]) error {
		_, err := s.SweepOrphans(ctx)
		return err
	}), jobs.WorkerOptions{Timeout: sweepTimeout})
	s.jobs.Periodic(sweepEvery, func() jobs.Args { return BlobSweepArgs{} }, jobs.PeriodicOptions{})
}

func (s *Service) retaining() (bool, error) {
	if s.retain == nil {
		return false, nil
	}
	retain, err := s.retain()
	if err != nil {
		return false, fmt.Errorf("media: check blob retention: %w", err)
	}
	return retain, nil
}

func (s *Service) referenced(ctx context.Context, key string) (bool, error) {
	var ok bool
	if err := s.db.Read.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM images WHERE storage_key = $1)`, key).Scan(&ok); err != nil {
		return false, fmt.Errorf("media: check blob reference: %w", err)
	}
	return ok, nil
}

var errStillReferenced = errors.New("media: blob still referenced; not deleted")

// deleteBlob deletes the blob under key unless blobs are retained (then the
// sweep removes it later) or a row references it (never expected: keys are
// not reused).
func (s *Service) deleteBlob(ctx context.Context, key string) error {
	if retain, err := s.retaining(); err != nil || retain {
		return err
	}
	ref, err := s.referenced(ctx, key)
	if err != nil {
		return err
	}
	if ref {
		return jobs.Cancel(fmt.Errorf("%w: %s", errStillReferenced, key))
	}
	if err := s.blobs.Delete(ctx, key); err != nil {
		return fmt.Errorf("media: delete blob: %w", err)
	}
	return nil
}

// SweepOrphans deletes image blobs that no row references and that were
// stored more than the grace period ago, and returns how many it deleted.
// While blobs are retained it deletes nothing.
func (s *Service) SweepOrphans(ctx context.Context) (int, error) {
	if retain, err := s.retaining(); err != nil || retain {
		return 0, err
	}
	cutoff := s.now().Add(-s.grace)
	var old []string
	for e, err := range s.blobs.List(ctx, KeyPrefix) {
		if err != nil {
			return 0, fmt.Errorf("media: list blobs: %w", err)
		}
		if e.ModTime.Before(cutoff) {
			old = append(old, e.Key)
		}
	}
	n := 0
	for _, key := range old {
		ref, err := s.referenced(ctx, key)
		if err != nil {
			return n, err
		}
		if ref {
			continue
		}
		if err := s.blobs.Delete(ctx, key); err != nil {
			return n, fmt.Errorf("media: delete orphan blob: %w", err)
		}
		n++
	}
	return n, nil
}
