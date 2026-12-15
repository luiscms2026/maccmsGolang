// Command ssr is the frontend SSR renderer. It renders pages by calling the
// frontend internal page API and executing the returned page model with
// html/template. It has no database credentials and no access to business
// storage or the admin backend.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/pageapi"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/ssr"
)

func main() {
	var (
		addr            = flag.String("addr", envOr("SSR_ADDR", ":8080"), "HTTP listen address")
		apiBase         = flag.String("api-base", envOr("SSR_INTERNAL_API_BASE", "http://127.0.0.1:8081"), "frontend internal page API base URL")
		apiTimeout      = flag.Duration("api-timeout", envDurationOr("SSR_INTERNAL_API_TIMEOUT", pageapi.DefaultTimeout), "frontend internal page API timeout")
		shutdownTimeout = flag.Duration("shutdown-timeout", envDurationOr("SSR_SHUTDOWN_TIMEOUT", 10*time.Second), "graceful shutdown timeout")
	)
	flag.Parse()

	if *apiTimeout <= 0 {
		fmt.Fprintf(os.Stderr, "ssr: api-timeout must be positive, got %q\n", *apiTimeout)
		os.Exit(2)
	}
	if *shutdownTimeout <= 0 {
		fmt.Fprintf(os.Stderr, "ssr: shutdown-timeout must be positive, got %q\n", *shutdownTimeout)
		os.Exit(2)
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	client, err := pageapi.NewAuthenticated(*apiBase, *apiTimeout, os.Getenv("SSR_INTERNAL_SERVICE_TOKEN"))
	if err != nil {
		logger.Error("invalid page service configuration", "err", err)
		os.Exit(2)
	}
	handler := ssr.NewHandler(client, logger, *apiTimeout)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		logger.Error("listen failed", "addr", *addr, "err", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              ln.Addr().String(),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("ssr starting", "addr", ln.Addr().String(), "api_base", *apiBase)
	if err := run(ctx, ln, srv, *shutdownTimeout, logger); err != nil {
		logger.Error("ssr stopped", "err", err)
		os.Exit(1)
	}
	logger.Info("ssr stopped gracefully")
}

// run serves srv on ln until ctx is cancelled (for example by SIGINT/SIGTERM)
// or Serve returns on its own, then shuts the server down gracefully within
// shutdownTimeout. In-flight requests are allowed to complete; if they do not
// finish in time the server is forcibly closed and an error is returned.
func run(ctx context.Context, ln net.Listener, srv *http.Server, shutdownTimeout time.Duration, logger *slog.Logger) error {
	errCh := make(chan error, 1)
	go func() {
		err := srv.Serve(ln)
		if err == http.ErrServerClosed {
			err = nil
		}
		errCh <- err
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("ssr shutting down", "reason", ctx.Err().Error())
	}

	shCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	if err := <-errCh; err != nil {
		return err
	}
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDurationOr(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
