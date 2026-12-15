package gateway

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ——— fakes shared by breaker and gateway tests ———

// fakeClock is a manually advanced wall clock so TTL expiry in the in-memory
// store is deterministic.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{t: t} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// fakeEntry is one key in the in-memory store. A zero expiry means no TTL.
type fakeEntry struct {
	val    string
	expiry time.Time
}

// fakeStore is an in-memory Store that reproduces the Valkey commands the
// breaker's RecordFailureLua uses (INCR / EXPIRE / SET-EX / DEL) with TTL
// expiry driven by fakeClock. Its Eval implements the exact semantics of
// RecordFailureLua in Go, so breaker tests can assert the observable behavior
// (trip at threshold, TTL window, auto-recovery) without a live Valkey.
type fakeStore struct {
	mu    sync.Mutex
	clock *fakeClock
	keys  map[string]fakeEntry

	evalCalls  int
	evalScript string
	evalKeys   []string
	evalArgs   []any
}

func newFakeStore(clock *fakeClock) *fakeStore {
	return &fakeStore{clock: clock, keys: map[string]fakeEntry{}}
}

func (s *fakeStore) now() time.Time { return s.clock.Now() }

// Eval records the invocation and simulates RecordFailureLua:
//
//	INCR KEYS[1]; if ==1 EXPIRE KEYS[1] ARGV[2];
//	if >= ARGV[1] then SET KEYS[2] 1 EX ARGV[2]; DEL KEYS[1]; return 1; end;
//	return 0
func (s *fakeStore) Eval(_ context.Context, script string, keys []string, args ...any) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.evalCalls++
	s.evalScript = script
	s.evalKeys = append([]string(nil), keys...)
	s.evalArgs = append([]any(nil), args...)

	threshold := intArg(args[0])
	cooldown := time.Duration(secondArg(args[1])) * time.Second

	failuresKey := keys[0]
	openKey := keys[1]

	failures := s.incrLocked(failuresKey)
	if failures == 1 {
		s.expireLocked(failuresKey, cooldown)
	}
	if failures >= threshold {
		s.setExLocked(openKey, "1", cooldown)
		s.delLocked(failuresKey)
		return 1, nil
	}
	return 0, nil
}

func (s *fakeStore) Exists(_ context.Context, key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.keys[key]
	if !ok {
		return false, nil
	}
	if s.expiredLocked(e) {
		delete(s.keys, key)
		return false, nil
	}
	return true, nil
}

func (s *fakeStore) Del(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delLocked(key)
	return nil
}

// get returns the raw entry for key (test-only introspection), with its
// expiry. ok=false means absent or expired.
func (s *fakeStore) get(key string) (fakeEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.keys[key]
	if !ok {
		return fakeEntry{}, false
	}
	if s.expiredLocked(e) {
		return fakeEntry{}, false
	}
	return e, true
}

// rawKeys returns a snapshot of the non-expired key set (test-only).
func (s *fakeStore) rawKeys() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.keys))
	for k, e := range s.keys {
		if s.expiredLocked(e) {
			continue
		}
		out[k] = e.val
	}
	return out
}

func (s *fakeStore) incrLocked(key string) int {
	e, ok := s.keys[key]
	if !ok || s.expiredLocked(e) {
		s.keys[key] = fakeEntry{val: "1"}
		return 1
	}
	n := atoi(e.val) + 1
	e.val = strconv.Itoa(n)
	s.keys[key] = e
	return n
}

func (s *fakeStore) expireLocked(key string, d time.Duration) {
	e, ok := s.keys[key]
	if !ok {
		return
	}
	e.expiry = s.now().Add(d)
	s.keys[key] = e
}

func (s *fakeStore) setExLocked(key, val string, d time.Duration) {
	s.keys[key] = fakeEntry{val: val, expiry: s.now().Add(d)}
}

func (s *fakeStore) delLocked(key string) {
	delete(s.keys, key)
}

func (s *fakeStore) expiredLocked(e fakeEntry) bool {
	return !e.expiry.IsZero() && !s.now().Before(e.expiry)
}

// fakeClient is a counting Meili Client whose behavior is scripted.
type fakeClient struct {
	mu sync.Mutex

	calls      int
	lastUID    string
	lastParams SearchParams

	err  error
	resp SearchResponse
}

func (c *fakeClient) Search(_ context.Context, uid string, params SearchParams) (SearchResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.lastUID = uid
	c.lastParams = params
	if c.err != nil {
		return SearchResponse{}, c.err
	}
	return c.resp, nil
}

func (c *fakeClient) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// recordingLogger captures Errorf/Noticef calls.
type recordingLogger struct {
	mu      sync.Mutex
	errors  []string
	notices []string
}

func (l *recordingLogger) Errorf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.errors = append(l.errors, fmt.Sprintf(format, args...))
}

func (l *recordingLogger) Noticef(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.notices = append(l.notices, fmt.Sprintf(format, args...))
}

func (l *recordingLogger) errorCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.errors)
}

func (l *recordingLogger) noticeCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.notices)
}

func (l *recordingLogger) hasErrorContaining(sub string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.errors {
		if strings.Contains(e, sub) {
			return true
		}
	}
	return false
}

func (l *recordingLogger) hasNoticeContaining(sub string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.notices {
		if strings.Contains(e, sub) {
			return true
		}
	}
	return false
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func intArg(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case int32:
		return int(x)
	case string:
		return atoi(x)
	default:
		return 0
	}
}

func secondArg(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case int32:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	default:
		return 0
	}
}
