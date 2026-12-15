package sse

import (
	"net/http"
	"sort"
	"sync"
)

// Sink is the SSE frame output channel. The HTTP adapter implements it against
// http.ResponseWriter (flushing after each frame); tests use BufferSink. Splitting
// the output from the hub keeps the long-lived loop testable without real
// network I/O.
type Sink interface {
	// Start writes the HTTP status and headers once, before any frame.
	Start(status int, headers map[string]string) error
	// Write emits one frame (a complete "id:\nevent:\ndata:\n\n" block or a
	// heartbeat comment).
	Write(frame []byte) error
}

// BufferSink accumulates frames in memory (status, headers and body) for
// assertions. It is both the test sink and a reference in-process sink.
type BufferSink struct {
	mu      sync.Mutex
	status  int
	headers map[string]string
	body    []byte
}

// NewBufferSink returns an empty BufferSink.
func NewBufferSink() *BufferSink {
	return &BufferSink{status: 200, headers: map[string]string{}}
}

func (b *BufferSink) Start(status int, headers map[string]string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status = status
	b.headers = make(map[string]string, len(headers))
	for k, v := range headers {
		b.headers[k] = v
	}
	return nil
}

func (b *BufferSink) Write(frame []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.body = append(b.body, frame...)
	return nil
}

// Status returns the recorded HTTP status.
func (b *BufferSink) Status() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status
}

// Headers returns a copy of the recorded headers.
func (b *BufferSink) Headers() map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]string, len(b.headers))
	for k, v := range b.headers {
		out[k] = v
	}
	return out
}

// Body returns the accumulated frame bytes.
func (b *BufferSink) Body() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.body)
}

// HTTPSink adapts an http.ResponseWriter for the hub, flushing after every
// frame so bytes reach the client immediately (real-time push, not a single
// blob at connection end). It requires the ResponseWriter to implement
// http.Flusher, which net/http's does.
type HTTPSink struct {
	w http.ResponseWriter
}

// NewHTTPSink wraps w.
func NewHTTPSink(w http.ResponseWriter) *HTTPSink {
	return &HTTPSink{w: w}
}

func (h *HTTPSink) Start(status int, headers map[string]string) error {
	// Deterministic header order for tests/logs.
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	hdr := h.w.Header()
	for _, k := range keys {
		hdr.Set(k, headers[k])
	}
	h.w.WriteHeader(status)
	if f, ok := h.w.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}

func (h *HTTPSink) Write(frame []byte) error {
	if _, err := h.w.Write(frame); err != nil {
		return err
	}
	if f, ok := h.w.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}
