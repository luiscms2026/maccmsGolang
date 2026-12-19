package dashboardrefresh

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

// memCache is an in-memory Cache for tests: it records the value + TTL of every
// Set so tests can assert the fail-closed snapshot writes and the fresh/last
// TTL contract (10800s vs 0 = no expiry). SetErr makes Set fail.
type memCache struct {
	mu      sync.Mutex
	entries map[string]memEntry
	fail    bool
}

type memEntry struct {
	value string
	ttl   time.Duration
}

func newMemCache() *memCache {
	return &memCache{entries: map[string]memEntry{}}
}

func (c *memCache) Set(_ context.Context, key, value string, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail {
		return errors.New("cache write failed")
	}
	c.entries[key] = memEntry{value: value, ttl: ttl}
	return nil
}

func (c *memCache) get(key string) (memEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	return e, ok
}

func (c *memCache) setFail(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fail = v
}

// fixedClock returns a clock pinned to 2026-01-20 15:04:05 (local), so the
// trends window is 2025-12-21 .. 2026-01-20.
func fixedClock() func() time.Time {
	t, _ := time.Parse("2006-01-02 15:04:05", "2026-01-20 15:04:05")
	return func() time.Time { return t }
}

// fixedToday is the "Y-m-d" of fixedClock.
const fixedToday = "2026-01-20"

func newTestService(store Store, cache Cache, cfg func(*Config)) *Service {
	c := Config{Store: store, Cache: cache, Now: fixedClock()}
	if cfg != nil {
		cfg(&c)
	}
	return New(c)
}

