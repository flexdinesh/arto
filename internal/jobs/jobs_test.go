package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/store/storetest"
)

// engine opens a fresh database and a queue on it.
type engine struct {
	name     string
	open     func(t *testing.T) *store.DB
	newQueue func(db *store.DB, opts jobs.Options) (*jobs.Queue, error)
}

var engines = []engine{
	{"postgres", func(t *testing.T) *store.DB { return storetest.Open(t) }, jobs.NewPostgres},
	{"sqlite", func(t *testing.T) *store.DB {
		db, _ := storetest.OpenSQLite(t)
		return db
	}, jobs.NewSQLite},
}

// suite is one engine's database and a way to make queues on it.
type suite struct {
	db  *store.DB
	eng engine
}

// queue returns a fast-polling queue, stopped when t ends.
func (s *suite) queue(t *testing.T) *jobs.Queue {
	t.Helper()
	q, err := s.eng.newQueue(s.db, jobs.Options{PollInterval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := q.Stop(ctx); err != nil {
			t.Errorf("Stop: %v", err)
		}
	})
	return q
}

func start(t *testing.T, q *jobs.Queue) {
	t.Helper()
	if err := q.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// eachEngine runs the contract on Postgres and SQLite.
func eachEngine(t *testing.T, fn func(t *testing.T, s *suite)) {
	t.Helper()
	for _, e := range engines {
		t.Run(e.name, func(t *testing.T) {
			t.Parallel()
			fn(t, &suite{db: e.open(t), eng: e})
		})
	}
}

func enqueue(t *testing.T, db *store.DB, q *jobs.Queue, args ...jobs.Args) {
	t.Helper()
	err := db.Tx(context.Background(), func(tx *store.WriteTx) error {
		for _, a := range args {
			if err := q.EnqueueTx(context.Background(), tx, a, nil); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// eventually fails t unless cond holds within timeout.
func eventually(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// states counts kind's jobs by River state.
func states(t *testing.T, db *store.DB, kind string) map[string]int {
	t.Helper()
	rows, err := db.Read.QueryContext(context.Background(),
		`SELECT state, count(*) FROM river_job WHERE kind = $1 GROUP BY state`, kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			t.Fatal(err)
		}
		out[s] = n
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// recorder collects the jobs a worker ran.
type recorder[T jobs.Args] struct {
	mu   sync.Mutex
	jobs []jobs.Job[T]
	at   []time.Time
}

func (r *recorder[T]) add(j *jobs.Job[T]) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.jobs = append(r.jobs, *j)
	r.at = append(r.at, time.Now())
}

func (r *recorder[T]) runs() []jobs.Job[T] {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.jobs)
}

func (r *recorder[T]) times() []time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.at)
}

type noteArgs struct{ Name string }

func (noteArgs) Kind() string { return "test_note" }

func noteWorker(r *recorder[noteArgs]) jobs.Worker[noteArgs] {
	return jobs.WorkFunc[noteArgs](func(_ context.Context, j *jobs.Job[noteArgs]) error {
		r.add(j)
		return nil
	})
}

func names(js []jobs.Job[noteArgs]) []string {
	out := make([]string, 0, len(js))
	for _, j := range js {
		out = append(out, j.Args.Name)
	}
	slices.Sort(out)
	return out
}

// A job exists only once its transaction commits; a rollback drops it.
func TestEnqueueTxRunsOnlyAfterCommit(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, s *suite) {
		ctx := context.Background()
		q := s.queue(t)
		var r recorder[noteArgs]
		jobs.Register(q, noteWorker(&r), jobs.WorkerOptions{})
		start(t, q)

		err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
			if err := q.EnqueueTx(ctx, tx, noteArgs{"committed"}, nil); err != nil {
				return err
			}
			// Several polls pass while the transaction is open.
			time.Sleep(150 * time.Millisecond)
			if n := len(r.runs()); n != 0 {
				return fmt.Errorf("job ran %d times before commit", n)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "committed job", func() bool { return len(r.runs()) == 1 })

		errRollback := errors.New("rollback")
		err = s.db.Tx(ctx, func(tx *store.WriteTx) error {
			if err := q.EnqueueTx(ctx, tx, noteArgs{"rolled back"}, nil); err != nil {
				return err
			}
			return errRollback
		})
		if !errors.Is(err, errRollback) {
			t.Fatalf("Tx = %v, want rollback", err)
		}
		enqueue(t, s.db, q, noteArgs{"after"})
		// River records completions asynchronously.
		eventually(t, 10*time.Second, "both completions", func() bool { return states(t, s.db, "test_note")["completed"] == 2 })
		if got := names(r.runs()); !slices.Equal(got, []string{"after", "committed"}) {
			t.Fatalf("ran %v, want [after committed]", got)
		}
		if got := states(t, s.db, "test_note"); len(got) != 1 {
			t.Fatalf("job states %v, want 2 completed and nothing else", got)
		}
	})
}

// Jobs enqueued before Start wait for it; nothing runs without a worker.
func TestEnqueueBeforeStart(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, s *suite) {
		q := s.queue(t)
		var r recorder[noteArgs]
		jobs.Register(q, noteWorker(&r), jobs.WorkerOptions{})
		enqueue(t, s.db, q, noteArgs{"early"})
		time.Sleep(100 * time.Millisecond)
		if n := len(r.runs()); n != 0 {
			t.Fatalf("ran %d jobs before Start", n)
		}
		start(t, q)
		eventually(t, 10*time.Second, "early job", func() bool { return len(r.runs()) == 1 })
	})
}

