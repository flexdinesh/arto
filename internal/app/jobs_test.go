package app

import (
	"context"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/jobs"
	"github.com/flexdinesh/arto/internal/store"
)

type lifecycleArgs struct{}

func (lifecycleArgs) Kind() string { return "test_lifecycle" }

// Serve starts the job queue and, on shutdown, lets a running job finish
// while the database is still open.
func TestServeStopsJobsBeforeTheDatabaseCloses(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + ln.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := deployedConfigOn(t, ln.Addr().String(), sqliteData(t), base, "arto-test")
	cfg.LogLevel = "error"
	a, err := New(ctx, cfg, "test", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	result := make(chan error, 1)
	jobs.Register(a.backends.Jobs, jobs.WorkFunc[lifecycleArgs](func(ctx context.Context, _ *jobs.Job[lifecycleArgs]) error {
		close(started)
		time.Sleep(300 * time.Millisecond) // shutdown begins meanwhile
		var one int
		err := a.backends.DB.Read.QueryRowContext(context.WithoutCancel(ctx), `SELECT 1`).Scan(&one)
		result <- err
		return err
	}), jobs.WorkerOptions{})
	if err := a.backends.DB.Tx(ctx, func(tx *store.WriteTx) error {
		return a.backends.Jobs.EnqueueTx(ctx, tx, lifecycleArgs{}, nil)
	}); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- a.Serve(ctx, ln) }()
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		t.Fatal("job did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Serve did not return")
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("job's database query during shutdown: %v", err)
		}
	default:
		t.Fatal("Serve returned before the running job finished")
	}
}
