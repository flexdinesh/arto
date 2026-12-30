package posts

import (
	"context"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/jobs"
)

// An unreferenced key younger than this could belong to an interrupted
// writer. The grace exceeds the absolute lifetime of any upload that
// could still attach the key.
const stagingGrace = 2 * uploadLifetime

type uploadSweepArgs struct{}

func (uploadSweepArgs) Kind() string { return "artifact_upload_sweep" }

func (s *Service) RegisterUploadCleanup() {
	if s.jobs == nil || s.blobs == nil {
		return
	}
	jobs.Register(s.jobs, jobs.WorkFunc[uploadSweepArgs](func(ctx context.Context, _ *jobs.Job[uploadSweepArgs]) error {
		_, err := s.SweepArtifactUploads(ctx)
		return err
	}), jobs.WorkerOptions{Timeout: 30 * time.Minute})
	s.jobs.Periodic(time.Hour, func() jobs.Args { return uploadSweepArgs{} }, jobs.PeriodicOptions{})
}

// SweepArtifactUploads reclaims temporary keys independently of permanent
// sources and upgrade snapshots. All operations are safe to repeat.
func (s *Service) SweepArtifactUploads(ctx context.Context) (int, error) {
	ctx = blob.PrivateContext(ctx)
	if s.blobs == nil {
		return 0, ErrFileStorage
	}
	now := s.clock()
	if _, err := s.db.Write.ExecContext(ctx, `DELETE FROM artifact_uploads WHERE expires_at <= $1`,
		s.db.TimeArg(now)); err != nil {
		return 0, fileIOError(ctx, err)
	}
	n := 0
	for entry, err := range s.blobs.List(ctx, stagingPrefix) {
		if err != nil {
			return n, fileIOError(ctx, err)
		}
		if !entry.ModTime.Before(now.Add(-stagingGrace)) || !artifactKey(entry.Key, stagingPrefix) {
			continue
		}
		var referenced bool
		if err := s.db.Read.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM artifact_upload_parts WHERE storage_key = $1)`, entry.Key).Scan(&referenced); err != nil {
			return n, fileIOError(ctx, err)
		}
		if referenced {
			continue
		}
		if err := s.blobs.Delete(ctx, entry.Key); err != nil {
			return n, fileIOError(ctx, err)
		}
		n++
	}
	return n, nil
}
