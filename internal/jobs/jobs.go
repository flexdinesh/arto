// Package jobs runs durable background jobs on River (riverqueue) behind a
// thin arto interface (ADR 0025). Jobs are enqueued inside a store.WriteTx,
// so a job exists only if the domain write that asked for it commits; workers
// and periodic jobs are registered by the composition root before Start.
//
// Postgres uses River's database/sql driver and SQLite its SQLite driver,
// both on the store's write pool: on SQLite that is the single write
// connection, so River never adds a second writer. River's schema is part of
// arto's own migration sequences; River's migrator never runs. This is the
// only package that imports River.
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver"
	"github.com/riverqueue/river/rivertype"
	"github.com/riverqueue/rivercontrib/otelriver"

	"github.com/flexdinesh/arto/internal/store"
)

// Args are a job's arguments, stored as JSON (exported fields, encoding/json
// rules). Kind names the job type and its queue: lowercase letters and digits
// in words separated by underscores, e.g. "push_deliver".
type Args interface {
	Kind() string
}

// Job is one run of a job.
type Job[T Args] struct {
	ID int64
	// Attempt counts runs that ended in an error, starting at 1. RetryIn
	// does not count as one.
	Attempt int
	// Retries is how many earlier runs returned RetryIn.
	Retries   int
	CreatedAt time.Time
	Args      T
}

// Worker runs jobs of one kind. Returning nil completes the job; RetryIn
// schedules it again; Cancel ends it for good; any other error retries it
// with the worker's backoff until the job's attempts run out. Work must
// return promptly when ctx ends (shutdown).
type Worker[T Args] interface {
	Work(ctx context.Context, job *Job[T]) error
}

// WorkFunc adapts a function to Worker.
type WorkFunc[T Args] func(ctx context.Context, job *Job[T]) error

// Work calls f.
func (f WorkFunc[T]) Work(ctx context.Context, job *Job[T]) error { return f(ctx, job) }

// WorkerOptions tunes a registered worker. The zero value is valid.
type WorkerOptions struct {
	// Concurrency bounds this kind's jobs running at once in this process;
	// default 1.
	Concurrency int
	// Timeout bounds one run (default one minute; -1 for none).
	Timeout time.Duration
	// Backoff is the delay before retrying after the given failed attempt
	// (1 for the first). Nil uses River's default (attempt^4 seconds, with
	// jitter).
	Backoff func(attempt int) time.Duration
}

// PeriodicOptions tunes a periodic job.
type PeriodicOptions struct {
	// RunOnStart also enqueues the job when the queue starts (on the leader).
	RunOnStart bool
}

// EnqueueOptions tunes one enqueue. Nil uses the defaults.
type EnqueueOptions struct {
	// Delay postpones the first run.
	Delay time.Duration
	// MaxAttempts overrides Options.MaxAttempts for this job.
	MaxAttempts int
}

// Options configures a Queue. The zero value is valid.
type Options struct {
	// Logger receives River's warnings and errors; default discards.
	Logger *slog.Logger
	// PollInterval is how often each kind's queue looks for due jobs;
	// default one second.
	PollInterval time.Duration
	// MaxAttempts is how many runs ending in an error a job gets before it
	// is discarded; default 25.
	MaxAttempts int
}

const (
	defaultPollInterval = time.Second
	defaultMaxAttempts  = 25
	// hardStopWait bounds waiting for cancelled jobs to return once Stop's
	// context ends.
	hardStopWait = 5 * time.Second
)

// kindPattern is River's queue name rule, so each kind is its own queue.
var kindPattern = regexp.MustCompile(`^[a-z0-9]+(?:_[a-z0-9]+)*$`)

func validKind(kind string) error {
	if len(kind) > 64 || !kindPattern.MatchString(kind) {
		return fmt.Errorf("jobs: kind %q must be lowercase letters and digits in words separated by underscores, at most 64 characters", kind)
	}
	return nil
}

