package aivideo

import (
	"context"
	"fmt"
	"strconv"
	"sync"
)

// Client is the MoneyPrinterTurbo REST client boundary (v11 MptClient). The
// concrete HTTP adapter (SafeHttpClient over /api/v1) is 待联调; MemoryClient
// backs tests. Every method returns a sanitised error (never a raw network
// detail), so a failure maps to 422 aivideo_failed.
type Client interface {
	// Submit submits a generation payload and returns the MPT-side task id
	// (remote_id).
	Submit(ctx context.Context, payload map[string]any) (string, error)
	// QueryTask polls a remote task's progress. Done is progress>=100 with a
	// normalised result path; Failed is the MPT state -1.
	QueryTask(ctx context.Context, remoteID string) (QueryResult, error)
	// Download fetches the result video bytes for a normalised relative path.
	Download(ctx context.Context, relPath string) ([]byte, error)
	// Ping probes the service; nil means reachable and the token is accepted.
	Ping(ctx context.Context) error
}

// QueryResult is the outcome of one QueryTask call (v11 queryTask data shape).
type QueryResult struct {
	Progress int
	Done     bool
	Failed   bool
	Path     string
	Error    string
}

// ObjectStore is the result-object storage boundary (v11 Filesystem s3 disk).
// Keys are the "upload/mpt/..." object keys stored in result_url. The concrete
// S3 adapter is 待联调; MemoryObjectStore backs tests.
type ObjectStore interface {
	Write(ctx context.Context, key string, data []byte) error
	Delete(ctx context.Context, key string) error
	// URL resolves a result key to its public URL (used by the task-list row);
	// empty on failure. The concrete adapter signs S3 URLs (待联调).
	URL(key string) string
}

// Lock is the whole-round advance mutex (v11 AivideoAdvanceLock, Valkey SET NX
// EX + Lua compare-and-release). Acquire returns ok=false when another node
// holds the lock (busy, no task touched); a non-nil err means the lock store is
// unavailable and the caller degrades to an unlocked round (v11 same).
type Lock interface {
	Acquire(ctx context.Context) (token string, ok bool, err error)
	Release(ctx context.Context, token string) error
}

// RateLimiter is the per-action quota boundary (v11 AivideoRateLimiter, Valkey
// minute/hour buckets). Consume returns ErrTooManyRequests when the quota is
// exhausted or ErrDependencyUnavailable when the counter store is down; the
// subject is "a:<adminID>" for admin actions and "ip:<ip>" for cron.
type RateLimiter interface {
	Consume(ctx context.Context, action, subject string) error
}

// MemoryClient is an in-memory Client double. Each method's behaviour is
// scripted; every call is recorded for assertions. It is a test/local double
// only and must not be used to talk to a real service.
type MemoryClient struct {
	mu         sync.Mutex
	submitFn   func(payload map[string]any) (string, error)
	queryFn    func(remoteID string) (QueryResult, error)
	downloadFn func(relPath string) ([]byte, error)
	pingErr    error

	submitCalls   int
	queryCalls    []string
	downloadCalls []string
	pingCalls     int
}

// NewMemoryClient returns an empty MemoryClient whose Submit fails by default
// (unconfigured), QueryTask reports running/0, Download fails and Ping fails.
func NewMemoryClient() *MemoryClient {
	return &MemoryClient{
		submitFn: func(map[string]any) (string, error) {
			return "", errNotConfigured
		},
		queryFn: func(string) (QueryResult, error) {
			return QueryResult{Progress: 0}, nil
		},
		downloadFn: func(string) ([]byte, error) {
			return nil, errNotConfigured
		},
		pingErr: errNotConfigured,
	}
}

var errNotConfigured = fmt.Errorf("%w: not configured", ErrFailed)

// SetSubmit scripts the Submit behaviour.
func (c *MemoryClient) SetSubmit(fn func(payload map[string]any) (string, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.submitFn = fn
}

// SetQuery scripts the QueryTask behaviour.
func (c *MemoryClient) SetQuery(fn func(remoteID string) (QueryResult, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queryFn = fn
}

// SetDownload scripts the Download behaviour.
func (c *MemoryClient) SetDownload(fn func(relPath string) ([]byte, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.downloadFn = fn
}

// SetPingErr scripts the Ping result.
func (c *MemoryClient) SetPingErr(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pingErr = err
}

// Submit implements Client.
func (c *MemoryClient) Submit(_ context.Context, payload map[string]any) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.submitCalls++
	return c.submitFn(payload)
}

// QueryTask implements Client.
func (c *MemoryClient) QueryTask(_ context.Context, remoteID string) (QueryResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queryCalls = append(c.queryCalls, remoteID)
	return c.queryFn(remoteID)
}

// Download implements Client.
func (c *MemoryClient) Download(_ context.Context, relPath string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.downloadCalls = append(c.downloadCalls, relPath)
	return c.downloadFn(relPath)
}

// Ping implements Client.
func (c *MemoryClient) Ping(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pingCalls++
	return c.pingErr
}

// QueryCalls returns the remote ids queried, in order.
func (c *MemoryClient) QueryCalls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.queryCalls...)
}