// A serialization failure discards an attempt's enqueue with the rest of
// it: each transaction leaves exactly one job.
func TestEnqueueTxInDiscardedPostgresAttempt(t *testing.T) {
	t.Parallel()
	s := &suite{db: storetest.Open(t), eng: engines[0]}
	ctx := context.Background()
	if _, err := s.db.Write.ExecContext(ctx, `CREATE TABLE scratch (name text PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	q := s.queue(t)
	var (
		bothRead sync.WaitGroup
		wg       sync.WaitGroup
		calls    atomic.Int32
		errs     [2]error
	)
	bothRead.Add(2)
	for i := range 2 {
		wg.Go(func() {
			attempt := 0
			errs[i] = s.db.Tx(ctx, func(tx *store.WriteTx) error {
				calls.Add(1)
				attempt++
				if err := q.EnqueueTx(ctx, tx, noteArgs{fmt.Sprintf("tx%d-attempt%d", i, attempt)}, nil); err != nil {
					return err
				}
				var n int
				if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM scratch`).Scan(&n); err != nil {
					return err
				}
				if attempt == 1 {
					bothRead.Done()
					bothRead.Wait()
				}
				_, err := tx.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ($1)`,
					fmt.Sprintf("row-%d-%s", i, strings.Repeat("x", n)))
				return err
			})
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("tx %d: %v", i, err)
		}
	}
	if calls.Load() < 3 {
		t.Fatalf("fn ran %d times, want a serialization retry", calls.Load())
	}
	if got := states(t, s.db, "test_note"); got["available"] != 2 || len(got) != 1 {
		t.Fatalf("job states %v, want 2 available (one per committed transaction)", got)
	}
}

type flakyArgs struct{}

func (flakyArgs) Kind() string { return "test_flaky" }

// A failing job retries after the worker's backoff, counting attempts.
func TestRetriesWithBackoff(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, s *suite) {
		q := s.queue(t)
		var r recorder[flakyArgs]
		backoff := func(attempt int) time.Duration { return time.Duration(attempt) * 200 * time.Millisecond }
		jobs.Register(q, jobs.WorkFunc[flakyArgs](func(_ context.Context, j *jobs.Job[flakyArgs]) error {
			r.add(j)
			if j.Attempt < 3 {
				return errors.New("transient")
			}
			return nil
		}), jobs.WorkerOptions{Backoff: backoff})
		start(t, q)
		enqueue(t, s.db, q, flakyArgs{})
		eventually(t, 15*time.Second, "third attempt", func() bool { return len(r.runs()) == 3 })
		eventually(t, 5*time.Second, "completion", func() bool { return states(t, s.db, "test_flaky")["completed"] == 1 })
		runs, at := r.runs(), r.times()
		for i, j := range runs {
			if j.Attempt != i+1 {
				t.Fatalf("run %d had attempt %d", i, j.Attempt)
			}
		}
		for i := 1; i < len(at); i++ {
			if gap := at[i].Sub(at[i-1]); gap < backoff(i) {
				t.Fatalf("retry %d after %v, want at least %v", i, gap, backoff(i))
			}
		}
	})
}

type snoozeArgs struct{}

func (snoozeArgs) Kind() string { return "test_snooze" }

type cancelArgs struct{}

func (cancelArgs) Kind() string { return "test_cancel" }

// RetryIn reschedules without spending an attempt; Cancel ends the job.
func TestRetryInAndCancel(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, s *suite) {
		q := s.queue(t)
		var snoozed recorder[snoozeArgs]
		var cancelled recorder[cancelArgs]
		const delay = 150 * time.Millisecond
		jobs.Register(q, jobs.WorkFunc[snoozeArgs](func(_ context.Context, j *jobs.Job[snoozeArgs]) error {
			snoozed.add(j)
			if j.Retries < 2 {
				return jobs.RetryIn(delay)
			}
			return nil
		}), jobs.WorkerOptions{})
		jobs.Register(q, jobs.WorkFunc[cancelArgs](func(_ context.Context, j *jobs.Job[cancelArgs]) error {
			cancelled.add(j)
			return jobs.Cancel(errors.New("never deliverable"))
		}), jobs.WorkerOptions{})
		start(t, q)
		enqueue(t, s.db, q, snoozeArgs{}, cancelArgs{})
		eventually(t, 15*time.Second, "snoozed job to complete", func() bool { return states(t, s.db, "test_snooze")["completed"] == 1 })
		eventually(t, 5*time.Second, "cancelled job", func() bool { return states(t, s.db, "test_cancel")["cancelled"] == 1 })
		runs, at := snoozed.runs(), snoozed.times()
		if len(runs) != 3 {
			t.Fatalf("snoozed job ran %d times, want 3", len(runs))
		}
		for i, j := range runs {
			if j.Retries != i || j.Attempt != 1 {
				t.Fatalf("run %d: retries %d attempt %d, want retries %d attempt 1", i, j.Retries, j.Attempt, i)
			}
			if i > 0 && at[i].Sub(at[i-1]) < delay {
				t.Fatalf("run %d came %v after the last, want at least %v", i, at[i].Sub(at[i-1]), delay)
			}
		}
		time.Sleep(200 * time.Millisecond)
		if n := len(cancelled.runs()); n != 1 {
			t.Fatalf("cancelled job ran %d times, want 1", n)
		}
	})
}

type tickArgs struct{}

func (tickArgs) Kind() string { return "test_tick" }

// A periodic job runs on start and then every interval.
func TestPeriodicJobs(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, s *suite) {
		q := s.queue(t)
		var r recorder[tickArgs]
		jobs.Register(q, jobs.WorkFunc[tickArgs](func(_ context.Context, j *jobs.Job[tickArgs]) error {
			r.add(j)
			return nil
		}), jobs.WorkerOptions{})
		q.Periodic(100*time.Millisecond, func() jobs.Args { return tickArgs{} }, jobs.PeriodicOptions{RunOnStart: true})
		start(t, q)
		eventually(t, 15*time.Second, "three ticks", func() bool { return len(r.runs()) >= 3 })
	})
}

type blockArgs struct{}

func (blockArgs) Kind() string { return "test_block" }

// Stop lets a running job finish; when its context ends first, the job is
// cancelled, stays queued and runs on the next start.
func TestGracefulShutdown(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, s *suite) {
		ctx := context.Background()
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		var finished atomic.Int32
		worker := jobs.WorkFunc[blockArgs](func(ctx context.Context, _ *jobs.Job[blockArgs]) error {
			started <- struct{}{}
			select {
			case <-release:
				finished.Add(1)
				return nil
			case <-ctx.Done():
				return jobs.RetryIn(0)
			}
		})

		// Soft stop: the running job completes.
		q := s.queue(t)
		jobs.Register(q, worker, jobs.WorkerOptions{})
		start(t, q)
		enqueue(t, s.db, q, blockArgs{})
		<-started
		stopped := make(chan error, 1)
		go func() {
			sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			stopped <- q.Stop(sctx)
		}()
		time.Sleep(100 * time.Millisecond)
		select {
		case err := <-stopped:
			t.Fatalf("Stop returned %v while a job ran", err)
		default:
		}
		close(release)
		if err := <-stopped; err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if finished.Load() != 1 || states(t, s.db, "test_block")["completed"] != 1 {
			t.Fatalf("soft stop: finished %d, states %v", finished.Load(), states(t, s.db, "test_block"))
		}

		// Hard stop: the job is cancelled and waits for the next start.
		q2 := s.queue(t)
		block := make(chan struct{}) // never closed
		jobs.Register(q2, jobs.WorkFunc[blockArgs](func(ctx context.Context, j *jobs.Job[blockArgs]) error {
			started <- struct{}{}
			select {
			case <-block:
				return nil
			case <-ctx.Done():
				return jobs.RetryIn(0)
			}
		}), jobs.WorkerOptions{})
		start(t, q2)
		enqueue(t, s.db, q2, blockArgs{})
		<-started
		sctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if err := q2.Stop(sctx); err != nil {
			t.Fatalf("hard Stop: %v", err)
		}
		if got := states(t, s.db, "test_block"); got["available"] != 1 {
			t.Fatalf("after hard stop states %v, want the cut-short job available", got)
		}

		q3 := s.queue(t)
		jobs.Register(q3, jobs.WorkFunc[blockArgs](func(context.Context, *jobs.Job[blockArgs]) error {
			finished.Add(1)
			return nil
		}), jobs.WorkerOptions{})
		start(t, q3)
		eventually(t, 10*time.Second, "requeued job", func() bool { return finished.Load() == 2 })
	})
}

// Queues sharing a database run each job once.
func TestQueuesRunEachJobOnce(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, s *suite) {
		var r recorder[noteArgs]
		for range 2 {
			q := s.queue(t)
			jobs.Register(q, noteWorker(&r), jobs.WorkerOptions{Concurrency: 4})
			start(t, q)
		}
		const n = 40
		args := make([]jobs.Args, n)
		for i := range args {
			args[i] = noteArgs{fmt.Sprint(i)}
		}
		q := s.queue(t)
		enqueue(t, s.db, q, args...)
		eventually(t, 20*time.Second, "all jobs", func() bool { return states(t, s.db, "test_note")["completed"] == n })
		time.Sleep(100 * time.Millisecond)
		got := names(r.runs())
		if len(got) != n || len(slices.Compact(slices.Clone(got))) != n {
			t.Fatalf("ran %d jobs (%d distinct), want each of %d once", len(got), len(slices.Compact(slices.Clone(got))), n)
		}
	})
}

type badArgs struct{}

func (badArgs) Kind() string { return "Bad.Kind" }

func TestWiringErrors(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, s *suite) {
		// Nothing registered: Start and Stop do nothing.
		idle := s.queue(t)
		start(t, idle)
		if err := idle.Start(context.Background()); err == nil {
			t.Fatal("second Start succeeded")
		}
		if err := idle.Stop(context.Background()); err != nil {
			t.Fatalf("idle Stop: %v", err)
		}

		q := s.queue(t)
		var r recorder[noteArgs]
		jobs.Register(q, noteWorker(&r), jobs.WorkerOptions{})
		mustPanic(t, "duplicate kind", func() { jobs.Register(q, noteWorker(&r), jobs.WorkerOptions{}) })
		mustPanic(t, "invalid kind", func() {
			jobs.Register(q, jobs.WorkFunc[badArgs](func(context.Context, *jobs.Job[badArgs]) error { return nil }), jobs.WorkerOptions{})
		})
		start(t, q)
		mustPanic(t, "Register after Start", func() {
			jobs.Register(q, jobs.WorkFunc[tickArgs](func(context.Context, *jobs.Job[tickArgs]) error { return nil }), jobs.WorkerOptions{})
		})
		mustPanic(t, "Periodic after Start", func() {
			q.Periodic(time.Second, func() jobs.Args { return tickArgs{} }, jobs.PeriodicOptions{})
		})
		err := s.db.Tx(context.Background(), func(tx *store.WriteTx) error {
			return q.EnqueueTx(context.Background(), tx, badArgs{}, nil)
		})
		if err == nil || !strings.Contains(err.Error(), "Bad.Kind") {
			t.Fatalf("enqueue invalid kind = %v, want an error naming it", err)
		}
	})
}

func TestEngineMismatch(t *testing.T) {
	t.Parallel()
	sqlite, _ := storetest.OpenSQLite(t)
	if _, err := jobs.NewPostgres(sqlite, jobs.Options{}); err == nil {
		t.Error("NewPostgres accepted a SQLite store")
	}
	if _, err := jobs.NewSQLite(storetest.Open(t), jobs.Options{}); err == nil {
		t.Error("NewSQLite accepted a Postgres store")
	}
}

func mustPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s did not panic", what)
		}
	}()
	f()
}

type writeArgs struct{ N int }

func (writeArgs) Kind() string { return "test_write" }

// River shares SQLite's single write connection with the app: concurrent app
// writes, enqueues, rollbacks, job writes and periodic jobs never meet
// SQLITE_BUSY, because nothing else ever writes.
func TestSQLiteNoBusyUnderConcurrentWrites(t *testing.T) {
	t.Parallel()
	s := &suite{eng: engines[1]}
	s.db, _ = storetest.OpenSQLite(t)
	ctx := context.Background()
	if got := s.db.Write.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("SQLite write pool allows %d connections, want 1", got)
	}
	if _, err := s.db.Write.ExecContext(ctx, `CREATE TABLE scratch (name text PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Read.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ('read pool')`); err == nil {
		t.Fatal("read pool accepted a write")
	}

	var (
		errMu sync.Mutex
		errs  []error
	)
	fail := func(err error) {
		errMu.Lock()
		defer errMu.Unlock()
		errs = append(errs, err)
	}
	q := s.queue(t)
	var worked atomic.Int32
	jobs.Register(q, jobs.WorkFunc[writeArgs](func(ctx context.Context, j *jobs.Job[writeArgs]) error {
		err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ($1)`, fmt.Sprintf("job-%d", j.Args.N))
			return err
		})
		if err != nil {
			fail(fmt.Errorf("job write: %w", err))
			return err
		}
		worked.Add(1)
		return nil
	}), jobs.WorkerOptions{Concurrency: 4})
	var ticks atomic.Int32
	jobs.Register(q, jobs.WorkFunc[tickArgs](func(context.Context, *jobs.Job[tickArgs]) error {
		ticks.Add(1)
		return nil
	}), jobs.WorkerOptions{})
	q.Periodic(50*time.Millisecond, func() jobs.Args { return tickArgs{} }, jobs.PeriodicOptions{RunOnStart: true})
	start(t, q)
	// Periodic jobs keep inserting every 50ms while the writers run.
	eventually(t, 30*time.Second, "the first periodic job", func() bool { return ticks.Load() > 0 })

	const writers, perWriter = 4, 15
	var committed atomic.Int32
	var wg sync.WaitGroup
	errRollback := errors.New("rollback")
	for w := range writers {
		wg.Go(func() {
			for i := range perWriter {
				n := w*perWriter + i
				err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
					if _, err := tx.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ($1)`, fmt.Sprintf("app-%d", n)); err != nil {
						return err
					}
					if err := q.EnqueueTx(ctx, tx, writeArgs{n}, nil); err != nil {
						return err
					}
					if i%5 == 0 {
						return errRollback
					}
					return nil
				})
				switch {
				case err == nil:
					committed.Add(1)
				case !errors.Is(err, errRollback):
					fail(fmt.Errorf("app write: %w", err))
				}
			}
		})
	}
	wg.Wait()
	eventually(t, 30*time.Second, "every committed job", func() bool {
		return states(t, s.db, "test_write")["completed"] == int(committed.Load())
	})
	for _, err := range errs {
		if msg := err.Error(); strings.Contains(msg, "SQLITE_BUSY") || strings.Contains(msg, "database is locked") {
			t.Errorf("SQLITE_BUSY: %v", err)
		} else {
			t.Errorf("write failed: %v", err)
		}
	}
	if got := states(t, s.db, "test_write"); len(got) != 1 || worked.Load() != committed.Load() {
		t.Fatalf("job states %v, worked %d; want %d completed only", got, worked.Load(), committed.Load())
	}
}

func TestOutcomeHelpers(t *testing.T) {
	t.Parallel()
	if d, ok := jobs.RetryDelay(jobs.RetryIn(5 * time.Second)); !ok || d != 5*time.Second {
		t.Errorf("RetryDelay(RetryIn(5s)) = %v, %v", d, ok)
	}
	if d, ok := jobs.RetryDelay(jobs.RetryIn(-time.Second)); !ok || d != 0 {
		t.Errorf("RetryDelay(RetryIn(-1s)) = %v, %v; want 0, true", d, ok)
	}
	if !jobs.IsCancel(jobs.Cancel(errors.New("x"))) || !jobs.IsCancel(fmt.Errorf("wrapped: %w", jobs.Cancel(nil))) {
		t.Error("IsCancel missed a Cancel")
	}
	plain := errors.New("plain")
	if _, ok := jobs.RetryDelay(plain); ok || jobs.IsCancel(plain) || jobs.IsCancel(jobs.RetryIn(0)) {
		t.Error("helpers matched the wrong error")
	}
}
