package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestProbes(t *testing.T) {
	t.Parallel()
	pingErr := error(nil)
	s := New(Options{Ping: func(context.Context) error { return pingErr }})
	mux := http.NewServeMux()
	s.Register(mux)
	get := func(path string) int {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code
	}

	if c := get("/healthz"); c != http.StatusOK {
		t.Errorf("healthz = %d", c)
	}
	if c := get("/readyz"); c != http.StatusServiceUnavailable {
		t.Errorf("readyz before SetReady = %d, want 503", c)
	}
	s.SetReady(true)
	if c := get("/readyz"); c != http.StatusOK {
		t.Errorf("readyz when ready = %d", c)
	}
	pingErr = errors.New("down")
	if c := get("/readyz"); c != http.StatusServiceUnavailable {
		t.Errorf("readyz with database down = %d, want 503", c)
	}
}

func TestServeFailsReadinessThenStops(t *testing.T) {
	t.Parallel()
	s := New(Options{Ping: func(context.Context) error { return nil }, Drain: 50 * time.Millisecond})
	s.SetReady(true)
	mux := http.NewServeMux()
	s.Register(mux)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, ln, mux) }()

	url := "http://" + ln.Addr().String() + "/readyz"
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("readyz while serving = %d", resp.StatusCode)
	}

	cancel()
	// The drain keeps the listener open but reports not ready.
	time.Sleep(10 * time.Millisecond)
	resp, err = http.Get(url)
	if err != nil {
		t.Fatalf("readyz during drain: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("readyz during drain = %d, want 503", resp.StatusCode)
	}
	if err := <-done; err != nil {
		t.Fatalf("Serve = %v, want nil after shutdown", err)
	}
}
