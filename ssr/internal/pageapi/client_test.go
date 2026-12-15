package pageapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/pageapi"
)

func newServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

// TestResolveSuccessRoundTrip is the real wire-contract test: the client must
// POST JSON to the resolve path with the right headers, mirror every request
// field, and decode the typed response.
func TestResolveSuccessRoundTrip(t *testing.T) {
	type captured struct {
		method, path, contentType, accept string
		req                               pageapi.ResolveRequest
	}
	ch := make(chan captured, 1)

	server := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := captured{
			method:      r.Method,
			path:        r.URL.Path,
			contentType: r.Header.Get("Content-Type"),
			accept:      r.Header.Get("Accept"),
		}
		_ = json.NewDecoder(r.Body).Decode(&c.req)
		_ = json.NewEncoder(w).Encode(pageapi.ResolveResponse{
			Kind: "miss",
			Page: &page.Model{Template: "page.html", Title: "合成标题"},
		})
		ch <- c
	}))

	client := pageapi.New(server.URL, 2*time.Second)
	resp, err := client.Resolve(context.Background(), pageapi.ResolveRequest{
		Method:  http.MethodGet,
		Host:    "example.test",
		Path:    "/vod/42.html",
		Query:   map[string][]string{"page": {"2"}},
		Variant: "mobile",
	})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	c := <-ch
	if c.method != http.MethodPost {
		t.Errorf("method = %q, want POST", c.method)
	}
	if c.path != "/internal/v1/pages/resolve" {
		t.Errorf("path = %q, want /internal/v1/pages/resolve", c.path)
	}
	if !strings.HasPrefix(c.contentType, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", c.contentType)
	}
	if !strings.Contains(c.accept, "application/json") {
		t.Errorf("Accept = %q, want application/json", c.accept)
	}
	if c.req.Method != http.MethodGet || c.req.Host != "example.test" || c.req.Path != "/vod/42.html" {
		t.Errorf("request fields not mirrored: %+v", c.req)
	}
	if got := c.req.Query["page"]; len(got) != 1 || got[0] != "2" {
		t.Errorf("query not mirrored: %+v", c.req.Query)
	}
	if c.req.Variant != "mobile" {
		t.Errorf("variant = %q, want mobile", c.req.Variant)
	}
	if resp.Kind != "miss" || resp.Page == nil || resp.Page.Title != "合成标题" {
		t.Errorf("unexpected response: %+v", resp)
	}
}

// TestResolveTimeout verifies a client-side timeout bounds a request whose
// headers never arrive.
func TestResolveTimeout(t *testing.T) {
	release := make(chan struct{})
	server := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer close(release)

	client := pageapi.New(server.URL, 50*time.Millisecond)
	start := time.Now()
	_, err := client.Resolve(context.Background(), pageapi.ResolveRequest{Method: http.MethodGet, Path: "/"})
	if err == nil {
		t.Fatal("expected error when response headers exceed timeout")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Resolve took %s, want bounded by ~50ms timeout", elapsed)
	}
}

// TestResolveTimeoutCoversSlowBody verifies the client timeout also bounds the
// response body read, not just the wait for headers: a server that flushes
// headers and then stalls the body must be cut off at the deadline.
func TestResolveTimeoutCoversSlowBody(t *testing.T) {
	release := make(chan struct{})
	server := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if f, ok := w.(http.Flusher); ok {
			f.Flush() // headers now, body later
		}
		<-release
		_, _ = w.Write([]byte(`{"kind":"miss"}`))
	}))
	defer close(release)

	client := pageapi.New(server.URL, 100*time.Millisecond)
	start := time.Now()
	_, err := client.Resolve(context.Background(), pageapi.ResolveRequest{Method: http.MethodGet, Path: "/"})
	if err == nil {
		t.Fatal("expected error when body read exceeds timeout")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Resolve took %s, want bounded by ~100ms timeout", elapsed)
	}
}

