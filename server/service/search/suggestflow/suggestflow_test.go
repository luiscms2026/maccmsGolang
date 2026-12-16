package suggestflow

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/gateway"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/suggest"
)

// --- in-memory stand-ins ------------------------------------------------

// fakeRateStore reproduces rateLua's INCR + first-increment EXPIRE semantics
// with TTL expiry, so rate-window rollover is testable deterministically.
type fakeRateStore struct {
	now    func() time.Time
	counts map[string]int64
	exp    map[string]time.Time
	err    error
}

func (f *fakeRateStore) Incr(_ context.Context, key string, ttlSeconds int64) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	if f.counts == nil {
		f.counts = map[string]int64{}
		f.exp = map[string]time.Time{}
	}
	now := f.now()
	if e, ok := f.exp[key]; ok && !e.After(now) {
		delete(f.counts, key)
		delete(f.exp, key)
	}
	n := f.counts[key] + 1
	if n == 1 {
		f.exp[key] = now.Add(time.Duration(ttlSeconds) * time.Second)
	}
	f.counts[key] = n
	return n, nil
}

type errRateStore struct{}

func (errRateStore) Incr(context.Context, string, int64) (int64, error) {
	return 0, errors.New("valkey down")
}

// fakeCache records Get/Set and the last TTL written.
type fakeCache struct {
	data     map[string][]Item
	ttl      map[string]time.Duration
	getCalls int
	setCalls int
}

func (f *fakeCache) Get(_ context.Context, key string) ([]Item, bool, error) {
	f.getCalls++
	items, ok := f.data[key]
	if !ok {
		return nil, false, nil
	}
	return items, true, nil
}

func (f *fakeCache) Set(_ context.Context, key string, items []Item, ttl time.Duration) error {
	f.setCalls++
	if f.data == nil {
		f.data = map[string][]Item{}
		f.ttl = map[string]time.Duration{}
	}
	f.data[key] = items
	f.ttl[key] = ttl
	return nil
}

// fakeSource returns a fixed candidate list and counts how many times it was
// queried (the "no re-query on cache hit" assertion hook).
type fakeSource struct {
	cands []suggest.Candidate
	err   error
	calls int
}

func (f *fakeSource) Candidates(_ context.Context, _ string, _ []string, _ int) ([]suggest.Candidate, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.cands, nil
}

// fakeRows is an in-memory suggest.Provider.
type fakeRows struct {
	rows map[int8][]suggest.Row
	err  error
}

func (f *fakeRows) Rows(_ context.Context, mid int8, ids []int32) ([]suggest.Row, error) {
	if f.err != nil {
		return nil, f.err
	}
	want := map[int32]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []suggest.Row
	for _, r := range f.rows[mid] {
		if want[r.ID] {
			out = append(out, r)
		}
	}
	return out, nil
}

// --- gateway / rebuild fakes (Source tests) -----------------------------

type fakeBreakerStore struct{}

func (fakeBreakerStore) Eval(context.Context, string, []string, ...any) (int64, error) {
	return 0, nil
}
func (fakeBreakerStore) Exists(context.Context, string) (bool, error) { return false, nil }
func (fakeBreakerStore) Del(context.Context, string) error            { return nil }

type fakeMeiliClient struct {
	hits []gateway.RawHit
	err  error
}

func (f fakeMeiliClient) Search(context.Context, string, gateway.SearchParams) (gateway.SearchResponse, error) {
	if f.err != nil {
		return gateway.SearchResponse{}, f.err
	}
	return gateway.SearchResponse{Hits: f.hits}, nil
}

type fakeRebuildProvider struct {
	hits map[int8][]rebuild.Hit
	err  error
}

func (f *fakeRebuildProvider) Search(_ context.Context, mid int8, _ []string, _ []string) ([]rebuild.Hit, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.hits[mid], nil
}

func (f *fakeRebuildProvider) Rows(context.Context, int8, []int32) ([]rebuild.Row, error) {
	return nil, nil
}

// --- unit tests ---------------------------------------------------------

func newTestService(cfg Config, rate RateStore, cache Cache, src Source, rows suggest.Provider) *Service {
	return New(func() Config { return cfg }, rate, cache, src, rows, WithClock(func() time.Time {
		return time.Unix(1_700_000_000, 0)
	}))
}