func TestRefreshSummaryWritesBothSnapshotsWithCorrectShape(t *testing.T) {
	store := NewMemoryStore()
	for _, tbl := range summaryContentTables {
		store.SeedContent(tbl, int64(1000+len(tbl)))
	}
	store.SeedUserTotal(5000)
	store.SeedUserOnDay(fixedToday, 12)
	store.SeedCollectRunning(2)

	cache := newMemCache()
	svc := newTestService(store, cache, nil)

	summary, err := svc.RefreshSummary(context.Background())
	if err != nil {
		t.Fatalf("RefreshSummary: %v", err)
	}
	if summary.GeneratedAt == "" {
		t.Fatal("generated_at is empty")
	}
	if summary.ContentCounts["vod"].Value != 1003 || !summary.ContentCounts["vod"].Available {
		t.Fatalf("content_counts.vod = %+v", summary.ContentCounts["vod"])
	}
	if summary.Member.Total.Value != 5000 || summary.Member.NewToday.Value != 12 {
		t.Fatalf("member = %+v", summary.Member)
	}
	if summary.CollectRunning.Value != 2 {
		t.Fatalf("collect_running = %+v", summary.CollectRunning)
	}
	// Probes are nil: degraded to unavailable, never fabricated.
	if summary.QueueBacklog.Available || summary.QueueBacklog.Connections != nil {
		t.Fatalf("queue_backlog = %+v, want unavailable", summary.QueueBacklog)
	}
	if m, ok := summary.Meili["available"]; !ok || m != false {
		t.Fatalf("meili = %+v, want available=false", summary.Meili)
	}
	if summary.ObjectStorage.Available {
		t.Fatalf("object_storage = %+v, want unavailable", summary.ObjectStorage)
	}

	fresh, ok := cache.get(SummaryFreshKey)
	if !ok {
		t.Fatal("summary fresh snapshot not written")
	}
	if fresh.ttl != FreshTTL {
		t.Fatalf("fresh ttl = %v, want %v", fresh.ttl, FreshTTL)
	}
	last, ok := cache.get(SummaryLastKey)
	if !ok {
		t.Fatal("summary last snapshot not written")
	}
	if last.ttl != 0 {
		t.Fatalf("last ttl = %v, want 0 (no expiry)", last.ttl)
	}
	if fresh.value != last.value {
		t.Fatal("fresh and last snapshots differ")
	}

	// The written JSON must carry null (not 0) for the unavailable fields.
	var raw map[string]any
	if err := json.Unmarshal([]byte(fresh.value), &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	os := raw["object_storage"].(map[string]any)
	if os["available"] != false || os["object_count"] != nil || os["bytes"] != nil || os["approximate"] != nil {
		t.Fatalf("object_storage JSON = %v", os)
	}
}

func TestRefreshTrendsWritesBothSnapshots(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUserTotal(5000)
	store.SeedUserActive(4800)
	store.SeedUserOnDay("2026-01-19", 3)
	store.SeedUserOnDay(fixedToday, 4)
	store.SeedPaymentOnDay(fixedToday, 1234.5)
	store.SeedContentOnDay("vod", fixedToday, 10)
	store.SeedContentOnDay("art", "2026-01-19", 7)
	store.SeedMetricSeries("http_request", fixedToday, 99)
	store.SeedMetricMax("host_cpu_percent", fixedToday, 42.5)

	cache := newMemCache()
	svc := newTestService(store, cache, nil)

	trends, err := svc.RefreshTrends(context.Background())
	if err != nil {
		t.Fatalf("RefreshTrends: %v", err)
	}
	if trends.WindowDays != WindowDays {
		t.Fatalf("window_days = %d", trends.WindowDays)
	}
	if !trends.Users.Available || *trends.Users.Total != 5000 || *trends.Users.Active != 4800 {
		t.Fatalf("users = %+v", trends.Users)
	}
	// today_change_percent: (4-3)/3*100 = 33.33.
	if !trends.Registrations.Available || *trends.Registrations.TodayChangePercent != 33.33 {
		t.Fatalf("registrations = %+v", trends.Registrations)
	}
	if len(trends.Registrations.Daily) != WindowDays {
		t.Fatalf("registrations daily len = %d", len(trends.Registrations.Daily))
	}
	// today_amount = "1234.50" (two decimals).
	if !trends.Payments.Available || *trends.Payments.TodayAmount != "1234.50" {
		t.Fatalf("payments = %+v", trends.Payments)
	}
	// content_added: vod today=10, art today=0 (seeded only 01-19), manga today=0.
	if !trends.ContentAdded.Available || trends.ContentAdded.Vod[WindowDays-1].Count != 10 {
		t.Fatalf("content_added = %+v", trends.ContentAdded)
	}
	if trends.ContentAdded.Art[WindowDays-1].Count != 0 {
		t.Fatalf("content_added.art today = %d, want 0", trends.ContentAdded.Art[WindowDays-1].Count)
	}
	// traffic: today http_request=99, yesterday null (not 0).
	if !trends.Traffic.Available {
		t.Fatalf("traffic = %+v", trends.Traffic)
	}
	if *trends.Traffic.Daily[WindowDays-1].HTTPRequest != 99 {
		t.Fatalf("traffic today http_request = %v", trends.Traffic.Daily[WindowDays-1].HTTPRequest)
	}
	if trends.Traffic.Daily[WindowDays-2].HTTPRequest != nil {
		t.Fatalf("traffic yesterday http_request = %v, want nil", trends.Traffic.Daily[WindowDays-2].HTTPRequest)
	}
	// resource_peaks: today host_cpu_percent=42.5.
	if !trends.ResourcePeaks.Available || *trends.ResourcePeaks.Daily[WindowDays-1].HostCPUPercent != 42.5 {
		t.Fatalf("resource_peaks = %+v", trends.ResourcePeaks)
	}

	if _, ok := cache.get(TrendsFreshKey); !ok {
		t.Fatal("trends fresh snapshot not written")
	}
	if _, ok := cache.get(TrendsLastKey); !ok {
		t.Fatal("trends last snapshot not written")
	}
}

func TestRefreshWritesAllFourSnapshots(t *testing.T) {
	store := NewMemoryStore()
	cache := newMemCache()
	svc := newTestService(store, cache, nil)

	res, err := svc.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if res.GeneratedAt == "" {
		t.Fatal("generated_at empty")
	}
	for _, k := range []string{SummaryFreshKey, SummaryLastKey, TrendsFreshKey, TrendsLastKey} {
		if _, ok := cache.get(k); !ok {
			t.Fatalf("snapshot %s not written", k)
		}
	}
}

func TestSummaryCoreMetricFailureFailsClosed(t *testing.T) {
	cases := []struct {
		name   string
		method string
	}{
		{"content_count", "ContentCount"},
		{"member_total", "MemberTotal"},
		{"member_new_today", "MemberNewToday"},
		{"collect_running", "CollectRunning"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := NewMemoryStore()
			for _, tbl := range summaryContentTables {
				store.SeedContent(tbl, 1)
			}
			store.SeedUserTotal(1)
			store.SeedUserOnDay(fixedToday, 1)
			store.SeedCollectRunning(0)
			store.Fail(tc.method, errors.New("db down"))

			cache := newMemCache()
			svc := newTestService(store, cache, nil)

			if _, err := svc.RefreshSummary(context.Background()); err == nil {
				t.Fatalf("RefreshSummary with %s failure: want error, got nil", tc.method)
			}
			if _, ok := cache.get(SummaryFreshKey); ok {
				t.Fatal("a partial summary snapshot was written despite the failure")
			}
			if _, ok := cache.get(SummaryLastKey); ok {
				t.Fatal("a partial summary snapshot was written despite the failure")
			}
		})
	}
}

