package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/gateway"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/guard"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/l2cache"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/singleflight"
)

// fakeClock is a manually advanced wall clock for deterministic TTL expiry.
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

// ——— response cache (honours TTL against the shared clock) ———

type cacheEntry struct {
	val    []byte
	expiry time.Time
}

type fakeResponseCache struct {
	mu    sync.Mutex
	clock *fakeClock
	store map[string]cacheEntry
	gets  int
	sets  int
}

func newFakeResponseCache(clock *fakeClock) *fakeResponseCache {
	return &fakeResponseCache{clock: clock, store: map[string]cacheEntry{}}
}

func (c *fakeResponseCache) Get(_ context.Context, key string) ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gets++
	e, ok := c.store[key]
	if !ok {
		return nil, false, nil
	}
	if !e.expiry.IsZero() && !c.clock.Now().Before(e.expiry) {
		delete(c.store, key)
		return nil, false, nil
	}
	return e.val, true, nil
}

func (c *fakeResponseCache) Set(_ context.Context, key string, val []byte, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sets++
	c.store[key] = cacheEntry{val: val, expiry: c.clock.Now().Add(ttl)}
	return nil
}

func (c *fakeResponseCache) getCount() int { c.mu.Lock(); defer c.mu.Unlock(); return c.gets }
func (c *fakeResponseCache) setCount() int { c.mu.Lock(); defer c.mu.Unlock(); return c.sets }

// ——— vod_search second-level cache store ———

type fakeL2Store struct {
	mu   sync.Mutex
	rows map[string]l2cache.Row
}

func newFakeL2Store() *fakeL2Store { return &fakeL2Store{rows: map[string]l2cache.Row{}} }

func (s *fakeL2Store) Get(_ context.Context, searchKey string) (l2cache.Row, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[searchKey]
	return r, ok, nil
}

func (s *fakeL2Store) IncrementHit(_ context.Context, searchKey string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.rows[searchKey]
	r.HitCount++
	r.LastHitAt = now
	s.rows[searchKey] = r
	return nil
}

func (s *fakeL2Store) Upsert(_ context.Context, row l2cache.Row) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.rows[row.SearchKey]; ok {
		// ON DUPLICATE KEY UPDATE: overwrite the cache columns, increment
		// hit_count in place.
		existing.Word = row.Word
		existing.Field = row.Field
		existing.ResultCount = row.ResultCount
		existing.ResultIDs = row.ResultIDs
		existing.LastHitAt = row.LastHitAt
		existing.UpdatedAt = row.UpdatedAt
		existing.HitCount++
		s.rows[row.SearchKey] = existing
		return nil
	}
	s.rows[row.SearchKey] = row
	return nil
}

func (s *fakeL2Store) DeleteExpired(_ context.Context, cutoff time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for k, r := range s.rows {
		if !r.UpdatedAt.After(cutoff) {
			delete(s.rows, k)
			n++
		}
	}
	return n, nil
}

func (s *fakeL2Store) get(searchKey string) (l2cache.Row, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[searchKey]
	return r, ok
}

// ——— seven-table UNION provider ———

type fakeRebuildProvider struct {
	mu          sync.Mutex
	hits        map[int8][]rebuild.Hit
	rows        map[int8][]rebuild.Row
	searchCalls int32
	rowsCalls   int32
	searchDelay time.Duration
}

func newFakeRebuildProvider() *fakeRebuildProvider {
	return &fakeRebuildProvider{hits: map[int8][]rebuild.Hit{}, rows: map[int8][]rebuild.Row{}}
}

func (p *fakeRebuildProvider) Search(_ context.Context, mid int8, _ []string, _ []string) ([]rebuild.Hit, error) {
	atomic.AddInt32(&p.searchCalls, 1)
	if p.searchDelay > 0 {
		time.Sleep(p.searchDelay)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hits[mid], nil
}

func (p *fakeRebuildProvider) Rows(_ context.Context, mid int8, ids []int32) ([]rebuild.Row, error) {
	atomic.AddInt32(&p.rowsCalls, 1)
	p.mu.Lock()
	defer p.mu.Unlock()
	want := map[int32]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []rebuild.Row
	for _, r := range p.rows[mid] {
		if want[r.ID] {
			out = append(out, r)
		}
	}
	return out, nil
}

func (p *fakeRebuildProvider) searchCount() int32 { return atomic.LoadInt32(&p.searchCalls) }
func (p *fakeRebuildProvider) rowsCount() int32   { return atomic.LoadInt32(&p.rowsCalls) }

// ——— single-flight store (no TTL; keys live until deleted) ———

type fakeFlightStore struct {
	mu   sync.Mutex
	keys map[string]string
}

func newFakeFlightStore() *fakeFlightStore { return &fakeFlightStore{keys: map[string]string{}} }

func (s *fakeFlightStore) SetNX(_ context.Context, key, value string, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.keys[key]; ok {
		return false, nil
	}
	s.keys[key] = value
	return true, nil
}

func (s *fakeFlightStore) Set(_ context.Context, key, value string, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[key] = value
	return nil
}

func (s *fakeFlightStore) Get(_ context.Context, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.keys[key]
	return v, ok, nil
}

func (s *fakeFlightStore) Exists(_ context.Context, key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.keys[key]
	return ok, nil
}

func (s *fakeFlightStore) Type(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.keys[key]; ok {
		return "string", nil
	}
	return "none", nil
}

func (s *fakeFlightStore) CompareAndDelete(_ context.Context, key, expected string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.keys[key]; ok && v == expected {
		delete(s.keys, key)
		return true, nil
	}
	return false, nil
}

func (s *fakeFlightStore) Del(_ context.Context, keys ...string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, k := range keys {
		if _, ok := s.keys[k]; ok {
			delete(s.keys, k)
			n++
		}
	}
	return n, nil
}

// ——— Meili breaker store (emulates RecordFailureLua) ———

type breakerEntry struct {
	val    string
	expiry time.Time
}

type fakeBreakerStore struct {
	mu   sync.Mutex
	keys map[string]breakerEntry
}

func newFakeBreakerStore() *fakeBreakerStore {
	return &fakeBreakerStore{keys: map[string]breakerEntry{}}
}

func (s *fakeBreakerStore) Eval(_ context.Context, _ string, keys []string, args ...any) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	threshold := asInt(args[0])
	cooldown := time.Duration(asInt64(args[1])) * time.Second
	fkey, okey := keys[0], keys[1]

	n := s.incr(fkey)
	if n == 1 {
		s.expire(fkey, cooldown)
	}
	if n >= threshold {
		s.setEx(okey, "1", cooldown)
		s.del(fkey)
		return 1, nil
	}
	return 0, nil
}

