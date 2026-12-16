package guard

import (
	"context"
	"math"
	"strconv"
	"sync"
	"time"
)

// ——— fakes shared by guard tests ———

// fakeClock is a manually advanced wall clock so TTL expiry and window
// rollover in the in-memory store are deterministic.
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

// fakeStore is an in-memory Store that reproduces the Valkey commands rateLua
// uses (SET NX EX / TTL / INCR / EXPIRE) with TTL expiry driven by fakeClock.
// Its Eval implements the exact semantics of rateLua in Go, so guard tests can
// assert the observable behavior (dedupe hit, rate exceed, window recovery)
// without a live Valkey. The script text is recorded for the verbatim-port
// assertion.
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

// Eval records the invocation and simulates rateLua:
//
//	if dedupeTtl>0 and KEYS[1]~='' then SET KEYS[1] 1 NX EX dedupeTtl;
//	  if not set then return {1, max(1, TTL KEYS[1])}; end; end;
//	if KEYS[2]~='' then n=INCR KEYS[2]; if n==1 then EXPIRE KEYS[2] window;
//	  if n>limit then return {2, max(1, TTL KEYS[2])}; end; end;
//	return {0,0}
func (s *fakeStore) Eval(_ context.Context, script string, keys []string, args ...any) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.evalCalls++
	s.evalScript = script
	s.evalKeys = append([]string(nil), keys...)
	s.evalArgs = append([]any(nil), args...)

	dedupe := intArg(args[0])
	window := time.Duration(intArg(args[1])) * time.Second
	limit := intArg(args[2])

	dedupeKey := keys[0]
	if dedupe > 0 && dedupeKey != "" {
		if !s.setNXLocked(dedupeKey, "1", time.Duration(dedupe)*time.Second) {
			return []int64{1, s.ttlClampedLocked(dedupeKey)}, nil
		}
	}

	rateKey := keys[1]
	if rateKey != "" {
		n := s.incrLocked(rateKey)
		if n == 1 {
			s.expireLocked(rateKey, window)
		}
		if n > limit {
			return []int64{2, s.ttlClampedLocked(rateKey)}, nil
		}
	}
	return []int64{0, 0}, nil
}

// setNXLocked sets key to val with a TTL only if it does not already exist
// (live), mirroring SET NX EX. It reports whether it set the key.
func (s *fakeStore) setNXLocked(key, val string, ttl time.Duration) bool {
	if _, ok := s.liveLocked(key); ok {
		return false
	}
	s.keys[key] = fakeEntry{val: val, expiry: s.now().Add(ttl)}
	return true
}

// ttlClampedLocked returns the key's remaining TTL in whole seconds, clamped to
// at least 1 (mirroring the Lua `if ttl < 1 then ttl = 1`).
func (s *fakeStore) ttlClampedLocked(key string) int64 {
	e, ok := s.liveLocked(key)
	if !ok {
		return 1
	}
	ttl := int64(math.Ceil(time.Until(e.expiry).Seconds()))
	if ttl < 1 {
		ttl = 1
	}
	return ttl
}

// incrLocked increments key (a fresh key starts at 1), mirroring INCR.
func (s *fakeStore) incrLocked(key string) int {
	e, ok := s.liveLocked(key)
	if !ok {
		s.keys[key] = fakeEntry{val: "1"}
		return 1
	}
	n := atoi(e.val) + 1
	e.val = strconv.Itoa(n)
	s.keys[key] = e
	return n
}

// expireLocked arms key's TTL, mirroring EXPIRE.
func (s *fakeStore) expireLocked(key string, d time.Duration) {
	e, ok := s.liveLocked(key)
	if !ok {
		return
	}
	e.expiry = s.now().Add(d)
	s.keys[key] = e
}

// liveLocked returns the key's entry when present and not expired.
func (s *fakeStore) liveLocked(key string) (fakeEntry, bool) {
	e, ok := s.keys[key]
	if !ok {
		return fakeEntry{}, false
	}
	if !e.expiry.IsZero() && !s.now().Before(e.expiry) {
		delete(s.keys, key)
		return fakeEntry{}, false
	}
	return e, true
}

// get returns the live raw value for key (test-only introspection).
func (s *fakeStore) get(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.liveLocked(key)
	if !ok {
		return "", false
	}
	return e.val, true
}

// errStore simulates a Valkey failure: Eval always returns an error.
type errStore struct{}

func (errStore) Eval(context.Context, string, []string, ...any) ([]int64, error) {
	return nil, errValkeyDown
}

var errValkeyDown = &fakeValkeyError{}

type fakeValkeyError struct{}

func (*fakeValkeyError) Error() string { return "valkey down" }

// memoryVerify is an in-memory VerifyChecker: valid tokens are the keys of a
// set. It ignores context (the real adapter reads Valkey; here the set is
// authoritative).
type memoryVerify struct {
	mu     sync.RWMutex
	valid  map[string]bool
	failed bool // when true, simulate Valkey unreachable → Valid returns false
}

func newMemoryVerify(valid ...string) *memoryVerify {
	m := &memoryVerify{valid: make(map[string]bool)}
	for _, v := range valid {
		m.valid[v] = true
	}
	return m
}

func (m *memoryVerify) Valid(_ context.Context, token string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.failed {
		return false
	}
	return m.valid[token]
}

func (m *memoryVerify) setFailed() {
	m.mu.Lock()
	m.valid = map[string]bool{}
	m.failed = true
	m.mu.Unlock()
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
