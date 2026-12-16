package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"
)

// errFakeUnavailable is the sentinel the fake returns when told to fail. Tests
// assert it never leaks through the fail-closed wrapper (which must surface
// only too_many_requests, not a raw Valkey error that an HTTP adapter would
// turn into a 500).
var errFakeUnavailable = errors.New("fake: valkey unavailable")

// fakeClient is an in-memory client implementing the narrow Valkey surface
// with the two Lua scripts' semantics. It supports fault injection (fail) and
// a shifted clock (offset) for window-expiry tests.
type fakeClient struct {
	mu     sync.Mutex
	offset time.Duration
	data   map[string]*fakeEntry
	fail   bool
}

type fakeEntry struct {
	val string
	exp time.Time // zero = no expiry
}

func newFakeClient() *fakeClient {
	return &fakeClient{data: map[string]*fakeEntry{}}
}

func (f *fakeClient) now() time.Time { return time.Now().Add(f.offset) }

func (f *fakeClient) setFail(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = v
}

func (f *fakeClient) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.offset += d
}

func (f *fakeClient) Eval(_ context.Context, script string, keys []string, args ...any) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return 0, errFakeUnavailable
	}
	if len(keys) != 1 {
		return 0, fmt.Errorf("fake: expected exactly one key, got %d", len(keys))
	}
	ttl, err := argSeconds(args)
	if err != nil {
		return 0, err
	}
	switch script {
	case incrFixedWindowLua:
		return f.incr(keys[0], ttl), nil
	case acquireWindowLua:
		return f.acquire(keys[0], ttl), nil
	default:
		return 0, fmt.Errorf("fake: unknown script")
	}
}

func (f *fakeClient) incr(key string, ttl int) int64 {
	now := f.now()
	e := f.data[key]
	if e == nil || (!e.exp.IsZero() && !now.Before(e.exp)) {
		e = &fakeEntry{val: "0"}
		f.data[key] = e
	}
	n, _ := strconv.ParseInt(e.val, 10, 64)
	n++
	e.val = strconv.FormatInt(n, 10)
	if n == 1 && ttl > 0 {
		e.exp = now.Add(time.Duration(ttl) * time.Second)
	}
	return n
}

func (f *fakeClient) acquire(key string, ttl int) int64 {
	now := f.now()
	e := f.data[key]
	if e != nil && (e.exp.IsZero() || now.Before(e.exp)) {
		return 0 // still cooling down
	}
	f.data[key] = &fakeEntry{val: "1", exp: now.Add(time.Duration(ttl) * time.Second)}
	return 1
}

func (f *fakeClient) TTL(_ context.Context, key string) (time.Duration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return 0, errFakeUnavailable
	}
	e := f.data[key]
	if e == nil {
		return -2 * time.Second, nil // key absent
	}
	if e.exp.IsZero() {
		return -1 * time.Second, nil // no expiry
	}
	rem := e.exp.Sub(f.now())
	if rem < 0 {
		return -2 * time.Second, nil
	}
	return rem, nil
}

func (f *fakeClient) Del(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errFakeUnavailable
	}
	delete(f.data, key)
	return nil
}

func argSeconds(args []any) (int, error) {
	if len(args) != 1 {
		return 0, fmt.Errorf("fake: expected exactly one arg, got %d", len(args))
	}
	switch v := args[0].(type) {
	case int:
		return v, nil
	case int64:
		return int(v), nil
	case string:
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, fmt.Errorf("fake: non-integer arg %q", v)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("fake: unexpected arg type %T", args[0])
	}
}

// --- Assert ---

func TestAssertWithinLimitAllows(t *testing.T) {
	l := New(newFakeClient(), "cmsai:")
	for i := 0; i < 3; i++ {
		if err := l.Assert("pm_send", "u:42", 5, 60); err != nil {
			t.Fatalf("call %d: unexpected err %v", i+1, err)
		}
	}
}

// Positive case: exceeding the window limit returns too_many_requests.
func TestAssertExceedsLimitRejects(t *testing.T) {
	l := New(newFakeClient(), "cmsai:")
	const max = 2
	for i := 0; i < max; i++ {
		if err := l.Assert("pm_send", "u:42", max, 60); err != nil {
			t.Fatalf("call %d: unexpected err %v", i+1, err)
		}
	}
	err := l.Assert("pm_send", "u:42", max, 60)
	if err == nil {
		t.Fatal("expected over-limit error, got nil")
	}
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("Code = %q, want %q", Code(err), CodeTooManyRequests)
	}
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("errors.Is(err, ErrTooManyRequests) = false")
	}
	if ra := RetryAfter(err); ra <= 0 {
		t.Fatalf("RetryAfter = %v, want > 0", ra)
	}
}

