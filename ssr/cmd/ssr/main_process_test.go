package main

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// This file exercises the real ssr binary as a subprocess, not just run().
// run() already has in-process unit tests (main_test.go); these tests verify
// the signal wiring of main() end to end: SIGTERM/SIGINT must stop the process
// gracefully and let an in-flight request finish before exit.

// syncBuffer is a mutex-guarded string buffer so the stderr scanner goroutine
// and the test goroutine can safely share diagnostics without a data race.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// buildSSRBinary compiles the current package into a temporary binary and
// returns its path. The directory is removed when the test tree finishes.
func buildSSRBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "ssr")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("building ssr binary: %v\n%s", err, out)
	}
	return bin
}

// ssrProcess is a running ssr binary plus the channel that is closed once its
// stderr has been fully drained (i.e. the process has exited).
type ssrProcess struct {
	cmd     *exec.Cmd
	addr    string
	logDone <-chan struct{}
	diag    *syncBuffer
}

// startSSRProcess launches bin pointed at apiBase, binding an ephemeral loopback
// port. It waits for the "ssr starting" log line and returns the actual address.
func startSSRProcess(t *testing.T, bin, apiBase string) *ssrProcess {
	t.Helper()
	cmd := exec.Command(bin,
		"-addr", "127.0.0.1:0",
		"-api-base", apiBase,
		"-api-timeout", "5s",
		"-shutdown-timeout", "5s",
	)
	cmd.Env = append(os.Environ(), "SSR_INTERNAL_SERVICE_TOKEN="+strings.Repeat("ab", 32))
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatalf("stderr pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start ssr: %v", err)
	}

	diag := &syncBuffer{}
	addrCh := make(chan string, 1)
	logDone := make(chan struct{})
	go func() {
		defer close(logDone)
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			line := scanner.Text()
			_, _ = diag.Write([]byte(line + "\n"))
			if a, ok := parseSSRAddr(line); ok {
				select {
				case addrCh <- a:
				default:
				}
			}
		}
	}()

	select {
	case addr := <-addrCh:
		return &ssrProcess{cmd: cmd, addr: addr, logDone: logDone, diag: diag}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("ssr did not log startup; stderr:\n%s", diag.String())
		return nil // unreachable
	}
}

// parseSSRAddr extracts the bound address from a "ssr starting" log line.
// slog TextHandler may or may not quote the value, so both are handled.
func parseSSRAddr(line string) (string, bool) {
	if !strings.Contains(line, `msg="ssr starting"`) {
		return "", false
	}
	const marker = "addr="
	i := strings.Index(line, marker)
	if i < 0 {
		return "", false
	}
	rest := line[i+len(marker):]
	if strings.HasPrefix(rest, `"`) {
		rest = rest[1:]
		if j := strings.IndexByte(rest, '"'); j >= 0 {
			return rest[:j], true
		}
		return "", false
	}
	if j := strings.IndexAny(rest, " \t"); j >= 0 {
		rest = rest[:j]
	}
	if rest == "" {
		return "", false
	}
	return rest, true
}

// newSlowResolveAPI is a synthetic internal page API that signals when a resolve
// arrives and answers after delay, so the request is held in-flight while the
// test delivers the shutdown signal.
func newSlowResolveAPI(t *testing.T, delay time.Duration) (*httptest.Server, <-chan struct{}) {
	t.Helper()
	started := make(chan struct{}, 1)
	const body = `{"kind":"miss","page":{"template":"page.html","title":"合成标题","canonical":"https://example.test/vod/42.html","data":{"items":[{"title":"第一集","url":"/play/42-1.html"}]}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/pages/resolve" {
			http.NotFound(w, r)
			return
		}
		select {
		case started <- struct{}{}:
		default:
		}
		time.Sleep(delay)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, started
}

// TestProcessSignalExitAndInflightRequest verifies, against the real binary,
// that SIGTERM and SIGINT stop the process gracefully (exit code 0) while an
// in-flight request is allowed to complete and return its rendered body.
func TestProcessSignalExitAndInflightRequest(t *testing.T) {
	bin := buildSSRBinary(t)

	for _, sig := range []os.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(signalName(sig), func(t *testing.T) {
			api, resolveStarted := newSlowResolveAPI(t, 400*time.Millisecond)
			proc := startSSRProcess(t, bin, api.URL)

			type result struct {
				status int
				body   string
				err    error
			}
			respCh := make(chan result, 1)
			go func() {
				resp, err := http.Get("http://" + proc.addr + "/")
				if err != nil {
					respCh <- result{err: err}
					return
				}
				defer resp.Body.Close()
				b, readErr := io.ReadAll(resp.Body)
				respCh <- result{status: resp.StatusCode, body: string(b), err: readErr}
			}()

			// Wait until the request is truly in-flight (the resolve reached
			// the internal API) before signaling the process.
			select {
			case <-resolveStarted:
			case <-time.After(5 * time.Second):
				_ = proc.cmd.Process.Kill()
				t.Fatalf("request never reached the internal API; stderr:\n%s", proc.diag.String())
			}

			if err := proc.cmd.Process.Signal(sig); err != nil {
				_ = proc.cmd.Process.Kill()
				t.Fatalf("signal %v: %v", sig, err)
			}

			// The in-flight request must finish despite the signal.
			select {
			case got := <-respCh:
				if got.err != nil {
					t.Fatalf("in-flight request failed: %v", got.err)
				}
				if got.status != http.StatusOK {
					t.Fatalf("in-flight status = %d, want 200; body=%s", got.status, got.body)
				}
				if !strings.Contains(got.body, "合成标题") {
					t.Fatalf("rendered body missing synthetic title:\n%s", got.body)
				}
			case <-time.After(5 * time.Second):
				_ = proc.cmd.Process.Kill()
				t.Fatalf("in-flight request did not complete; stderr:\n%s", proc.diag.String())
			}

			// The process must exit 0 (graceful), not be killed by the signal.
			select {
			case <-proc.logDone:
			case <-time.After(5 * time.Second):
				_ = proc.cmd.Process.Kill()
				t.Fatalf("ssr did not close stderr (did not exit); stderr:\n%s", proc.diag.String())
			}
			if err := proc.cmd.Wait(); err != nil {
				t.Fatalf("ssr exited non-zero: %v; stderr:\n%s", err, proc.diag.String())
			}
		})
	}
}

func signalName(sig os.Signal) string {
	switch sig {
	case syscall.SIGTERM:
		return "SIGTERM"
	case os.Interrupt:
		return "SIGINT"
	default:
		return fmt.Sprint(sig)
	}
}
