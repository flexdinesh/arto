package store_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/store/storetest"
)

// eachEngine runs fn on a fresh Postgres and a fresh SQLite database, each
// with an empty scratch table.
func eachEngine(t *testing.T, fn func(t *testing.T, db *store.DB)) {
	t.Helper()
	engines := []struct {
		name string
		open func(t *testing.T) *store.DB
	}{
		{"postgres", func(t *testing.T) *store.DB { return storetest.Open(t) }},
		{"sqlite", func(t *testing.T) *store.DB {
			db, _ := storetest.OpenSQLite(t)
			return db
		}},
	}
	for _, e := range engines {
		t.Run(e.name, func(t *testing.T) {
			t.Parallel()
			db := e.open(t)
			scratch(t, db)
			fn(t, db)
		})
	}
}

func scratchRows(t *testing.T, db *store.DB) int {
	t.Helper()
	var n int
	if err := db.Read.QueryRowContext(context.Background(), `SELECT count(*) FROM scratch`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// hookLog records hook runs from any goroutine.
type hookLog struct {
	mu  sync.Mutex
	ran []string
}

func (l *hookLog) hook(name string) func() {
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.ran = append(l.ran, name)
	}
}

func (l *hookLog) runs() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.ran)
}

func TestAfterCommitRunsOnceInOrderAfterCommit(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		var log hookLog
		visible := -1
		err := db.Tx(ctx, func(tx *store.WriteTx) error {
			if _, err := tx.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ('committed')`); err != nil {
				return err
			}
			tx.AfterCommit(func() {
				visible = scratchRows(t, db)
				log.hook("a")()
			})
			tx.AfterCommit(log.hook("b"))
			tx.AfterCommit(log.hook("c"))
			if got := log.runs(); len(got) != 0 {
				t.Errorf("hooks ran before commit: %v", got)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := log.runs(), []string{"a", "b", "c"}; !slices.Equal(got, want) {
			t.Fatalf("hooks ran %v, want %v", got, want)
		}
		if visible != 1 {
			t.Fatalf("first hook saw %d committed rows on the read pool, want 1", visible)
		}
	})
}

func TestAfterCommitSkippedWhenCallbackFails(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		var log hookLog
		boom := errors.New("boom")
		err := db.Tx(ctx, func(tx *store.WriteTx) error {
			tx.AfterCommit(log.hook("error"))
			if _, err := tx.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ('rolled')`); err != nil {
				return err
			}
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}

		func() {
			defer func() {
				if recover() == nil {
					t.Error("callback panic was swallowed")
				}
			}()
			_ = db.Tx(ctx, func(tx *store.WriteTx) error {
				tx.AfterCommit(log.hook("panic"))
				if _, err := tx.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ('panicked')`); err != nil {
					return err
				}
				panic("callback panic")
			})
		}()

		if got := log.runs(); len(got) != 0 {
			t.Fatalf("hooks ran after rollback: %v", got)
		}
		if n := scratchRows(t, db); n != 0 {
			t.Fatalf("rows = %d, want 0 after rollbacks", n)
		}
		// The rolled-back attempts released the write connection.
		if err := db.Tx(ctx, func(tx *store.WriteTx) error {
			tx.AfterCommit(log.hook("after"))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if got := log.runs(); !slices.Equal(got, []string{"after"}) {
			t.Fatalf("hooks ran %v, want [after]", got)
		}
	})
}

// Attempts a serialization failure discards keep their hooks to themselves:
// only the attempt that commits runs its own.
func TestAfterCommitSkipsDiscardedAttempts(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		var log hookLog
		attempt := 0
		err := db.Tx(ctx, func(tx *store.WriteTx) error {
			attempt++
			tx.AfterCommit(log.hook(fmt.Sprintf("attempt-%d", attempt)))
			if attempt == 1 {
				return &pgconn.PgError{Code: "40001"}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := log.runs(); !slices.Equal(got, []string{"attempt-2"}) {
			t.Fatalf("hooks ran %v, want [attempt-2]", got)
		}

		var exhausted hookLog
		err = db.Tx(ctx, func(tx *store.WriteTx) error {
			tx.AfterCommit(exhausted.hook("never"))
			return &pgconn.PgError{Code: "40P01"}
		})
		if !store.IsSerializationFailure(err) {
			t.Fatalf("err = %v, want serialization failure", err)
		}
		if got := exhausted.runs(); len(got) != 0 {
			t.Fatalf("hooks ran after %d failed attempts: %v", store.MaxTxAttempts, got)
		}
	})
}

// A real write skew: Postgres fails one transaction (at a statement or at
// commit) and Tx retries it. Each transaction runs exactly one hook, its
// final attempt's.
func TestAfterCommitSkipsPostgresSerializationRetries(t *testing.T) {
	t.Parallel()
	db := storetest.Open(t)
	scratch(t, db)
	ctx := context.Background()
	var (
		bothRead sync.WaitGroup
		wg       sync.WaitGroup
		calls    atomic.Int32
		log      hookLog
		attempts [2]int
		errs     [2]error
	)
	bothRead.Add(2)
	for i := range 2 {
		wg.Go(func() {
			errs[i] = db.Tx(ctx, func(tx *store.WriteTx) error {
				calls.Add(1)
				attempts[i]++
				tx.AfterCommit(log.hook(fmt.Sprintf("tx%d-attempt%d", i, attempts[i])))
				var n int
				if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM scratch`).Scan(&n); err != nil {
					return err
				}
				if attempts[i] == 1 {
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
	got := log.runs()
	slices.Sort(got)
	want := []string{fmt.Sprintf("tx0-attempt%d", attempts[0]), fmt.Sprintf("tx1-attempt%d", attempts[1])}
	if !slices.Equal(got, want) {
		t.Fatalf("hooks ran %v, want only the final attempts %v", got, want)
	}
	if n := scratchRows(t, db); n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}
}

func TestAfterCommitPanicsOnceTheAttemptEnded(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		var committed, failed *store.WriteTx
		if err := db.Tx(ctx, func(tx *store.WriteTx) error {
			committed = tx
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		boom := errors.New("boom")
		if err := db.Tx(ctx, func(tx *store.WriteTx) error {
			failed = tx
			return boom
		}); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
		for name, tx := range map[string]*store.WriteTx{"committed": committed, "rolled back": failed} {
			func() {
				defer func() {
					if recover() == nil {
						t.Errorf("AfterCommit on a %s transaction did not panic", name)
					}
				}()
				tx.AfterCommit(func() { t.Errorf("late hook on a %s transaction ran", name) })
			}()
		}
	})
}

func TestAfterCommitConcurrentTransactions(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		const txs, hooksPerTx = 8, 4
		var (
			wg   sync.WaitGroup
			ran  [txs]atomic.Int32
			errs [txs]error
		)
		for i := range txs {
			wg.Go(func() {
				errs[i] = db.Tx(ctx, func(tx *store.WriteTx) error {
					// Hooks registered from several goroutines inside the callback.
					var reg sync.WaitGroup
					for range hooksPerTx {
						reg.Go(func() { tx.AfterCommit(func() { ran[i].Add(1) }) })
					}
					reg.Wait()
					_, err := tx.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ($1)`, fmt.Sprintf("row-%d", i))
					return err
				})
			})
		}
		wg.Wait()
		for i := range txs {
			if errs[i] != nil {
				t.Fatalf("tx %d: %v", i, errs[i])
			}
			if n := ran[i].Load(); n != hooksPerTx {
				t.Fatalf("tx %d ran %d hooks, want %d", i, n, hooksPerTx)
			}
		}
		if n := scratchRows(t, db); n != txs {
			t.Fatalf("rows = %d, want %d", n, txs)
		}
	})
}