// Queue enqueues jobs and, once started, runs the registered workers and
// periodic jobs. It is safe for concurrent use.
type Queue struct {
	driver riverdriver.Driver[*sql.Tx]
	opts   Options
	logger *slog.Logger
	// middleware traces and measures inserts and runs through the global
	// OpenTelemetry providers (no-ops unless internal/telemetry installed
	// them). An enqueue carries the caller's trace context in the job's
	// metadata; the run links back to it.
	middleware []rivertype.Middleware
	// insert enqueues; it never starts, so it works before Start and after
	// Stop. River leaves its unknown-kind check off: workers register later.
	insert *river.Client[*sql.Tx]

	mu       sync.Mutex
	workers  *river.Workers
	queues   map[string]river.QueueConfig
	periodic []*river.PeriodicJob
	started  bool
	client   *river.Client[*sql.Tx]
}

func newQueue(driver riverdriver.Driver[*sql.Tx], opts Options) (*Queue, error) {
	if opts.PollInterval <= 0 {
		opts.PollInterval = defaultPollInterval
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = defaultMaxAttempts
	}
	logger := slog.New(slog.DiscardHandler)
	if opts.Logger != nil {
		logger = slog.New(warnOnly{opts.Logger.Handler()})
	}
	middleware := []rivertype.Middleware{otelriver.NewMiddleware(&otelriver.MiddlewareConfig{
		EnableTracePropagation: true, EnableWorkSpanJobKindSuffix: true,
	})}
	insert, err := river.NewClient(driver, &river.Config{
		Logger: logger, PollOnly: true, MaxAttempts: opts.MaxAttempts, Middleware: middleware,
	})
	if err != nil {
		return nil, fmt.Errorf("jobs: new client: %w", err)
	}
	return &Queue{
		driver: driver, opts: opts, logger: logger, insert: insert, middleware: middleware,
		workers: river.NewWorkers(), queues: map[string]river.QueueConfig{},
	}, nil
}

// Register adds w as the worker for kind T's jobs. It panics after Start, for
// an invalid kind or for a kind registered twice: those are wiring bugs.
func Register[T Args](q *Queue, w Worker[T], opts WorkerOptions) {
	var zero T
	kind := zero.Kind()
	if err := validKind(kind); err != nil {
		panic(err)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		panic("jobs: Register called after Start")
	}
	if _, ok := q.queues[kind]; ok {
		panic(fmt.Sprintf("jobs: kind %q registered twice", kind))
	}
	if err := river.AddWorkerSafely(q.workers, &riverWorker[T]{w: w, opts: opts}); err != nil {
		panic(fmt.Sprintf("jobs: register %q: %v", kind, err))
	}
	q.queues[kind] = river.QueueConfig{MaxWorkers: max(1, opts.Concurrency)}
}

// Periodic enqueues args() every interval while the queue runs. With several
// processes on one database only the elected leader enqueues. Its kind needs
// a registered worker. It panics after Start.
func (q *Queue) Periodic(every time.Duration, args func() Args, opts PeriodicOptions) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		panic("jobs: Periodic called after Start")
	}
	q.periodic = append(q.periodic, river.NewPeriodicJob(river.PeriodicInterval(every),
		func() (river.JobArgs, *river.InsertOpts) {
			a := args()
			return a, &river.InsertOpts{Queue: a.Kind()}
		}, &river.PeriodicJobOpts{RunOnStart: opts.RunOnStart}))
}

// EnqueueTx adds a job in tx: it becomes visible to workers when tx commits
// and disappears if tx rolls back (including a discarded serialization
// retry). It works before Start.
func (q *Queue) EnqueueTx(ctx context.Context, tx *store.WriteTx, args Args, opts *EnqueueOptions) error {
	kind := args.Kind()
	if err := validKind(kind); err != nil {
		return err
	}
	io := &river.InsertOpts{Queue: kind}
	if opts != nil {
		if opts.Delay > 0 {
			io.ScheduledAt = time.Now().Add(opts.Delay)
		}
		io.MaxAttempts = opts.MaxAttempts
	}
	if _, err := q.insert.InsertTx(ctx, store.SQLTx(tx), args, io); err != nil {
		return fmt.Errorf("jobs: enqueue %s: %w", kind, err)
	}
	return nil
}