func TestProbeFailuresDegradeButDoNotFailRefresh(t *testing.T) {
	store := NewMemoryStore()
	store.SeedContent("vod", 5)
	store.SeedUserTotal(1)
	store.SeedCollectRunning(0)

	backlog := &fakeBacklog{err: errors.New("valkey down")}
	meili := &fakeMeili{err: errors.New("meili down")}
	object := &fakeObjectStorage{err: errors.New("s3 down")}

	cache := newMemCache()
	svc := newTestService(store, cache, func(c *Config) {
		c.Backlog = backlog
		c.Meili = meili
		c.ObjectStorage = object
	})

	summary, err := svc.RefreshSummary(context.Background())
	if err != nil {
		t.Fatalf("RefreshSummary with failing probes: %v", err)
	}
	if summary.QueueBacklog.Available {
		t.Fatalf("queue_backlog = %+v, want unavailable", summary.QueueBacklog)
	}
	if v := summary.Meili["available"]; v != false {
		t.Fatalf("meili = %+v, want available=false", summary.Meili)
	}
	if summary.ObjectStorage.Available {
		t.Fatalf("object_storage = %+v, want unavailable", summary.ObjectStorage)
	}
	// The core DB metrics are still real and the snapshot is still written.
	if summary.ContentCounts["vod"].Value != 5 {
		t.Fatalf("content_counts.vod = %+v", summary.ContentCounts["vod"])
	}
	if _, ok := cache.get(SummaryFreshKey); !ok {
		t.Fatal("summary snapshot not written despite probe failures")
	}
}

func TestCacheWriteFailureFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	cache := newMemCache()
	cache.setFail(true)
	svc := newTestService(store, cache, nil)

	if _, err := svc.RefreshSummary(context.Background()); err == nil {
		t.Fatal("RefreshSummary with failing cache: want error, got nil")
	}
	if _, err := svc.Refresh(context.Background()); err == nil {
		t.Fatal("Refresh with failing cache: want error, got nil")
	}
}

func TestNilCacheFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	svc := newTestService(store, nil, nil)

	if _, err := svc.RefreshSummary(context.Background()); err == nil {
		t.Fatal("RefreshSummary with nil cache: want error, got nil")
	}
}

func TestTrendsBlockDegradesIndependently(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUserTotal(5000)
	store.SeedUserActive(4800)
	store.Fail("RegistrationsByDay", errors.New("db down"))

	cache := newMemCache()
	svc := newTestService(store, cache, nil)

	trends, err := svc.RefreshTrends(context.Background())
	if err != nil {
		t.Fatalf("RefreshTrends: %v", err)
	}
	// The failing block is degraded, the others are still computed.
	if trends.Registrations.Available {
		t.Fatalf("registrations = %+v, want unavailable", trends.Registrations)
	}
	if trends.Registrations.TodayChangePercent != nil || len(trends.Registrations.Daily) != 0 {
		t.Fatalf("registrations degraded block must collapse to {available:false}: %+v", trends.Registrations)
	}
	if !trends.Users.Available || *trends.Users.Total != 5000 {
		t.Fatalf("users = %+v, want computed", trends.Users)
	}
	if _, ok := cache.get(TrendsFreshKey); !ok {
		t.Fatal("trends snapshot not written despite one degraded block")
	}
}