func (s *fakeBreakerStore) Exists(_ context.Context, key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.keys[key]
	if !ok {
		return false, nil
	}
	if !e.expiry.IsZero() && !time.Now().Before(e.expiry) {
		delete(s.keys, key)
		return false, nil
	}
	return true, nil
}

func (s *fakeBreakerStore) Del(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.keys, key)
	return nil
}

func (s *fakeBreakerStore) incr(key string) int {
	e, ok := s.keys[key]
	if !ok || (!e.expiry.IsZero() && !time.Now().Before(e.expiry)) {
		s.keys[key] = breakerEntry{val: "1"}
		return 1
	}
	n := asInt(e.val) + 1
	e.val = itoa(n)
	s.keys[key] = e
	return n
}

func (s *fakeBreakerStore) expire(key string, d time.Duration) {
	e, ok := s.keys[key]
	if !ok {
		return
	}
	e.expiry = time.Now().Add(d)
	s.keys[key] = e
}

func (s *fakeBreakerStore) setEx(key, val string, d time.Duration) {
	s.keys[key] = breakerEntry{val: val, expiry: time.Now().Add(d)}
}

func (s *fakeBreakerStore) del(key string) { delete(s.keys, key) }

// ——— Meili client ———

type fakeMeiliClient struct {
	mu    sync.Mutex
	calls int
	resp  gateway.SearchResponse
	err   error
}

func (c *fakeMeiliClient) Search(_ context.Context, _ string, _ gateway.SearchParams) (gateway.SearchResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.err != nil {
		return gateway.SearchResponse{}, c.err
	}
	return c.resp, nil
}

func (c *fakeMeiliClient) callCount() int { c.mu.Lock(); defer c.mu.Unlock(); return c.calls }

// ——— logger ———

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
func (l *recordingLogger) errorCount() int { l.mu.Lock(); defer l.mu.Unlock(); return len(l.errors) }

// ——— verify checker ———

type fakeVerify struct{ valid bool }

func (v fakeVerify) Valid(context.Context, string) bool { return v.valid }

// ——— test env and builder ———

type testEnv struct {
	clock           *fakeClock
	responseCache   *fakeResponseCache
	l2Store         *fakeL2Store
	rebuildProvider *fakeRebuildProvider
	flightStore     *fakeFlightStore
	breakerStore    *fakeBreakerStore
	meiliClient     *fakeMeiliClient
	logger          *recordingLogger
	verify          guard.VerifyChecker

	guardConfig guard.Config
	cfg         Config
	meili       bool
}

func newTestService(t *testing.T, opts ...func(*testEnv)) (*SearchService, *testEnv) {
	t.Helper()
	env := &testEnv{
		clock:           newFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
		l2Store:         newFakeL2Store(),
		rebuildProvider: newFakeRebuildProvider(),
		flightStore:     newFakeFlightStore(),
		breakerStore:    newFakeBreakerStore(),
		logger:          &recordingLogger{},
		guardConfig:     guard.Config{Enabled: true},
		cfg: Config{
			CacheMinutes:   10,
			DataTTL:        3600 * time.Second,
			VodTTLCap:      600 * time.Second,
			L2CacheEnabled: true,
		},
	}
	env.responseCache = newFakeResponseCache(env.clock)
	for _, o := range opts {
		o(env)
	}

	g := guard.New(func() guard.Config { return env.guardConfig }, env.verify, nil)

	var gw *gateway.MeiliGateway
	if env.meili {
		breaker := gateway.NewBreaker(env.breakerStore, gateway.BreakerConfig{Threshold: 2, Cooldown: 60 * time.Second})
		env.meiliClient = &fakeMeiliClient{err: errors.New("meili unreachable")}
		gw = gateway.NewGateway(func() gateway.Config { return gateway.Config{Enabled: true, IndexUID: "content_zh-hans"} }, breaker, env.meiliClient, env.logger)
	}

	svc := New(Deps{
		Guard:   g,
		Gateway: gw,
		L2:      l2cache.New(env.l2Store),
		Rebuild: rebuild.New(env.rebuildProvider),
		Flight:  singleflight.NewFlight(env.flightStore),
		Cache:   env.responseCache,
		Config:  func() Config { return env.cfg },
	}, WithClock(env.clock.Now))

	return svc, env
}

func asInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case string:
		var n int
		_, _ = fmt.Sscanf(x, "%d", &n)
		return n
	default:
		return 0
	}
}

func asInt64(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case string:
		var n int64
		_, _ = fmt.Sscanf(x, "%d", &n)
		return n
	default:
		return 0
	}
}

func itoa(n int) string {
	return fmt.Sprintf("%d", n)
}
