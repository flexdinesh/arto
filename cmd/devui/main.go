// Command devui serves arto's design system catalog: every ui component
// partial and variant rendered by the real templates and app.css, the icon
// registry, and the tokens read from internal/ui/css/tokens.css. It is a dev
// tool (mise run ui); the container image does not build it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "devui:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("devui", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8081", "listen address")
	tokens := fs.String("tokens", "internal/ui/css/tokens.css", "token source, re-read on every request")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if _, err := os.Stat(*tokens); err != nil {
		return fmt.Errorf("token source: %w (run from the repo root or pass -tokens)", err)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	srv := &http.Server{
		Addr:              *addr,
		Handler:           newHandler(*tokens, log),
		ReadHeaderTimeout: 5 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("design system catalog", "url", "http://"+*addr)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