// TestResolveContextCancellation verifies an in-flight request returns promptly
// when the caller cancels the context.
func TestResolveContextCancellation(t *testing.T) {
	started := make(chan struct{})
	server := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Drain the request body so the server's background read starts and
		// can observe the client disconnect below; otherwise the handler's
		// context is never cancelled and the server hangs in Close.
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
	}))

	client := pageapi.New(server.URL, 5*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := client.Resolve(ctx, pageapi.ResolveRequest{Method: http.MethodGet, Path: "/"})
		done <- err
	}()

	<-started
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error after cancellation")
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Resolve did not return after cancellation")
	}
}

// TestResolvePreCancelledContext verifies an already-cancelled context fails
// fast without dialing.
func TestResolvePreCancelledContext(t *testing.T) {
	client := pageapi.New("http://127.0.0.1:1", time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.Resolve(ctx, pageapi.ResolveRequest{Method: http.MethodGet, Path: "/"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

// TestResolveNon2xxDoesNotLeakBody is the leak-protection test at the client
// boundary: a non-2xx upstream body must never surface in the returned error.
func TestResolveNon2xxDoesNotLeakBody(t *testing.T) {
	const secret = "SECRET-UPSTREAM-STACK-TRACE-DO-NOT-LEAK"
	server := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(secret))
	}))

	client := pageapi.New(server.URL, 2*time.Second)
	_, err := client.Resolve(context.Background(), pageapi.ResolveRequest{Method: http.MethodGet, Path: "/"})
	if err == nil {
		t.Fatal("expected error for non-2xx response")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("raw upstream body leaked into error: %v", err)
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("status code not surfaced in error: %v", err)
	}
}

// TestResolveNon2xxStatuses covers the range of unexpected status codes, each
// returning an error that names the status.
func TestResolveNon2xxStatuses(t *testing.T) {
	for _, code := range []int{
		http.StatusBadRequest,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusInternalServerError,
		http.StatusBadGateway,
	} {
		t.Run(fmt.Sprintf("%d", code), func(t *testing.T) {
			server := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
				_, _ = w.Write([]byte("unexpected"))
			}))
			client := pageapi.New(server.URL, 2*time.Second)
			_, err := client.Resolve(context.Background(), pageapi.ResolveRequest{Method: http.MethodGet, Path: "/"})
			if err == nil {
				t.Fatalf("expected error for status %d", code)
			}
			if !strings.Contains(err.Error(), fmt.Sprintf("%d", code)) {
				t.Errorf("error %q does not mention status %d", err, code)
			}
		})
	}
}

// TestResolveDoesNotFollowHTTPRedirect verifies an unexpected HTTP redirect is
// treated as a non-2xx error and never followed (which would resend the
// internal request elsewhere).
func TestResolveDoesNotFollowHTTPRedirect(t *testing.T) {
	var requests atomic.Int32
	server := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Redirect(w, r, "http://elsewhere.test/internal/v1/pages/resolve", http.StatusFound)
	}))

	client := pageapi.New(server.URL, 2*time.Second)
	_, err := client.Resolve(context.Background(), pageapi.ResolveRequest{Method: http.MethodGet, Path: "/"})
	if err == nil {
		t.Fatal("expected error for unexpected HTTP redirect")
	}
	if !strings.Contains(err.Error(), "302") {
		t.Errorf("error %q does not mention redirect status", err)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("requests = %d, want 1 (redirect must not be followed)", got)
	}
}

// TestResolveOversizedBodyIsBounded verifies the 1 MiB read cap: a resolve
// response larger than the cap yields a controlled decode error instead of an
// unbounded buffered read.
func TestResolveOversizedBodyIsBounded(t *testing.T) {
	server := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"miss","page":{"template":"page.html","title":"`))
		_, _ = w.Write(bytes.Repeat([]byte("a"), 2<<20)) // 2 MiB, above the cap
		_, _ = w.Write([]byte(`"}}`))
	}))

	client := pageapi.New(server.URL, 2*time.Second)
	_, err := client.Resolve(context.Background(), pageapi.ResolveRequest{Method: http.MethodGet, Path: "/"})
	if err == nil {
		t.Fatal("expected decode error for oversized response body")
	}
	if !strings.Contains(err.Error(), "decode") {
		t.Errorf("error %q does not indicate a decode failure", err)
	}
}
