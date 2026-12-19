package heartbeatping

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestHTTPTransportNoRedirect pins v11 E1 at the transport level: a 302 is
// returned as-is and the redirect target receives zero requests.
func TestHTTPTransportNoRedirect(t *testing.T) {
	var targetHits int32
	mux := http.NewServeMux()
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/target", http.StatusFound)
	})
	mux.HandleFunc("/target", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&targetHits, 1)
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp, err := NewHTTPTransport().Get(context.Background(), srv.URL+"/redirect", maxBodyBytes)
	if err != nil {
		t.Fatalf("Get(/redirect) = %v", err)
	}
	if resp.Status != http.StatusFound {
		t.Fatalf("Get(/redirect) status = %d, want 302", resp.Status)
	}
	if resp.Truncated {
		t.Fatalf("Get(/redirect) Truncated = true, want false")
	}
	if got := atomic.LoadInt32(&targetHits); got != 0 {
		t.Fatalf("redirect followed: /target hit %d times, want 0", got)
	}
}

// TestHTTPTransportBodyCap pins the maxBytes body cap: a body larger than the
// cap reports Truncated=true without downloading the remainder.
func TestHTTPTransportBodyCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer srv.Close()

	resp, err := NewHTTPTransport().Get(context.Background(), srv.URL, 10)
	if err != nil {
		t.Fatalf("Get = %v", err)
	}
	if !resp.Truncated {
		t.Fatalf("100-byte body with maxBytes=10: Truncated = false, want true")
	}

	// Exact fit is not truncated.
	resp, err = NewHTTPTransport().Get(context.Background(), srv.URL, 100)
	if err != nil {
		t.Fatalf("Get = %v", err)
	}
	if resp.Truncated {
		t.Fatalf("100-byte body with maxBytes=100: Truncated = true, want false")
	}
}

// TestSafeClientTimeoutEndToEnd pins v11 E6: a server that hangs is given up on
// after the total timeout and classified as KindTimeout (a visible failure,
// never a success). The unexported seam shortens the production 5 s timeout so
// the real net/http timeout mechanism is exercised without a 5 s wait.
func TestSafeClientTimeoutEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The handler sleeps past the total timeout; it aborts promptly when the
		// client times out and closes the connection (r.Context is cancelled),
		// so the server can be shut down without a hanging Close.
		select {
		case <-time.After(10 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer func() {
		srv.CloseClientConnections()
		srv.Close()
	}()

	transport := newHTTPTransport(100*time.Millisecond, 400*time.Millisecond)
	// allowPrivate=true bypasses SSRF so the loopback httptest server is dialed.
	client := NewSafeClient(transport, nil)

	start := time.Now()
	_, err := client.Get(context.Background(), srv.URL+"/slow", true)
	elapsed := time.Since(start)

	var f *Failure
	if !errors.As(err, &f) {
		t.Fatalf("slow target err = %v, want *Failure", err)
	}
	if f.Kind != KindTimeout {
		t.Fatalf("slow target kind = %s, want timeout", f.Kind)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("slow target took %v, want the total timeout to fire well under 2s", elapsed)
	}
}
