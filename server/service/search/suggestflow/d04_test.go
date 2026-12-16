package suggestflow

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/suggest"
)

// TestD04 is the domain acceptance entry for the D04 search-suggest
// orchestration slice (docs/AGENTS.md requires a TestDxx entry; run with
// `go test ./service/search/suggestflow -run '^TestD04$' -count=1 -v`). It
// aggregates the card assertions owned by this slice (04-search.md A2,
// V24123): the minimum-length gate and the (IP, visitor) rate limit both
// return an empty list (200, no error), a cache hit does not re-query the
// candidate source, and the popular/id sort orders correctly.
func TestD04(t *testing.T) {
	ctx := context.Background()
	rows := &fakeRows{rows: map[int8][]suggest.Row{
		1: {
			{Mid: 1, ID: 1, HitsMonth: 10, UpdatedAt: "2024-01-01 00:00:00"},
			{Mid: 1, ID: 2, HitsMonth: 20, UpdatedAt: "2024-01-01 00:00:00"},
		},
		2: {
			{Mid: 2, ID: 10, HitsMonth: 15, UpdatedAt: "2024-01-01 00:00:00"},
		},
	}}
	cands := []suggest.Candidate{{Mid: 1, ID: 1}, {Mid: 1, ID: 2}, {Mid: 2, ID: 10}}

	t.Run("V24123/min_length_below_threshold_returns_empty", func(t *testing.T) {
		src := &fakeSource{cands: cands}
		svc := newTestService(Config{MinChars: 2}, nil, nil, src, rows)
		got, err := svc.Suggest(ctx, Input{Wd: "a", Module: "all"})
		if err != nil {
			t.Fatalf("Suggest: %v", err)
		}
		if len(got.Items) != 0 || src.calls != 0 {
			t.Fatalf("items=%v sourceCalls=%d, want empty + no query", got.Items, src.calls)
		}
	})

	t.Run("V24123/rate_limit_exceeded_returns_empty", func(t *testing.T) {
		rate := &fakeRateStore{now: func() time.Time { return time.Unix(1_700_000_000, 0) }}
		svc := newTestService(Config{MinChars: 1, RateIP: 2, RateWindowSec: 60}, rate, nil,
			&fakeSource{cands: cands}, rows)
		in := Input{Wd: "ab", Module: "all", IP: "203.0.113.9", VisitorID: "ua-1"}
		for i := 0; i < 2; i++ {
			if got, err := svc.Suggest(ctx, in); err != nil || len(got.Items) == 0 {
				t.Fatalf("call %d: err=%v items=%v, want allowed", i, err, got.Items)
			}
		}
		got, err := svc.Suggest(ctx, in)
		if err != nil || len(got.Items) != 0 {
			t.Fatalf("over-limit: err=%v items=%v, want empty (200)", err, got.Items)
		}
	})

	t.Run("V24123/cache_hit_does_not_requery", func(t *testing.T) {
		cache := &fakeCache{}
		src := &fakeSource{cands: cands}
		svc := newTestService(Config{MinChars: 1}, nil, cache, src, rows)
		in := Input{Wd: "ab", Module: "all", Lang: "zh-Hans"}
		if _, err := svc.Suggest(ctx, in); err != nil {
			t.Fatalf("first: %v", err)
		}
		if _, err := svc.Suggest(ctx, in); err != nil {
			t.Fatalf("second: %v", err)
		}
		if src.calls != 1 {
			t.Fatalf("source calls = %d, want 1 (cache hit must not re-query)", src.calls)
		}
	})

	t.Run("V24123/popular_sort_hits_month_desc", func(t *testing.T) {
		svc := newTestService(Config{MinChars: 1, Order: OrderNamePopular, Limit: 10}, nil, nil,
			&fakeSource{cands: cands}, rows)
		got, err := svc.Suggest(ctx, Input{Wd: "ab", Module: "all"})
		if err != nil {
			t.Fatalf("Suggest: %v", err)
		}
		want := []Item{{Mid: 1, ID: 2}, {Mid: 2, ID: 10}, {Mid: 1, ID: 1}}
		if !reflect.DeepEqual(got.Items, want) {
			t.Fatalf("popular order = %v, want %v", got.Items, want)
		}
	})

	t.Run("V24123/id_sort_id_desc", func(t *testing.T) {
		svc := newTestService(Config{MinChars: 1, Order: OrderNameID, Limit: 10}, nil, nil,
			&fakeSource{cands: cands}, rows)
		got, err := svc.Suggest(ctx, Input{Wd: "ab", Module: "all"})
		if err != nil {
			t.Fatalf("Suggest: %v", err)
		}
		want := []Item{{Mid: 2, ID: 10}, {Mid: 1, ID: 2}, {Mid: 1, ID: 1}}
		if !reflect.DeepEqual(got.Items, want) {
			t.Fatalf("id order = %v, want %v", got.Items, want)
		}
	})

	t.Run("fault/rate_store_failure_fails_open", func(t *testing.T) {
		svc := newTestService(Config{MinChars: 1, RateIP: 1}, errRateStore{}, nil,
			&fakeSource{cands: cands}, rows)
		got, err := svc.Suggest(ctx, Input{Wd: "ab", Module: "all", IP: "203.0.113.9"})
		if err != nil || len(got.Items) == 0 {
			t.Fatalf("err=%v items=%v, want allowed (fail-open)", err, got.Items)
		}
	})
}
