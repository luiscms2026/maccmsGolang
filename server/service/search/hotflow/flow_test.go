package hotflow

import (
	"context"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hot"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/singleflight"
)

// --- in-memory stubs (synthetic values only) ---

// memRepo implements hot.Repository in memory.
type memRepo struct {
	rows  []hot.LogRow
	items []string

	gotSince *time.Time
	logCalls atomic.Int64
}

func (m *memRepo) LogRows(_ context.Context, since time.Time) ([]hot.LogRow, error) {
	m.logCalls.Add(1)
	if m.gotSince != nil {
		*m.gotSince = since
	}
	return append([]hot.LogRow(nil), m.rows...), nil
}

func (m *memRepo) ConfigHotWords(context.Context) ([]string, error) {
	return append([]string(nil), m.items...), nil
}

// gatedRepo blocks LogRows until release is closed, so the single-flight test
// can hold the winner inside its aggregation while the rest become waiters.
type gatedRepo struct {
	rows    []hot.LogRow
	release chan struct{}
	calls   atomic.Int64
}

func (g *gatedRepo) LogRows(_ context.Context, _ time.Time) ([]hot.LogRow, error) {
	g.calls.Add(1)
	<-g.release
	return append([]hot.LogRow(nil), g.rows...), nil
}

func (g *gatedRepo) ConfigHotWords(context.Context) ([]string, error) { return nil, nil }

// cacheEntry is one versioned cache slot.
type cacheEntry struct {
	items []hot.HotWord
	ttl   time.Duration
	at    time.Time
}

// memCache implements Cache in memory with a search_hot domain version: a
// version bump (Invalidate) makes every previously written key unreachable,
// mirroring CacheKey::bumpDomain('search_hot').
type memCache struct {
	mu      sync.Mutex
	version int
	data    map[string]cacheEntry
	putTTLs map[string]time.Duration
	puts    atomic.Int64
	gets    atomic.Int64
	invals  atomic.Int64
}

func newMemCache() *memCache {
	return &memCache{data: make(map[string]cacheEntry), putTTLs: make(map[string]time.Duration)}
}

func (m *memCache) vkey(key string) string {
	return "v" + strconv.Itoa(m.version) + ":" + key
}

func (m *memCache) Get(_ context.Context, key string) ([]hot.HotWord, bool, error) {
	m.gets.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.data[m.vkey(key)]
	if !ok {
		return nil, false, nil
	}
	if e.ttl > 0 && time.Since(e.at) > e.ttl {
		return nil, false, nil
	}
	return append([]hot.HotWord(nil), e.items...), true, nil
}

func (m *memCache) Put(_ context.Context, key string, items []hot.HotWord, ttl time.Duration) error {
	m.puts.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	vk := m.vkey(key)
	m.data[vk] = cacheEntry{items: append([]hot.HotWord(nil), items...), ttl: ttl, at: time.Now()}
	m.putTTLs[key] = ttl
	return nil
}

func (m *memCache) Invalidate(context.Context) error {
	m.invals.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.version++
	return nil
}

// memStore implements singleflight.Store in memory (the lock boundary).
type memStore struct {
	mu   sync.Mutex
	data map[string]storeEntry
}

type storeEntry struct {
	value string
	ttl   time.Duration
	at    time.Time
}

func newMemStore() *memStore {
	return &memStore{data: make(map[string]storeEntry)}
}

func (m *memStore) get(key string) (storeEntry, bool) {
	e, ok := m.data[key]
	if !ok {
		return storeEntry{}, false
	}
	if e.ttl > 0 && time.Since(e.at) > e.ttl {
		delete(m.data, key)
		return storeEntry{}, false
	}
	return e, true
}

func (m *memStore) SetNX(_ context.Context, key, value string, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.get(key); ok {
		return false, nil
	}
	m.data[key] = storeEntry{value: value, ttl: ttl, at: time.Now()}
	return true, nil
}

func (m *memStore) Set(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = storeEntry{value: value, ttl: ttl, at: time.Now()}
	return nil
}

func (m *memStore) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.get(key)
	if !ok {
		return "", false, nil
	}
	return e.value, true, nil
}

func (m *memStore) Exists(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.get(key)
	return ok, nil
}

func (m *memStore) Type(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.get(key); ok {
		return "string", nil
	}
	return "none", nil
}

func (m *memStore) CompareAndDelete(_ context.Context, key, expected string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.get(key)
	if !ok || e.value != expected {
		return false, nil
	}
	delete(m.data, key)
	return true, nil
}

func (m *memStore) Del(_ context.Context, keys ...string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, k := range keys {
		if _, ok := m.get(k); ok {
			delete(m.data, k)
			n++
		}
	}
	return n, nil
}