func TestAssertZeroConfigNoLimit(t *testing.T) {
	fc := newFakeClient()
	l := New(fc, "")
	if err := l.Assert("pm_send", "u:42", 0, 60); err != nil {
		t.Fatalf("max=0: unexpected err %v", err)
	}
	if err := l.Assert("pm_send", "u:42", 5, 0); err != nil {
		t.Fatalf("window=0: unexpected err %v", err)
	}
	if len(fc.data) != 0 {
		t.Fatalf("no-limit config must not touch valkey, got keys %v", fc.data)
	}
}

func TestAssertIdentityIsolation(t *testing.T) {
	l := New(newFakeClient(), "")
	for i := 0; i < 2; i++ {
		if err := l.Assert("pm_send", "u:1", 2, 60); err != nil {
			t.Fatalf("u:1 call %d: unexpected err %v", i+1, err)
		}
	}
	if err := l.Assert("pm_send", "u:1", 2, 60); err == nil {
		t.Fatal("u:1 should be over limit")
	}
	if err := l.Assert("pm_send", "u:2", 2, 60); err != nil {
		t.Fatalf("u:2 must be independent: %v", err)
	}
}

// Negative case (G05): Valkey unavailable -> still 429, never a raw error.
func TestAssertFailClosed(t *testing.T) {
	fc := newFakeClient()
	l := New(fc, "cmsai:")
	if err := l.Assert("pm_send", "u:42", 5, 60); err != nil {
		t.Fatalf("initial call: %v", err)
	}
	fc.setFail(true)
	err := l.Assert("pm_send", "u:42", 5, 60)
	if err == nil {
		t.Fatal("expected fail-closed error, got nil")
	}
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("Code = %q, want %q", Code(err), CodeTooManyRequests)
	}
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("errors.Is(err, ErrTooManyRequests) = false")
	}
	if errors.Is(err, errFakeUnavailable) {
		t.Fatal("raw valkey error leaked through fail-closed wrapper")
	}
	if got := RetryAfter(err); got != 60*time.Second {
		t.Fatalf("RetryAfter = %v, want 60s", got)
	}
}

func TestAssertNilClientFailClosed(t *testing.T) {
	l := New(nil, "")
	err := l.Assert("pm_send", "u:42", 5, 60)
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("nil client must fail closed; Code = %q", Code(err))
	}
}

// --- AcquireWindow / ReleaseWindow ---

func TestAcquireWindowFirstCallClaims(t *testing.T) {
	l := New(newFakeClient(), "")
	if err := l.AcquireWindow("gbook_post", "ip:1.2.3.4", 30); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
}

// Positive case: a second acquire within the window is rejected with 429.
func TestAcquireWindowSecondCallRejects(t *testing.T) {
	l := New(newFakeClient(), "")
	if err := l.AcquireWindow("gbook_post", "ip:1.2.3.4", 30); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	err := l.AcquireWindow("gbook_post", "ip:1.2.3.4", 30)
	if err == nil {
		t.Fatal("expected over-limit error, got nil")
	}
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("Code = %q, want %q", Code(err), CodeTooManyRequests)
	}
	if ra := RetryAfter(err); ra <= 0 || ra > 30*time.Second {
		t.Fatalf("RetryAfter = %v, want (0,30s]", ra)
	}
}

func TestAcquireWindowReleaseReclaims(t *testing.T) {
	l := New(newFakeClient(), "")
	if err := l.AcquireWindow("gbook_post", "ip:1.2.3.4", 30); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	l.ReleaseWindow("gbook_post", "ip:1.2.3.4")
	if err := l.AcquireWindow("gbook_post", "ip:1.2.3.4", 30); err != nil {
		t.Fatalf("re-acquire after release: %v", err)
	}
}