func TestSuggestMinLengthGateReturnsEmptyWithoutQuery(t *testing.T) {
	src := &fakeSource{cands: []suggest.Candidate{{Mid: 1, ID: 1}}}
	svc := newTestService(Config{MinChars: 2}, nil, nil, src, &fakeRows{})

	got, err := svc.Suggest(context.Background(), Input{Wd: "a", Module: "vod"})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(got.Items) != 0 {
		t.Fatalf("Items = %v, want empty (min-length gate)", got.Items)
	}
	if src.calls != 0 {
		t.Fatalf("source queried %d times, want 0 (gate must return before candidate query)", src.calls)
	}
}

func TestSuggestEmptyWdIsValidationFailed(t *testing.T) {
	svc := newTestService(Config{}, nil, nil, &fakeSource{}, &fakeRows{})
	for _, wd := range []string{"", "   ", "\t\n"} {
		_, err := svc.Suggest(context.Background(), Input{Wd: wd})
		if !errors.Is(err, ErrValidationFailed) || Code(err) != CodeValidationFailed {
			t.Fatalf("Suggest(wd=%q) err = %v code=%q, want validation_failed", wd, err, Code(err))
		}
	}
}

func TestSuggestRateLimitExceededReturnsEmpty(t *testing.T) {
	rate := &fakeRateStore{now: func() time.Time { return time.Unix(1_700_000_000, 0) }}
	svc := newTestService(Config{RateIP: 2, RateWindowSec: 60, MinChars: 1}, rate, nil,
		&fakeSource{cands: []suggest.Candidate{{Mid: 1, ID: 1}}}, &fakeRows{rows: map[int8][]suggest.Row{
			1: {{Mid: 1, ID: 1, HitsMonth: 1, UpdatedAt: "2024-01-01 00:00:00"}},
		}})

	in := Input{Wd: "ab", Module: "vod", IP: "203.0.113.9", VisitorID: "guest-ua"}

	// Two requests within the window are allowed, the third is empty.
	for i := 0; i < 2; i++ {
		got, err := svc.Suggest(context.Background(), in)
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if len(got.Items) == 0 {
			t.Fatalf("call %d: empty items, want non-empty (under limit)", i)
		}
	}
	got, err := svc.Suggest(context.Background(), in)
	if err != nil {
		t.Fatalf("rate-limited call: %v", err)
	}
	if len(got.Items) != 0 {
		t.Fatalf("rate-limited Items = %v, want empty", got.Items)
	}
}

func TestSuggestRateLimitDisabledWhenRateIPZero(t *testing.T) {
	rate := &fakeRateStore{now: func() time.Time { return time.Unix(1_700_000_000, 0) }}
	svc := newTestService(Config{RateIP: 0, RateWindowSec: 60, MinChars: 1}, rate, nil,
		&fakeSource{cands: []suggest.Candidate{{Mid: 1, ID: 1}}}, &fakeRows{rows: map[int8][]suggest.Row{
			1: {{Mid: 1, ID: 1, HitsMonth: 1, UpdatedAt: "2024-01-01 00:00:00"}},
		}})

	for i := 0; i < 5; i++ {
		got, err := svc.Suggest(context.Background(), Input{Wd: "ab", Module: "vod", IP: "203.0.113.9"})
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if len(got.Items) == 0 {
			t.Fatalf("call %d: empty, want non-empty (rate disabled)", i)
		}
	}
	if len(rate.counts) != 0 {
		t.Fatalf("rate store was touched %v, want untouched (rate_ip=0)", rate.counts)
	}
}

func TestSuggestEmptyIPShipsRateLimit(t *testing.T) {
	rate := &fakeRateStore{now: func() time.Time { return time.Unix(1_700_000_000, 0) }}
	svc := newTestService(Config{RateIP: 1, RateWindowSec: 60, MinChars: 1}, rate, nil,
		&fakeSource{cands: []suggest.Candidate{{Mid: 1, ID: 1}}}, &fakeRows{rows: map[int8][]suggest.Row{
			1: {{Mid: 1, ID: 1, HitsMonth: 1, UpdatedAt: "2024-01-01 00:00:00"}},
		}})

	got, err := svc.Suggest(context.Background(), Input{Wd: "ab", Module: "vod"}) // IP == ""
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(got.Items) == 0 {
		t.Fatalf("empty items, want non-empty (empty IP skips rate limit)")
	}
	if len(rate.counts) != 0 {
		t.Fatalf("rate store touched for empty IP")
	}
}

