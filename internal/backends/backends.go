// Package backends turns the [storage] configuration into opened backends
// with one lifecycle (ADR 0029). It is the only place that selects an
// engine's implementations: the database with its job queue and search
// index, and the blob store.
package backends

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
)

// tracer names the startup span that parents the database's migration and
// checks while telemetry is on.
var tracer = otel.Tracer("github.com/flexdinesh/arto/internal/backends")

// FilesCheckTimeout bounds the startup check that an S3 bucket is reachable.
const FilesCheckTimeout = 15 * time.Second

// JobsStopTimeout is how long running jobs get to finish at Close before
// they are cancelled (and stay queued).
const JobsStopTimeout = 10 * time.Second

// Backends are the opened [storage] backends. Workers register on Jobs
// before Start; Close releases everything in order.
type Backends struct {
	DB     *store.DB
	Jobs   *jobs.Queue
	Search posts.SearchIndex
	Blobs  *blob.Store

	closeOnce sync.Once
	closeErr  error
}

// Check reports whether this build can run s, without opening anything.
func Check(s config.Storage) error {
	switch s.Data.Backend {
	case config.DataSQLite, config.DataPostgres:
	default:
		return fmt.Errorf("unknown [storage.data] backend %q", s.Data.Backend)
	}
	switch s.Files.Backend {
	case config.FilesFilesystem, config.FilesS3, config.FilesMemory:
	default:
		return fmt.Errorf("unknown [storage.files] backend %q", s.Files.Backend)
	}
	return nil
}

// Open opens [storage.data] (migrating it) with the engine's job queue and
// search index, then [storage.files] (internal/blob: filesystem, S3 or
// memory). An S3 bucket must answer a one-key listing within
// FilesCheckTimeout, so a wrong endpoint, bucket or key fails here. On failure it closes what it opened. The queue runs nothing until
// Start.
func Open(ctx context.Context, s config.Storage, logger *slog.Logger) (_ *Backends, err error) {
	if err := Check(s); err != nil {
		return nil, err
	}
	ctx, span := tracer.Start(ctx, "backends.open")
	defer func() {
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()
	b := &Backends{}
	if err := b.openData(ctx, s.Data, logger); err != nil {
		return nil, err
	}
	if err := b.openFiles(ctx, s.Files); err != nil {
		_ = b.DB.Close()
		return nil, err
	}
	return b, nil
}

func (b *Backends) openData(ctx context.Context, d config.Data, logger *slog.Logger) error {
	var err error
	switch d.Backend {
	case config.DataPostgres:
		if b.DB, err = store.Open(ctx, d.URL.Reveal(), store.Options{MaxConns: d.MaxConns}); err != nil {
			return err
		}
		b.Jobs, err = jobs.NewPostgres(b.DB, jobs.Options{Logger: logger})
		b.Search = posts.NewPostgresIndex(b.DB)
	case config.DataSQLite:
		if b.DB, err = store.OpenSQLite(ctx, d.Path); err != nil {
			return err
		}
		b.Jobs, err = jobs.NewSQLite(b.DB, jobs.Options{Logger: logger})
		b.Search = posts.NewSQLiteIndex(b.DB)
	}
	if err != nil {
		_ = b.DB.Close()
		return fmt.Errorf("jobs: %w", err)
	}
	return nil
}

func (b *Backends) openFiles(ctx context.Context, f config.Files) error {
	switch f.Backend {
	case config.FilesS3:
		s, err := blob.OpenS3(ctx, blob.S3Config{
			Endpoint: f.Endpoint, Region: f.Region, Bucket: f.Bucket, Prefix: f.Prefix,
			AccessKeyID: f.AccessKeyID.Reveal(), SecretAccessKey: f.SecretAccessKey.Reveal(),
		})
		if err != nil {
			return fmt.Errorf("open files: %w", err)
		}
		checkCtx, cancel := context.WithTimeout(ctx, FilesCheckTimeout)
		defer cancel()
		if err := s.Check(checkCtx); err != nil {
			_ = s.Close()
			return fmt.Errorf("[storage.files] not reachable: %w", err)
		}
		b.Blobs = s
	case config.FilesMemory:
		b.Blobs = blob.OpenMemory()
	default:
		s, err := blob.OpenFilesystem(f.Path)
		if err != nil {
			return fmt.Errorf("open files: %w", err)
		}
		b.Blobs = s
	}
	return nil
}

// Start runs the job queue's registered workers and periodic jobs.
func (b *Backends) Start(ctx context.Context) error {
	if err := b.Jobs.Start(ctx); err != nil {
		return fmt.Errorf("start jobs: %w", err)
	}
	return nil
}

// Close stops the job queue, letting running jobs finish within
// JobsStopTimeout (sooner if ctx ends; unfinished jobs stay queued), then
// closes the blob store and the database. Later calls return the first
// call's result.
func (b *Backends) Close(ctx context.Context) error {
	b.closeOnce.Do(func() {
		stopCtx, cancel := context.WithTimeout(ctx, JobsStopTimeout)
		defer cancel()
		err := b.Jobs.Stop(stopCtx)
		err = errors.Join(err, b.Blobs.Close())
		b.closeErr = errors.Join(err, b.DB.Close())
	})
	return b.closeErr
}