// Start runs the registered workers and periodic jobs until Stop. With
// nothing registered it does nothing. Registration ends at Start.
func (q *Queue) Start(ctx context.Context) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		return errors.New("jobs: queue already started")
	}
	q.started = true
	if len(q.queues) == 0 && len(q.periodic) == 0 {
		return nil
	}
	client, err := river.NewClient(q.driver, &river.Config{
		Logger:            q.logger,
		PollOnly:          true,
		FetchPollInterval: q.opts.PollInterval,
		FetchCooldown:     min(q.opts.PollInterval, river.FetchCooldownDefault),
		MaxAttempts:       q.opts.MaxAttempts,
		Queues:            q.queues,
		Workers:           q.workers,
		PeriodicJobs:      q.periodic,
		Middleware:        q.middleware,
	})
	if err != nil {
		return fmt.Errorf("jobs: new client: %w", err)
	}
	// The client lives until Stop, not until the caller's context ends.
	if err := client.Start(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("jobs: start: %w", err)
	}
	q.client = client
	return nil
}

// Stop stops fetching jobs and waits for running ones to finish. When ctx
// ends first, it cancels their contexts and waits a few seconds more for
// them to return; a job cut short stays queued. Stop the queue before
// closing the database.
func (q *Queue) Stop(ctx context.Context) error {
	q.mu.Lock()
	c := q.client
	q.client = nil
	q.mu.Unlock()
	if c == nil {
		return nil
	}
	if err := c.Stop(ctx); err == nil {
		return nil
	}
	hard, cancel := context.WithTimeout(context.WithoutCancel(ctx), hardStopWait)
	defer cancel()
	if err := c.StopAndCancel(hard); err != nil {
		return fmt.Errorf("jobs: stop: %w", err)
	}
	return nil
}

// RetryIn returned from Work runs the job again after d (at once when d is
// not positive) without counting an attempt; the job's Retries grows by one.
func RetryIn(d time.Duration) error { return river.JobSnooze(max(d, 0)) }

// Cancel returned from Work ends the job without running it again; err says
// why.
func Cancel(err error) error { return river.JobCancel(err) }

// RetryDelay reports whether err (from Work) is RetryIn, and its delay.
func RetryDelay(err error) (time.Duration, bool) {
	var snooze *river.JobSnoozeError
	if errors.As(err, &snooze) {
		return snooze.Duration, true
	}
	return 0, false
}

// IsCancel reports whether err (from Work) is Cancel.
func IsCancel(err error) bool {
	var cancel *river.JobCancelError
	return errors.As(err, &cancel)
}

// riverWorker adapts a Worker to River.
type riverWorker[T Args] struct {
	river.WorkerDefaults[T]
	w    Worker[T]
	opts WorkerOptions
}

func (r *riverWorker[T]) Work(ctx context.Context, j *river.Job[T]) error {
	return r.w.Work(ctx, &Job[T]{
		ID: j.ID, Attempt: j.Attempt, Retries: snoozes(j.Metadata), CreatedAt: j.CreatedAt, Args: j.Args,
	})
}

func (r *riverWorker[T]) NextRetry(j *river.Job[T]) time.Time {
	if r.opts.Backoff == nil {
		return time.Time{} // River's default policy
	}
	return time.Now().Add(r.opts.Backoff(j.Attempt))
}

func (r *riverWorker[T]) Timeout(*river.Job[T]) time.Duration { return r.opts.Timeout }

// snoozes reads River's count of snoozes (RetryIn) from job metadata.
func snoozes(metadata []byte) int {
	var m struct {
		Snoozes int `json:"snoozes"`
	}
	if len(metadata) == 0 || json.Unmarshal(metadata, &m) != nil {
		return 0
	}
	return m.Snoozes
}

// warnOnly passes River's warnings and errors; its info logs are routine.
type warnOnly struct{ slog.Handler }

func (h warnOnly) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= slog.LevelWarn && h.Handler.Enabled(ctx, l)
}

func (h warnOnly) WithAttrs(a []slog.Attr) slog.Handler { return warnOnly{h.Handler.WithAttrs(a)} }

func (h warnOnly) WithGroup(name string) slog.Handler { return warnOnly{h.Handler.WithGroup(name)} }