func TestSuggestRateStoreFailureFailsOpen(t *testing.T) {
	svc := newTestService(Config{RateIP: 1, RateWindowSec: 60, MinChars: 1}, errRateStore{}, nil,
		&fakeSource{cands: []suggest.Candidate{{Mid: 1, ID: 1}}}, &fakeRows{rows: map[int8][]suggest.Row{
			1: {{Mid: 1, ID: 1, HitsMonth: 1, UpdatedAt: "2024-01-01 00:00:00"}},
		}})

	got, err := svc.Suggest(context.Background(), Input{Wd: "ab", Module: "vod", IP: "203.0.113.9"})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(got.Items) == 0 {
		t.Fatalf("empty items, want non-empty (limiter failure must not 500)")
	}
}

func TestSuggestCacheHitDoesNotRequery(t *testing.T) {
	cache := &fakeCache{}
	src := &fakeSource{cands: []suggest.Candidate{{Mid: 1, ID: 1}}}
	svc := newTestService(Config{MinChars: 1}, nil, cache, src, &fakeRows{rows: map[int8][]suggest.Row{
		1: {{Mid: 1, ID: 1, HitsMonth: 1, UpdatedAt: "2024-01-01 00:00:00"}},
	}})

	in := Input{Wd: "ab", Module: "vod", Lang: "zh-Hans"}
	first, err := svc.Suggest(context.Background(), in)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if src.calls != 1 {
		t.Fatalf("source calls = %d, want 1 (first query)", src.calls)
	}

	second, err := svc.Suggest(context.Background(), in)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if src.calls != 1 {
		t.Fatalf("source calls = %d, want 1 (cache hit must not re-query)", src.calls)
	}
	if !reflect.DeepEqual(first.Items, second.Items) {
		t.Fatalf("cache hit items = %v, want %v", second.Items, first.Items)
	}
}

func TestSuggestCacheTTLIsMax30CacheSec(t *testing.T) {
	for _, tc := range []struct {
		cacheSec int
		wantTTL  time.Duration
	}{
		{0, 30 * time.Second},
		{10, 30 * time.Second},
		{180, 180 * time.Second},
		{3600, 3600 * time.Second},
	} {
		cache := &fakeCache{}
		svc := newTestService(Config{MinChars: 1, CacheSec: tc.cacheSec}, nil, cache,
			&fakeSource{cands: []suggest.Candidate{{Mid: 1, ID: 1}}}, &fakeRows{rows: map[int8][]suggest.Row{
				1: {{Mid: 1, ID: 1, HitsMonth: 1, UpdatedAt: "2024-01-01 00:00:00"}},
			}})

		if _, err := svc.Suggest(context.Background(), Input{Wd: "ab", Module: "vod"}); err != nil {
			t.Fatalf("cache_sec=%d: %v", tc.cacheSec, err)
		}
		var got time.Duration
		for _, ttl := range cache.ttl {
			got = ttl
		}
		if got != tc.wantTTL {
			t.Fatalf("cache_sec=%d TTL = %v, want %v", tc.cacheSec, got, tc.wantTTL)
		}
	}
}

func TestSuggestPopularOrder(t *testing.T) {
	src := &fakeSource{cands: []suggest.Candidate{
		{Mid: 1, ID: 1}, {Mid: 1, ID: 2}, {Mid: 2, ID: 10},
	}}
	rows := &fakeRows{rows: map[int8][]suggest.Row{
		1: {
			{Mid: 1, ID: 1, HitsMonth: 10, UpdatedAt: "2024-01-01 00:00:00"},
			{Mid: 1, ID: 2, HitsMonth: 20, UpdatedAt: "2024-01-01 00:00:00"},
		},
		2: {
			{Mid: 2, ID: 10, HitsMonth: 15, UpdatedAt: "2024-01-01 00:00:00"},
		},
	}}
	svc := newTestService(Config{MinChars: 1, Order: OrderNamePopular, Limit: 10}, nil, nil, src, rows)

	got, err := svc.Suggest(context.Background(), Input{Wd: "ab", Module: "all"})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	want := []Item{{Mid: 1, ID: 2}, {Mid: 2, ID: 10}, {Mid: 1, ID: 1}} // hits 20, 15, 10
	if !reflect.DeepEqual(got.Items, want) {
		t.Fatalf("popular order = %v, want %v", got.Items, want)
	}
}

