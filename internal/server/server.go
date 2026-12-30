// Package server owns arto's HTTP lifecycle: the /healthz and /readyz
// probes, admission, the drain period on shutdown and the bounded
// http.Server shutdown. The composition root (app) gives it its handler and
// owns everything else (database, workers).
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

const shutdownTimeout = 15 * time.Second

// Options configures a Server.
type Options struct {
	// Ping reports whether the database is reachable; /readyz fails when it
	// errors.
	Ping func(context.Context) error
	// Drain is how long Serve keeps serving after failing readiness on
	// shutdown, so load balancers stop routing before the listener closes.
	Drain   time.Duration
	BaseURL string // logged on listen
	Logger  *slog.Logger
}

// Server is one process's HTTP lifecycle. It starts not ready; call
// SetReady once startup has finished.
type Server struct {
	ping    func(context.Context) error
	drain   time.Duration
	baseURL string
	logger  *slog.Logger
	ready   atomic.Bool
}

// New returns a Server. Ping is required.
func New(opts Options) *Server {
	s := &Server{ping: opts.Ping, drain: opts.Drain, baseURL: opts.BaseURL, logger: opts.Logger}
	if s.logger == nil {
		s.logger = slog.New(slog.DiscardHandler)
	}
	return s
}

// Register mounts /healthz (process alive) and /readyz (ready and database
// reachable) on mux.
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", s.readyz)
}

// SetReady marks startup finished (or not).
func (s *Server) SetReady(ready bool) { s.ready.Store(ready) }

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	if !s.ready.Load() {
		http.Error(w, "shutting down", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.ping(ctx); err != nil {
		s.logger.Warn("readiness ping failed", "err", err)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Write([]byte("ok\n"))
}

// Serve serves handler on ln until ctx is cancelled, then fails readiness,
// keeps serving for the drain period and shuts down within 15s
// (force-closing connections on timeout), so no handler outlives the
// resources the caller closes after Serve returns. It takes ownership of ln.
func (s *Server) Serve(ctx context.Context, ln net.Listener, handler http.Handler) error {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(s.logger.Handler(), slog.LevelWarn),
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	s.logger.Info("listening", "addr", ln.Addr().String(), "base_url", s.baseURL)

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	// Fail readiness first and keep serving for the drain period so load
	// balancers stop routing here before the listener closes.
	s.ready.Store(false)
	s.logger.Info("shutting down", "drain", s.drain)
	time.Sleep(s.drain)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		// Drain timed out: force-close connections so no handler outlives
		// the resources the caller closes next.
		srv.Close()
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	if shutdownErr != nil {
		return fmt.Errorf("shutdown: %w", shutdownErr)
	}
	return nil
}