// --- test helpers ---

func testNow() time.Time {
	return time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
}

func newFlow(repo hot.Repository, cfg Config, cache Cache, store singleflight.Store) *Flow {
	return New(repo, func() Config { return cfg }, cache, store, WithClock(testNow))
}

// --- tests ---

func TestHotDisabledReturnsSearchDisabled(t *testing.T) {
	repo := &memRepo{rows: []hot.LogRow{{Keyword: "x", CreatedAt: testNow()}}}
	f := newFlow(repo, Config{Enabled: false}, newMemCache(), newMemStore())

	_, err := f.Hot(context.Background(), 15, 30)
	if Code(err) != CodeSearchDisabled {
		t.Fatalf("Hot() code = %q, want %q", Code(err), CodeSearchDisabled)
	}
	if repo.logCalls.Load() != 0 {
		t.Fatalf("LogRows called %d times when disabled, want 0", repo.logCalls.Load())
	}
}

func TestHotAggregatesCountsAndMergesConfigItems(t *testing.T) {
	repo := &memRepo{
		rows: []hot.LogRow{
			{Keyword: "alpha", CreatedAt: testNow()},
			{Keyword: "beta", CreatedAt: testNow().Add(-time.Hour)},
			{Keyword: "alpha", CreatedAt: testNow().Add(-2 * time.Hour)},
			{Keyword: "gamma", CreatedAt: testNow().Add(-3 * time.Hour)},
			{Keyword: "alpha", CreatedAt: testNow().Add(-4 * time.Hour)},
		},
		items: []string{"站长词，另一个词"},
	}
	f := newFlow(repo, Config{Enabled: true, HotCacheSec: 3600}, newMemCache(), newMemStore())

	got, err := f.Hot(context.Background(), 10, 30)
	if err != nil {
		t.Fatalf("Hot() error = %v", err)
	}
	wantItems := []hot.HotWord{{Keyword: "alpha", Count: 3}, {Keyword: "beta", Count: 1}, {Keyword: "gamma", Count: 1}}
	if !reflect.DeepEqual(got.Items, wantItems) {
		t.Fatalf("Hot().Items = %#v, want %#v", got.Items, wantItems)
	}
	wantConfig := []hot.HotWord{{Keyword: "站长词", Count: 0}, {Keyword: "另一个词", Count: 0}}
	if !reflect.DeepEqual(got.ConfigItems, wantConfig) {
		t.Fatalf("Hot().ConfigItems = %#v, want %#v", got.ConfigItems, wantConfig)
	}
}

func TestHotTiebreakLexical(t *testing.T) {
	repo := &memRepo{rows: []hot.LogRow{
		{Keyword: "zzz", CreatedAt: testNow()},
		{Keyword: "aaa", CreatedAt: testNow().Add(-time.Hour)},
		{Keyword: "mmm", CreatedAt: testNow().Add(-2 * time.Hour)},
	}}
	f := newFlow(repo, Config{Enabled: true}, newMemCache(), newMemStore())

	got, err := f.Hot(context.Background(), 10, 30)
	if err != nil {
		t.Fatalf("Hot() error = %v", err)
	}
	want := []hot.HotWord{{Keyword: "aaa", Count: 1}, {Keyword: "mmm", Count: 1}, {Keyword: "zzz", Count: 1}}
	if !reflect.DeepEqual(got.Items, want) {
		t.Fatalf("Hot().Items = %#v, want %#v", got.Items, want)
	}
}

func TestHotClampsLimitAndDaysBelowOne(t *testing.T) {
	var gotSince time.Time
	repo := &memRepo{
		rows: []hot.LogRow{
			{Keyword: "a", CreatedAt: testNow()},
			{Keyword: "b", CreatedAt: testNow().Add(-time.Hour)},
		},
		gotSince: &gotSince,
	}
	f := newFlow(repo, Config{Enabled: true}, newMemCache(), newMemStore())

	// limit=0 -> clamp to 1 (only one item); days=-5 -> clamp to 1 day window.
	got, err := f.Hot(context.Background(), 0, -5)
	if err != nil {
		t.Fatalf("Hot() error = %v", err)
	}
	if len(got.Items) != 1 {
		t.Fatalf("Hot().Items len = %d, want 1 (limit clamped to 1)", len(got.Items))
	}
	if want := testNow().Add(-24 * time.Hour); !gotSince.Equal(want) {
		t.Fatalf("LogRows since = %v, want %v (days clamped to 1)", gotSince, want)
	}
}