// DownloadCalls returns the relative paths downloaded, in order.
func (c *MemoryClient) DownloadCalls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.downloadCalls...)
}

// SubmitCalls returns the number of Submit calls.
func (c *MemoryClient) SubmitCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.submitCalls
}

// MemoryObjectStore is an in-memory ObjectStore double. It records every write
// and delete for assertions and counts deleted objects.
type MemoryObjectStore struct {
	mu        sync.Mutex
	objects   map[string][]byte
	deleted   []string
	writeErr  error
	deleteErr error
}

// NewMemoryObjectStore returns an empty MemoryObjectStore.
func NewMemoryObjectStore() *MemoryObjectStore {
	return &MemoryObjectStore{objects: make(map[string][]byte)}
}

// SetWriteErr scripts Write failures.
func (s *MemoryObjectStore) SetWriteErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeErr = err
}

// SetDeleteErr scripts Delete failures.
func (s *MemoryObjectStore) SetDeleteErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteErr = err
}

// Write implements ObjectStore.
func (s *MemoryObjectStore) Write(_ context.Context, key string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writeErr != nil {
		return s.writeErr
	}
	cp := append([]byte(nil), data...)
	s.objects[key] = cp
	return nil
}

// Delete implements ObjectStore.
func (s *MemoryObjectStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.objects, key)
	s.deleted = append(s.deleted, key)
	return nil
}

// URL implements ObjectStore: a synthetic URL for a stored key, "" otherwise.
func (s *MemoryObjectStore) URL(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.objects[key]; ok {
		return "https://example.invalid/" + key
	}
	return ""
}

// Objects returns the keys currently stored.
func (s *MemoryObjectStore) Objects() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.objects))
	for k := range s.objects {
		out = append(out, k)
	}
	return out
}

// Deleted returns the keys deleted, in order.
func (s *MemoryObjectStore) Deleted() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.deleted...)
}

// MemoryLock is an in-memory whole-round Lock double. It is held by one token
// at a time and can be forced to fail (Valkey-down simulation).
type MemoryLock struct {
	mu         sync.Mutex
	held       bool
	token      string
	acquireErr error
}

// NewMemoryLock returns an unlocked MemoryLock.
func NewMemoryLock() *MemoryLock { return &MemoryLock{} }

// SetAcquireErr forces Acquire to fail (simulate the lock store being down).
func (l *MemoryLock) SetAcquireErr(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.acquireErr = err
}

// Hold acquires the lock outside of the service (simulate another node).
func (l *MemoryLock) Hold() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held {
		return l.token
	}
	l.held = true
	l.token = "external-holder"
	return l.token
}

// Acquire implements Lock.
func (l *MemoryLock) Acquire(context.Context) (string, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.acquireErr != nil {
		return "", false, l.acquireErr
	}
	if l.held {
		return "", false, nil
	}
	l.held = true
	l.token = "token-" + itoa16()
	return l.token, true, nil
}

// Release implements Lock.
func (l *MemoryLock) Release(_ context.Context, token string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.held || l.token != token {
		return nil
	}
	l.held = false
	l.token = ""
	return nil
}

var lockCounter int

func itoa16() string {
	lockCounter++
	return strconv.Itoa(lockCounter)
}

// MemoryLimiter is an in-memory RateLimiter double. It can be scripted to
// reject or fail; by default every Consume succeeds.
type MemoryLimiter struct {
	mu    sync.Mutex
	err   error
	calls []string
}

// NewMemoryLimiter returns a permissive MemoryLimiter.
func NewMemoryLimiter() *MemoryLimiter { return &MemoryLimiter{} }

// SetErr scripts the Consume result (nil = allow).
func (l *MemoryLimiter) SetErr(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.err = err
}

// Consume implements RateLimiter.
func (l *MemoryLimiter) Consume(_ context.Context, action, subject string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, action+":"+subject)
	return l.err
}

// Calls returns the recorded action:subject pairs.
func (l *MemoryLimiter) Calls() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.calls...)
}
