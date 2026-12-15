package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func runInGoroutine(ctx context.Context, ln net.Listener, srv *http.Server, timeout time.Duration) chan error {
	done := make(chan error, 1)
	go func() { done <- run(ctx, ln, srv, timeout, discardLogger()) }()
	return done
}

// TestRunGracefulShutdownWaitsForInflight verifies that a cancellation while a
// request is in-flight lets that request finish before the server stops.
func TestRunGracefulShutdownWaitsForInflight(t *testing.T) {
	ln := listen(t)

	started := make(chan struct{}, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte("done"))
	})}

	ctx, cancel := context.WithCancel(context.Background())
	done := runInGoroutine(ctx, ln, srv, 5*time.Second)

	respCh := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/")
		if err != nil {
			respCh <- "err: " + err.Error()
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		respCh <- string(b)
	}()

	<-started
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("run did not return after graceful shutdown")
	}

	select {
	case got := <-respCh:
		if got != "done" {
			t.Fatalf("in-flight response = %q, want %q", got, "done")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight request did not complete before shutdown")
	}
}

// TestRunShutdownTimeoutForcesClose verifies that a handler which never
// finishes causes run to return a shutdown error once the timeout expires.
func TestRunShutdownTimeoutForcesClose(t *testing.T) {
	ln := listen(t)

	started := make(chan struct{}, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done() // hang until the server forcibly closes
	})}

	ctx, cancel := context.WithCancel(context.Background())
	done := runInGoroutine(ctx, ln, srv, 50*time.Millisecond)

	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()

	<-started
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error when shutdown timeout is exceeded")
		}
		if !strings.Contains(err.Error(), "shutdown") {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("run did not return after forced close")
	}
}