func TestSuggestIDOrder(t *testing.T) {
	src := &fakeSource{cands: []suggest.Candidate{
		{Mid: 1, ID: 1}, {Mid: 1, ID: 2}, {Mid: 2, ID: 10},
	}}
	rows := &fakeRows{rows: map[int8][]suggest.Row{
		1: {
			{Mid: 1, ID: 1, HitsMonth: 99, UpdatedAt: "2024-01-01 00:00:00"},
			{Mid: 1, ID: 2, HitsMonth: 1, UpdatedAt: "2024-01-01 00:00:00"},
		},
		2: {
			{Mid: 2, ID: 10, HitsMonth: 50, UpdatedAt: "2024-01-01 00:00:00"},
		},
	}}
	svc := newTestService(Config{MinChars: 1, Order: OrderNameID, Limit: 10}, nil, nil, src, rows)

	got, err := svc.Suggest(context.Background(), Input{Wd: "ab", Module: "all"})
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	want := []Item{{Mid: 2, ID: 10}, {Mid: 1, ID: 2}, {Mid: 1, ID: 1}} // id DESC, mid ASC
	if !reflect.DeepEqual(got.Items, want) {
		t.Fatalf("id order = %v, want %v", got.Items, want)
	}
}

func TestSuggestModuleResolution(t *testing.T) {
	var gotModules []string
	svc := New(func() Config { return Config{MinChars: 1} }, nil, nil,
		SourceFunc(func(_ context.Context, _ string, modules []string, _ int) ([]suggest.Candidate, error) {
			gotModules = modules
			return nil, nil
		}),
		&fakeRows{})

	if _, err := svc.Suggest(context.Background(), Input{Wd: "ab", Module: "all"}); err != nil {
		t.Fatalf("all: %v", err)
	}
	if !reflect.DeepEqual(gotModules, rebuild.Modules) {
		t.Fatalf("module=all modules = %v, want %v", gotModules, rebuild.Modules)
	}

	if _, err := svc.Suggest(context.Background(), Input{Wd: "ab", Module: "vod"}); err != nil {
		t.Fatalf("vod: %v", err)
	}
	if !reflect.DeepEqual(gotModules, []string{"vod"}) {
		t.Fatalf("module=vod modules = %v, want [vod]", gotModules)
	}
}

func TestSuggestSourceFallbackToRebuild(t *testing.T) {
	// gateway=nil forces the rebuild LIKE path.
	src := NewMeiliOrRebuildSource(nil, rebuild.New(&fakeRebuildProvider{
		hits: map[int8][]rebuild.Hit{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 3, UpdatedAt: time.Unix(1_700_000_000, 0), Status: 1}},
		},
	}), nil)

	got, err := src.Candidates(context.Background(), "ab", []string{"vod"}, 10)
	if err != nil {
		t.Fatalf("Candidates: %v", err)
	}
	if want := []suggest.Candidate{{Mid: rebuild.MIDVod, ID: 3}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Candidates = %v, want %v", got, want)
	}
}

func TestSuggestSourceUnknownModuleYieldsEmpty(t *testing.T) {
	src := NewMeiliOrRebuildSource(nil, rebuild.New(&fakeRebuildProvider{hits: map[int8][]rebuild.Hit{}}), nil)

	got, err := src.Candidates(context.Background(), "ab", []string{"foo"}, 10)
	if err != nil {
		t.Fatalf("Candidates: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("Candidates = %v, want empty (unknown module)", got)
	}
}

func TestSuggestSourceMeiliHitSkipsRebuild(t *testing.T) {
	gw := gateway.NewGateway(
		func() gateway.Config { return gateway.Config{Enabled: true, IndexUID: "content_zh-Hans"} },
		gateway.NewBreaker(fakeBreakerStore{}, gateway.BreakerConfig{Threshold: 3, Cooldown: time.Minute}),
		fakeMeiliClient{hits: []gateway.RawHit{{Mid: 1, Rid: 7}}},
		nil,
	)
	src := NewMeiliOrRebuildSource(gw, rebuild.New(&fakeRebuildProvider{hits: map[int8][]rebuild.Hit{}}), nil)

	got, err := src.Candidates(context.Background(), "ab", []string{"vod"}, 10)
	if err != nil {
		t.Fatalf("Candidates: %v", err)
	}
	if want := []suggest.Candidate{{Mid: 1, ID: 7}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Candidates = %v, want %v (Meili hit)", got, want)
	}
}

// SourceFunc adapts a function to the Source interface (test convenience).
type SourceFunc func(ctx context.Context, wd string, modules []string, limit int) ([]suggest.Candidate, error)

func (f SourceFunc) Candidates(ctx context.Context, wd string, modules []string, limit int) ([]suggest.Candidate, error) {
	return f(ctx, wd, modules, limit)
}