func TestConfigItemsNotGatedBySwitch(t *testing.T) {
	repo := &memRepo{items: []string{"手工词，热词"}}
	f := newFlow(repo, Config{Enabled: false}, newMemCache(), newMemStore())

	got, err := f.ConfigItems(context.Background())
	if err != nil {
		t.Fatalf("ConfigItems() error = %v", err)
	}
	want := []hot.HotWord{{Keyword: "手工词", Count: 0}, {Keyword: "热词", Count: 0}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ConfigItems() = %#v, want %#v", got, want)
	}
}

func TestCacheHitDoesNotReaggregate(t *testing.T) {
	repo := &memRepo{rows: []hot.LogRow{{Keyword: "cached", CreatedAt: testNow()}}}
	cache := newMemCache()
	f := newFlow(repo, Config{Enabled: true}, cache, newMemStore())

	first, err := f.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("first Hot() error = %v", err)
	}
	if repo.logCalls.Load() != 1 {
		t.Fatalf("LogRows calls after first = %d, want 1", repo.logCalls.Load())
	}

	second, err := f.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("second Hot() error = %v", err)
	}
	if repo.logCalls.Load() != 1 {
		t.Fatalf("LogRows calls after cached second = %d, want 1 (cache hit)", repo.logCalls.Load())
	}
	if !reflect.DeepEqual(first.Items, second.Items) {
		t.Fatalf("cached result differs: first=%#v second=%#v", first.Items, second.Items)
	}
}

func TestInvalidationAllowsReadingNewValue(t *testing.T) {
	repo := &memRepo{rows: []hot.LogRow{{Keyword: "old", CreatedAt: testNow()}}}
	cache := newMemCache()
	f := newFlow(repo, Config{Enabled: true}, cache, newMemStore())

	first, err := f.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("first Hot() error = %v", err)
	}
	if !reflect.DeepEqual(first.Items, []hot.HotWord{{Keyword: "old", Count: 1}}) {
		t.Fatalf("first items = %#v", first.Items)
	}

	// New data lands in the log; the cache still serves the stale value.
	repo.rows = []hot.LogRow{{Keyword: "new", CreatedAt: testNow()}, {Keyword: "new", CreatedAt: testNow().Add(-time.Hour)}}
	second, err := f.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("second Hot() error = %v", err)
	}
	if !reflect.DeepEqual(second.Items, first.Items) {
		t.Fatalf("pre-invalidation items = %#v, want stale %#v", second.Items, first.Items)
	}

	// Invalidate (refreshHotWords bumps the search_hot domain), then re-read.
	if err := cache.Invalidate(context.Background()); err != nil {
		t.Fatalf("Invalidate() error = %v", err)
	}
	third, err := f.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("third Hot() error = %v", err)
	}
	want := []hot.HotWord{{Keyword: "new", Count: 2}}
	if !reflect.DeepEqual(third.Items, want) {
		t.Fatalf("post-invalidation items = %#v, want %#v", third.Items, want)
	}
	if repo.logCalls.Load() != 2 {
		t.Fatalf("LogRows calls = %d, want 2 (1st + post-invalidation)", repo.logCalls.Load())
	}
}

func TestHotCacheSecondsClampedToMinimum(t *testing.T) {
	repo := &memRepo{rows: []hot.LogRow{{Keyword: "x", CreatedAt: testNow()}}}

	for _, tc := range []struct {
		name    string
		sec     int
		wantTTL time.Duration
	}{
		{"absent_zero_clamps_to_3600", 0, 3600 * time.Second},
		{"negative_clamps_to_3600", -5, 3600 * time.Second},
		{"below_min_clamps_to_3600", 600, 3600 * time.Second},
		{"above_min_kept", 7200, 7200 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := newMemCache()
			f := newFlow(repo, Config{Enabled: true, HotCacheSec: tc.sec}, cache, newMemStore())
			if _, err := f.Hot(context.Background(), 15, 30); err != nil {
				t.Fatalf("Hot() error = %v", err)
			}
			if got := cache.putTTLs["search_hot:15:30"]; got != tc.wantTTL {
				t.Fatalf("cache TTL = %v, want %v", got, tc.wantTTL)
			}
		})
	}
}

func TestSingleflightPreventsStampede(t *testing.T) {
	repo := &gatedRepo{
		rows:    []hot.LogRow{{Keyword: "hot", CreatedAt: testNow()}},
		release: make(chan struct{}),
	}
	cache := newMemCache()
	f := New(repo, func() Config { return Config{Enabled: true} }, cache, newMemStore(),
		WithClock(testNow), WithWait(2*time.Second), WithPoll(time.Millisecond))

	const n = 8
	var wg sync.WaitGroup
	results := make([]hot.Result, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.Hot(context.Background(), 15, 30)
		}(i)
	}

	// Let the winner enter (and block inside) its aggregation while holding
	// the lock; the rest become waiters.
	time.Sleep(100 * time.Millisecond)
	close(repo.release)
	wg.Wait()

	if got := repo.calls.Load(); got != 1 {
		t.Fatalf("LogRows calls across %d concurrent cold requests = %d, want 1 (single-flight)", n, got)
	}
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("request %d error = %v", i, errs[i])
		}
		want := []hot.HotWord{{Keyword: "hot", Count: 1}}
		if !reflect.DeepEqual(results[i].Items, want) {
			t.Fatalf("request %d items = %#v, want %#v", i, results[i].Items, want)
		}
	}
}