func TestAcquireWindowExpires(t *testing.T) {
	fc := newFakeClient()
	l := New(fc, "")
	if err := l.AcquireWindow("gbook_post", "ip:1.2.3.4", 10); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	fc.advance(11 * time.Second)
	if err := l.AcquireWindow("gbook_post", "ip:1.2.3.4", 10); err != nil {
		t.Fatalf("acquire after window expiry: %v", err)
	}
}

func TestAcquireWindowZeroNoLimit(t *testing.T) {
	fc := newFakeClient()
	l := New(fc, "")
	if err := l.AcquireWindow("gbook_post", "ip:1.2.3.4", 0); err != nil {
		t.Fatalf("window=0: unexpected err %v", err)
	}
	if len(fc.data) != 0 {
		t.Fatalf("no-limit config must not touch valkey, got keys %v", fc.data)
	}
}

// Negative case (G05): Valkey unavailable -> acquireWindow fails closed.
func TestAcquireWindowFailClosed(t *testing.T) {
	fc := newFakeClient()
	l := New(fc, "")
	fc.setFail(true)
	err := l.AcquireWindow("gbook_post", "ip:1.2.3.4", 30)
	if err == nil {
		t.Fatal("expected fail-closed error, got nil")
	}
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("Code = %q, want %q", Code(err), CodeTooManyRequests)
	}
	if errors.Is(err, errFakeUnavailable) {
		t.Fatal("raw valkey error leaked through fail-closed wrapper")
	}
	if got := RetryAfter(err); got != 30*time.Second {
		t.Fatalf("RetryAfter = %v, want 30s", got)
	}
}

func TestReleaseWindowSwallowsFailure(t *testing.T) {
	fc := newFakeClient()
	l := New(fc, "")
	fc.setFail(true)
	l.ReleaseWindow("gbook_post", "ip:1.2.3.4") // must not panic
}

func TestReleaseWindowNilClientNoPanic(t *testing.T) {
	New(nil, "").ReleaseWindow("gbook_post", "ip:1.2.3.4")
}

// --- Key layout / helpers ---

func TestKeyLayoutWithPrefix(t *testing.T) {
	fc := newFakeClient()
	l := New(fc, "cmsai:")
	if err := l.Assert("pm_send", "u:42", 2, 60); err != nil {
		t.Fatalf("assert: %v", err)
	}
	if _, ok := fc.data["cmsai:ratelimit:pm_send:u:42"]; !ok {
		t.Fatalf("counter key missing; keys = %v", fc.data)
	}
	if err := l.AcquireWindow("gbook_post", "ip:1.2.3.4", 30); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if _, ok := fc.data["cmsai:window:gbook_post:ip:1.2.3.4"]; !ok {
		t.Fatalf("window key missing; keys = %v", fc.data)
	}
}

func TestErrorHelpers(t *testing.T) {
	e := &Error{Code: CodeTooManyRequests, RetryAfter: 30 * time.Second}
	if Code(e) != CodeTooManyRequests {
		t.Fatalf("Code = %q", Code(e))
	}
	if RetryAfter(e) != 30*time.Second {
		t.Fatalf("RetryAfter = %v", RetryAfter(e))
	}
	if e.RetryAfterSeconds() != 30 {
		t.Fatalf("RetryAfterSeconds = %d", e.RetryAfterSeconds())
	}
	if !errors.Is(e, ErrTooManyRequests) {
		t.Fatal("errors.Is(e, ErrTooManyRequests) = false")
	}
	wrapped := fmt.Errorf("ctx: %w", e)
	if Code(wrapped) != CodeTooManyRequests {
		t.Fatalf("Code(wrapped) = %q", Code(wrapped))
	}
	if Code(errors.New("other")) != "" {
		t.Fatal("Code of unrelated error should be empty")
	}
	if RetryAfter(errors.New("other")) != 0 {
		t.Fatal("RetryAfter of unrelated error should be 0")
	}
}

func TestRetryAfterSecondsFloor(t *testing.T) {
	if got := retryAfterSeconds(0, 30); got != 30 {
		t.Fatalf("retryAfterSeconds(0,30) = %d, want 30", got)
	}
	if got := retryAfterSeconds(-1, 30); got != 30 {
		t.Fatalf("retryAfterSeconds(-1,30) = %d, want 30", got)
	}
	if got := retryAfterSeconds(5, 30); got != 5 {
		t.Fatalf("retryAfterSeconds(5,30) = %d, want 5", got)
	}
}
