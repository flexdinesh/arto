package store_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/store/storetest"
)

func open(t *testing.T, url string) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), url, store.Options{MaxConns: 6})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// scratch creates a table the pool and transaction tests write to.
func scratch(t *testing.T, db *store.DB) {
	t.Helper()
	if _, err := db.Write.ExecContext(context.Background(), `CREATE TABLE scratch (name text PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
}

func appliedVersions(t *testing.T, db *store.DB) []int {
	t.Helper()
	rows, err := db.Read.QueryContext(context.Background(), `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var vs []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		vs = append(vs, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestOpenMigratesAndReopens(t *testing.T) {
	t.Parallel()
	url := storetest.EmptyURL(t)
	db := open(t, url)
	first := appliedVersions(t, db)
	if len(first) == 0 || first[0] != 1 {
		t.Fatalf("applied = %v, want versions from 1", first)
	}
	var n int
	if err := db.Read.QueryRowContext(context.Background(), `SELECT count(*) FROM posts`).Scan(&n); err != nil {
		t.Fatalf("schema missing: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	again := open(t, url)
	if got := appliedVersions(t, again); len(got) != len(first) {
		t.Fatalf("reopen applied %v, want %v", got, first)
	}
}

func TestConcurrentInstancesMigrateOnce(t *testing.T) {
	t.Parallel()
	url := storetest.EmptyURL(t)
	const instances = 4
	var wg sync.WaitGroup
	dbs := make([]*store.DB, instances)
	errs := make([]error, instances)
	for i := range instances {
		wg.Go(func() {
			dbs[i], errs[i] = store.Open(context.Background(), url, store.Options{MaxConns: 2})
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("instance %d: %v", i, err)
		}
		t.Cleanup(func() { _ = dbs[i].Close() })
	}
	got := appliedVersions(t, dbs[0])
	for i, v := range got {
		if v != i+1 {
			t.Fatalf("applied = %v, want each version once", got)
		}
	}
}

func TestOpenRefusesNewerSchema(t *testing.T) {
	t.Parallel()
	url := storetest.EmptyURL(t)
	db := open(t, url)
	if _, err := db.Write.ExecContext(context.Background(),
		`INSERT INTO schema_migrations (version, name) VALUES (9999, '9999_future.sql')`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	_, err := store.Open(context.Background(), url, store.Options{})
	if !errors.Is(err, store.ErrSchemaTooNew) {
		t.Fatalf("err = %v, want ErrSchemaTooNew", err)
	}
}

func TestReadPoolRejectsWrites(t *testing.T) {
	t.Parallel()
	db := storetest.Open(t)
	scratch(t, db)
	_, err := db.Read.ExecContext(context.Background(), `INSERT INTO scratch (name) VALUES ('x')`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "25006" {
		t.Fatalf("err = %v, want read_only_sql_transaction (25006)", err)
	}
}

func TestOpenValidatesOptions(t *testing.T) {
	t.Parallel()
	if _, err := store.Open(context.Background(), "", store.Options{}); err == nil {
		t.Fatal("empty URL accepted")
	}
	if _, err := store.Open(context.Background(), "postgres://localhost/x", store.Options{MaxConns: 1}); err == nil {
		t.Fatal("MaxConns 1 accepted")
	}
}

func TestOpenErrorsHidePassword(t *testing.T) {
	t.Parallel()
	const secret = "s3cret-pass-w0rd"
	for _, url := range []string{
		"postgres://arto:" + secret + "@127.0.0.1:1/arto?connect_timeout=2",
		"postgres://arto:" + secret + "@127.0.0.1:notaport/arto",
	} {
		_, err := store.Open(context.Background(), url, store.Options{})
		if err == nil {
			t.Fatalf("Open(%q) succeeded", url)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks password: %v", err)
		}
	}
}

func TestTxRollsBackOnError(t *testing.T) {
	t.Parallel()
	db := storetest.Open(t)
	scratch(t, db)
	ctx := context.Background()
	boom := errors.New("boom")
	err := db.Tx(ctx, func(tx *store.WriteTx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ('rolled')`); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	var n int
	if err := db.Read.QueryRowContext(ctx, `SELECT count(*) FROM scratch`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows = %d (%v), want 0", n, err)
	}
}

// Two transactions each read the table and then insert based on what they
// saw (write skew). Serializable isolation fails one; Tx runs it again and
// both end up committed.
func TestTxRetriesSerializationFailure(t *testing.T) {
	t.Parallel()
	db := storetest.Open(t)
	scratch(t, db)
	ctx := context.Background()
	var (
		bothRead sync.WaitGroup
		wg       sync.WaitGroup
		calls    atomic.Int32
		errs     [2]error
	)
	bothRead.Add(2)
	for i := range 2 {
		wg.Go(func() {
			first := true
			errs[i] = db.Tx(ctx, func(tx *store.WriteTx) error {
				calls.Add(1)
				var n int
				if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM scratch`).Scan(&n); err != nil {
					return err
				}
				if first {
					first = false
					bothRead.Done()
					bothRead.Wait()
				}
				_, err := tx.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ($1)`,
					"row-"+string(rune('a'+i))+"-"+strings.Repeat("x", n))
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
		t.Fatalf("fn ran %d times, want a retry", calls.Load())
	}
	var n int
	if err := db.Read.QueryRowContext(ctx, `SELECT count(*) FROM scratch`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows = %d (%v), want 2", n, err)
	}
}

func TestTxGivesUpAfterMaxAttempts(t *testing.T) {
	t.Parallel()
	db := storetest.Open(t)
	serialization := &pgconn.PgError{Code: "40001"}
	var calls int
	err := db.Tx(context.Background(), func(*store.WriteTx) error {
		calls++
		return serialization
	})
	if !store.IsSerializationFailure(err) || calls != store.MaxTxAttempts {
		t.Fatalf("err = %v after %d calls, want serialization failure after %d", err, calls, store.MaxTxAttempts)
	}

}

func TestTxStopsRetryingWhenContextEnds(t *testing.T) {
	t.Parallel()
	db := storetest.Open(t)
	ctx, cancel := context.WithCancel(context.Background())
	var calls int
	err := db.Tx(ctx, func(*store.WriteTx) error {
		calls++
		cancel()
		return &pgconn.PgError{Code: "40P01"}
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("err = %v after %d calls, want context.Canceled after 1", err, calls)
	}
}

func TestIsUniqueViolation(t *testing.T) {
	t.Parallel()
	db := storetest.Open(t)
	scratch(t, db)
	ctx := context.Background()
	insert := func() error {
		_, err := db.Write.ExecContext(ctx, `INSERT INTO scratch (name) VALUES ('dup')`)
		return err
	}
	if err := insert(); err != nil {
		t.Fatal(err)
	}
	if err := insert(); !store.IsUniqueViolation(err) {
		t.Fatalf("err = %v, want unique violation", err)
	}
	if store.IsUniqueViolation(errors.New("other")) || store.IsSerializationFailure(nil) {
		t.Fatal("non-Postgres errors classified")
	}
}

func TestTimesScanAsUTC(t *testing.T) {
	t.Parallel()
	db := storetest.Open(t)
	in := time.Date(2026, 3, 4, 5, 6, 7, 123456000, time.FixedZone("x", 5*3600))
	var out time.Time
	if err := db.Read.QueryRowContext(context.Background(), `SELECT $1::timestamptz`, in).Scan(&out); err != nil {
		t.Fatal(err)
	}
	if out.Location() != time.UTC || !out.Equal(in) {
		t.Fatalf("got %v (%v), want %v in UTC", out, out.Location(), in)
	}
}