func TestWaiterSelfComputesWhenLockHeldTooLong(t *testing.T) {
	repo := &memRepo{rows: []hot.LogRow{{Keyword: "self", CreatedAt: testNow()}}}
	cache := newMemCache()
	store := newMemStore()

	// Pre-hold the lock as if another process is stuck computing.
	lock := singleflight.New(store)
	state, token, err := lock.Acquire(context.Background(), lockKey(15, 30), HotLockTTL)
	if err != nil || state != singleflight.Acquired || token == "" {
		t.Fatalf("pre-acquire state=%v token=%q err=%v", state, token, err)
	}

	f := New(repo, func() Config { return Config{Enabled: true} }, cache, store,
		WithClock(testNow), WithWait(50*time.Millisecond), WithPoll(time.Millisecond))

	got, err := f.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("Hot() error = %v", err)
	}
	// The hot flow never 429s: a waiter that times out self-computes once.
	want := []hot.HotWord{{Keyword: "self", Count: 1}}
	if !reflect.DeepEqual(got.Items, want) {
		t.Fatalf("Hot().Items = %#v, want %#v", got.Items, want)
	}
	if repo.logCalls.Load() != 1 {
		t.Fatalf("LogRows calls = %d, want 1 (self-compute)", repo.logCalls.Load())
	}
}

func TestCacheGetErrorTreatedAsMiss(t *testing.T) {
	repo := &memRepo{rows: []hot.LogRow{{Keyword: "x", CreatedAt: testNow()}}}
	f := New(repo, func() Config { return Config{Enabled: true} }, errCache{}, newMemStore(), WithClock(testNow))

	got, err := f.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("Hot() error = %v", err)
	}
	if !reflect.DeepEqual(got.Items, []hot.HotWord{{Keyword: "x", Count: 1}}) {
		t.Fatalf("items = %#v", got.Items)
	}
}

func TestCachePutErrorIsNonFatal(t *testing.T) {
	repo := &memRepo{rows: []hot.LogRow{{Keyword: "x", CreatedAt: testNow()}}}
	f := New(repo, func() Config { return Config{Enabled: true} }, putErrCache{}, newMemStore(), WithClock(testNow))

	got, err := f.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("Hot() error = %v", err)
	}
	if !reflect.DeepEqual(got.Items, []hot.HotWord{{Keyword: "x", Count: 1}}) {
		t.Fatalf("items = %#v", got.Items)
	}
}

func TestNilDependenciesDegradeSafely(t *testing.T) {
	// A flow with a nil config disables search (403); with a nil cache it
	// always misses but still returns correct results.
	repo := &memRepo{rows: []hot.LogRow{{Keyword: "x", CreatedAt: testNow()}}}
	f := New(repo, nil, nil, nil, WithClock(testNow))

	if _, err := f.Hot(context.Background(), 15, 30); Code(err) != CodeSearchDisabled {
		t.Fatalf("nil-config Hot() code = %q, want %q", Code(err), CodeSearchDisabled)
	}

	f2 := New(repo, func() Config { return Config{Enabled: true} }, nil, nil, WithClock(testNow))
	got, err := f2.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("nil-cache Hot() error = %v", err)
	}
	if !reflect.DeepEqual(got.Items, []hot.HotWord{{Keyword: "x", Count: 1}}) {
		t.Fatalf("nil-cache items = %#v", got.Items)
	}
}

// errCache always fails Get (treated as a miss).
type errCache struct{}

func (errCache) Get(context.Context, string) ([]hot.HotWord, bool, error) {
	return nil, false, context.Canceled
}

func (errCache) Put(context.Context, string, []hot.HotWord, time.Duration) error { return nil }

func (errCache) Invalidate(context.Context) error { return nil }

// putErrCache always fails Put (non-fatal), Get always misses.
type putErrCache struct{}

func (putErrCache) Get(context.Context, string) ([]hot.HotWord, bool, error) {
	return nil, false, nil
}

func (putErrCache) Put(context.Context, string, []hot.HotWord, time.Duration) error {
	return context.Canceled
}

func (putErrCache) Invalidate(context.Context) error { return nil }
