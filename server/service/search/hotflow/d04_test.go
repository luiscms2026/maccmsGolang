package hotflow

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hot"
)

// TestD04 is the D04 domain acceptance entry for the hot-words orchestration
// slice (docs/AGENTS.md requires a TestDxx entry per slice; run with
// `go test ./service/search/hotflow/... -run '^TestD04$' -count=1 -v`). It
// aggregates the hot-word assertions owned by this slice (04-search.md A3/C,
// inventory.json#D04 gaps, V24204 / G07):
//
//   - search.enabled=false -> 403 search_disabled (the switch gate);
//   - aggregation counts correct with the keyword lexicographic tiebreak;
//   - config_items (count 0) is not gated by search.enabled;
//   - the 3600s-cached aggregate re-reads fresh data after invalidation;
//   - concurrent cold queries aggregate exactly once (single-flight).
//
// The granular TestXxx tests in flow_test.go cover the individual rules; this
// entry runs the full gate -> cache -> single-flight -> merge chain through the
// in-memory stubs, so a `-run '^TestD04$'` run is never empty.
func TestD04(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)

	t.Run("V24204/G02/switch_disabled_403", func(t *testing.T) {
		repo := &memRepo{rows: []hot.LogRow{{Keyword: "x", CreatedAt: now}}}
		f := New(repo, func() Config { return Config{Enabled: false} }, newMemCache(), newMemStore(), WithClock(func() time.Time { return now }))
		_, err := f.Hot(ctx, 15, 30)
		if Code(err) != CodeSearchDisabled {
			t.Fatalf("code = %q, want %q", Code(err), CodeSearchDisabled)
		}
		if repo.logCalls.Load() != 0 {
			t.Fatalf("aggregated %d times while disabled, want 0", repo.logCalls.Load())
		}
	})

	t.Run("V24204/G07/aggregate_count_and_lexical_tiebreak", func(t *testing.T) {
		repo := &memRepo{rows: []hot.LogRow{
			{Keyword: "zzz", CreatedAt: now},
			{Keyword: "aaa", CreatedAt: now},
			{Keyword: "mmm", CreatedAt: now},
			{Keyword: "aaa", CreatedAt: now.Add(-time.Hour)},
			{Keyword: "aaa", CreatedAt: now.Add(-2 * time.Hour)},
		}}
		f := New(repo, func() Config { return Config{Enabled: true, HotCacheSec: 3600} }, newMemCache(), newMemStore(), WithClock(func() time.Time { return now }))
		got, err := f.Hot(ctx, 10, 30)
		if err != nil {
			t.Fatalf("Hot() error = %v", err)
		}
		want := []hot.HotWord{
			{Keyword: "aaa", Count: 3},
			{Keyword: "mmm", Count: 1},
			{Keyword: "zzz", Count: 1},
		}
		if !reflect.DeepEqual(got.Items, want) {
			t.Fatalf("items = %#v, want %#v", got.Items, want)
		}
	})

	t.Run("V24204/config_items_not_gated_and_count_zero", func(t *testing.T) {
		repo := &memRepo{items: []string{"站长词，热词"}}
		f := New(repo, func() Config { return Config{Enabled: false} }, newMemCache(), newMemStore(), WithClock(func() time.Time { return now }))
		got, err := f.ConfigItems(ctx)
		if err != nil {
			t.Fatalf("ConfigItems() error = %v", err)
		}
		want := []hot.HotWord{{Keyword: "站长词", Count: 0}, {Keyword: "热词", Count: 0}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("config items = %#v, want %#v", got, want)
		}
	})

	t.Run("V24204/G07/cache_invalidation_reads_fresh", func(t *testing.T) {
		repo := &memRepo{rows: []hot.LogRow{{Keyword: "old", CreatedAt: now}}}
		cache := newMemCache()
		f := New(repo, func() Config { return Config{Enabled: true, HotCacheSec: 3600} }, cache, newMemStore(), WithClock(func() time.Time { return now }))

		if _, err := f.Hot(ctx, 15, 30); err != nil {
			t.Fatalf("first Hot() error = %v", err)
		}
		repo.rows = []hot.LogRow{{Keyword: "fresh", CreatedAt: now}}
		if err := cache.Invalidate(ctx); err != nil {
			t.Fatalf("Invalidate() error = %v", err)
		}
		got, err := f.Hot(ctx, 15, 30)
		if err != nil {
			t.Fatalf("second Hot() error = %v", err)
		}
		want := []hot.HotWord{{Keyword: "fresh", Count: 1}}
		if !reflect.DeepEqual(got.Items, want) {
			t.Fatalf("post-invalidation items = %#v, want %#v", got.Items, want)
		}
	})

	t.Run("V24204/singleflight_aggregates_once", func(t *testing.T) {
		repo := &gatedRepo{
			rows:    []hot.LogRow{{Keyword: "hot", CreatedAt: now}},
			release: make(chan struct{}),
		}
		f := New(repo, func() Config { return Config{Enabled: true} }, newMemCache(), newMemStore(),
			WithClock(func() time.Time { return now }), WithWait(2*time.Second), WithPoll(time.Millisecond))

		const n = 6
		done := make(chan error, n)
		for i := 0; i < n; i++ {
			go func() {
				_, err := f.Hot(context.Background(), 15, 30)
				done <- err
			}()
		}
		time.Sleep(100 * time.Millisecond)
		close(repo.release)
		for i := 0; i < n; i++ {
			if err := <-done; err != nil {
				t.Fatalf("request %d error = %v", i, err)
			}
		}
		if got := repo.calls.Load(); got != 1 {
			t.Fatalf("LogRows calls across %d concurrent cold requests = %d, want 1", n, got)
		}
	})
}
