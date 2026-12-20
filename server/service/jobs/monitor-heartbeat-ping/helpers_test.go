package heartbeatping

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// fakeTransport is a Transport stub recording hits and returning a canned
// response/error.
type fakeTransport struct {
	mu   sync.Mutex
	hits []string
	resp *Response
	err  error
}

func (f *fakeTransport) Get(_ context.Context, url string, _ int) (*Response, error) {
	f.mu.Lock()
	f.hits = append(f.hits, url)
	f.mu.Unlock()
	return f.resp, f.err
}

func (f *fakeTransport) hitCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.hits)
}

// fakeResolver is a Resolver stub over a fixed host→IPs map (plus an optional
// error to simulate DNS failure).
type fakeResolver struct {
	ips map[string][]string
	err error
}

func (f *fakeResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	if ips, ok := f.ips[host]; ok {
		return ips, nil
	}
	return nil, errors.New("no such host")
}

// fakeClient is a Client stub recording (url, allowPrivate) and returning a
// canned response/error. It lets the pinger tests assert the mapping without
// going through SafeClient.
type fakeClient struct {
	mu            sync.Mutex
	hits          []string
	allowPrivates []bool
	resp          *Response
	err           error
}

func (f *fakeClient) Get(_ context.Context, url string, allowPrivate bool) (*Response, error) {
	f.mu.Lock()
	f.hits = append(f.hits, url)
	f.allowPrivates = append(f.allowPrivates, allowPrivate)
	f.mu.Unlock()
	return f.resp, f.err
}

func (f *fakeClient) hitCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.hits)
}

// bufferLogger records Warnf messages for assertions (host-not-URL checks).
type bufferLogger struct {
	mu       sync.Mutex
	messages []string
}

func (b *bufferLogger) Warnf(template string, args ...any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.messages = append(b.messages, fmt.Sprintf(template, args...))
}

func (b *bufferLogger) all() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.messages...)
}

// errConfigSource fails every read, simulating an unavailable config store.
type errConfigSource struct{ err error }

func (e *errConfigSource) MonitorConfig(context.Context) (MonitorConfig, error) {
	return MonitorConfig{}, e.err
}

// boolPtr returns a pointer to v (test convenience for the *bool Enabled field).
func boolPtr(v bool) *bool { return &v }