func TestTodayChangePercentRounding(t *testing.T) {
	cases := []struct {
		yesterday, today int64
		want             float64
	}{
		{3, 4, 33.33},
		{3, 1, -66.67},
		{7, 8, 14.29},
	}
	for _, tc := range cases {
		store := NewMemoryStore()
		store.SeedUserOnDay("2026-01-19", tc.yesterday)
		store.SeedUserOnDay(fixedToday, tc.today)
		cache := newMemCache()
		svc := newTestService(store, cache, nil)

		trends, err := svc.RefreshTrends(context.Background())
		if err != nil {
			t.Fatalf("RefreshTrends: %v", err)
		}
		if got := *trends.Registrations.TodayChangePercent; got != tc.want {
			t.Fatalf("yesterday=%d today=%d: today_change_percent = %v, want %v", tc.yesterday, tc.today, got, tc.want)
		}
	}
}

func TestTodayChangePercentZeroWhenYesterdayZero(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUserOnDay(fixedToday, 5)
	cache := newMemCache()
	svc := newTestService(store, cache, nil)

	trends, err := svc.RefreshTrends(context.Background())
	if err != nil {
		t.Fatalf("RefreshTrends: %v", err)
	}
	if got := *trends.Registrations.TodayChangePercent; got != 0.0 {
		t.Fatalf("today_change_percent = %v, want 0.0", got)
	}
}

// fakeBacklog / fakeMeili / fakeObjectStorage are synthetic probes for the
// degradation and success paths.
type fakeBacklog struct {
	conns map[string]map[string]int
	err   error
}

func (f *fakeBacklog) Collect(context.Context) (map[string]map[string]int, error) {
	return f.conns, f.err
}

type fakeMeili struct {
	status map[string]any
	err    error
}

func (f *fakeMeili) Status(context.Context) (map[string]any, error) { return f.status, f.err }

type fakeObjectStorage struct {
	usage ObjectStorageUsage
	err   error
}

func (f *fakeObjectStorage) Collect(context.Context) (ObjectStorageUsage, error) {
	return f.usage, f.err
}

func TestProbeSuccessMergesRealValues(t *testing.T) {
	store := NewMemoryStore()
	store.SeedContent("vod", 1)
	store.SeedUserTotal(1)
	store.SeedCollectRunning(0)

	cache := newMemCache()
	svc := newTestService(store, cache, func(c *Config) {
		c.Backlog = &fakeBacklog{conns: map[string]map[string]int{"redis": {"buffer.flush": 3}}}
		c.Meili = &fakeMeili{status: map[string]any{"enabled": true, "index_uid": "content_zh-hans"}}
		c.ObjectStorage = &fakeObjectStorage{usage: ObjectStorageUsage{ObjectCount: 8000, Bytes: 123, Approximate: false}}
	})

	summary, err := svc.RefreshSummary(context.Background())
	if err != nil {
		t.Fatalf("RefreshSummary: %v", err)
	}
	if !summary.QueueBacklog.Available || summary.QueueBacklog.Connections["redis"]["buffer.flush"] != 3 {
		t.Fatalf("queue_backlog = %+v", summary.QueueBacklog)
	}
	if summary.Meili["available"] != true || summary.Meili["index_uid"] != "content_zh-hans" {
		t.Fatalf("meili = %+v", summary.Meili)
	}
	if !summary.ObjectStorage.Available || *summary.ObjectStorage.ObjectCount != 8000 || *summary.ObjectStorage.Bytes != 123 {
		t.Fatalf("object_storage = %+v", summary.ObjectStorage)
	}
}
