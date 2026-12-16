package service

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/gateway"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/guard"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/l2cache"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/query"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/singleflight"
)

// oneUnion is how many module queries a single seven-table UNION issues: one
// per module in rebuild.Modules (the UNION always queries all seven modules,
// regardless of the caller's module filter).
var oneUnion = int32(len(rebuild.Modules))

// TestD04 is the domain acceptance entry for the D04 search orchestration slice
// (docs/AGENTS.md requires a TestDxx entry; run with
// `go test ./service/search/... -run '^TestD04$' -count=1 -v`). It aggregates
// the card assertions this slice owns — G01 (delisted/recycled never return,
// module=all merge order), G02 (switch/verify gate), G03 (two-level cache hit +
// expiry), G04 (Meili hit/degrade/breaker), G05 (concurrent single UNION +
// wait-timeout 429) — through the full SearchService.Search pipeline against
// in-memory doubles. No real Valkey/MySQL/Meili is touched.
func TestD04(t *testing.T) {
	ctx := context.Background()

	t.Run("G01/delisted_recycled_never_return", func(t *testing.T) {
		svc, env := newTestService(t)
		now := env.clock.Now()
		recycled := now.Add(-time.Hour)

		// UNION-time first check: delisted (status=0) and recycled rows are
		// dropped by QueryOrderedIDs before they ever reach the page.
		env.rebuildProvider.hits = map[int8][]rebuild.Hit{
			rebuild.MIDVod: {
				{Mid: rebuild.MIDVod, ID: 1, UpdatedAt: now, Status: 1},
				{Mid: rebuild.MIDVod, ID: 2, UpdatedAt: now, Status: 0},
				{Mid: rebuild.MIDVod, ID: 3, UpdatedAt: now, Status: 1, RecycledAt: &recycled},
			},
		}
		env.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod: {
				{Mid: rebuild.MIDVod, ID: 1, Name: "可见", Status: 1},
			},
		}

		r, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": "x", "module": "vod"}, Lang: "zh-Hans"})
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if r.Total != 1 || len(r.Items) != 1 || r.Items[0].ID != 1 {
			t.Fatalf("result = %+v, want total=1 items=[id:1]", r)
		}

		// Second-chance check: a stale Meili recall still lists ids 2 and 3;
		// FetchRowsForPage must drop them and correct total.
		svc2, env2 := newTestService(t, func(e *testEnv) { e.meili = true })
		env2.meiliClient.err = nil
		env2.meiliClient.resp = gateway.SearchResponse{
			Hits: []gateway.RawHit{
				{Mid: 1, Rid: 2},
				{Mid: 1, Rid: 1},
				{Mid: 1, Rid: 3},
			},
		}
		env2.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod: {
				{Mid: rebuild.MIDVod, ID: 1, Name: "可见", Status: 1},
				{Mid: rebuild.MIDVod, ID: 2, Name: "下架", Status: 0},
				{Mid: rebuild.MIDVod, ID: 3, Name: "回收", Status: 1, RecycledAt: &recycled},
			},
		}
		r2, err := svc2.Search(ctx, Input{Raw: map[string]string{"wd": "x", "module": "vod"}, Lang: "zh-Hans"})
		if err != nil {
			t.Fatalf("Search (meili): %v", err)
		}
		if len(r2.Items) != 1 || r2.Items[0].ID != 1 || r2.Total != 1 {
			t.Fatalf("meili result = %+v, want items=[id:1] total=1 (2 dropped, total corrected)", r2)
		}
	})

	t.Run("G01/module_all_merge_order", func(t *testing.T) {
		svc, env := newTestService(t)
		now := env.clock.Now()
		t1, t2, t3 := now.Add(-3*time.Hour), now.Add(-2*time.Hour), now.Add(-time.Hour)

		env.rebuildProvider.hits = map[int8][]rebuild.Hit{
			rebuild.MIDVod:   {{Mid: rebuild.MIDVod, ID: 1, UpdatedAt: t2, Status: 1}},
			rebuild.MIDArt:   {{Mid: rebuild.MIDArt, ID: 10, UpdatedAt: t3, Status: 1}},
			rebuild.MIDTopic: {{Mid: rebuild.MIDTopic, ID: 100, UpdatedAt: t1, Status: 1}},
		}
		env.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod:   {{Mid: rebuild.MIDVod, ID: 1, Name: "vod-a", Status: 1}},
			rebuild.MIDArt:   {{Mid: rebuild.MIDArt, ID: 10, Name: "art-b", Status: 1}},
			rebuild.MIDTopic: {{Mid: rebuild.MIDTopic, ID: 100, Name: "topic-c", Status: 1}},
		}

		r, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": "x"}, Lang: "zh-Hans"}) // module absent → all
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		got := make([]string, len(r.Items))
		for i, it := range r.Items {
			got[i] = it.Module
		}
		// updated_at DESC: art(t3) → vod(t2) → topic(t1).
		want := []string{"art", "vod", "topic"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("module order = %v, want %v", got, want)
		}
	})

	t.Run("G02/switch_and_verify_gate", func(t *testing.T) {
		svc, _ := newTestService(t, func(e *testEnv) { e.guardConfig.Enabled = false })
		_, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": "x"}, Lang: "zh-Hans"})
		if code := guard.Code(err); code != guard.CodeSearchDisabled {
			t.Fatalf("code = %q, want %q", code, guard.CodeSearchDisabled)
		}

		svc2, _ := newTestService(t, func(e *testEnv) {
			e.guardConfig.Verify = true
			e.verify = fakeVerify{valid: false}
		})
		_, err = svc2.Search(ctx, Input{Raw: map[string]string{"wd": "x"}, Lang: "zh-Hans"})
		if code := guard.Code(err); code != guard.CodeSearchVerificationRequired {
			t.Fatalf("code = %q, want %q", code, guard.CodeSearchVerificationRequired)
		}
	})

	t.Run("G02/validation_propagates", func(t *testing.T) {
		svc, _ := newTestService(t)
		if _, err := svc.Search(ctx, Input{Raw: map[string]string{"module": "foo"}, Lang: "zh-Hans"}); query.Code(err) != query.CodeValidationFailed {
			t.Fatalf("module=foo err = %v, want validation_failed", err)
		}
		if _, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": "   "}, Lang: "zh-Hans"}); query.Code(err) != query.CodeValidationFailed {
			t.Fatalf("empty wd err = %v, want validation_failed", err)
		}
	})

	t.Run("G03/two_level_cache_hit_and_hitcount", func(t *testing.T) {
		svc, env := newTestService(t)
		now := env.clock.Now()
		env.rebuildProvider.hits = map[int8][]rebuild.Hit{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, UpdatedAt: now, Status: 1}},
		}
		env.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, Name: "A", Status: 1}},
		}

		// Cold: UNION + vod_search write (hit_count=1) + response-cache write.
		r1, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": "y", "module": "vod", "page": "1"}, Lang: "zh-Hans"})
		if err != nil {
			t.Fatalf("Search #1: %v", err)
		}
		if env.rebuildProvider.searchCount() != oneUnion {
			t.Fatalf("UNION module queries = %d, want %d (one UNION over all modules)", env.rebuildProvider.searchCount(), oneUnion)
		}
		key := l2cache.Key("y", l2cache.ProfileNative, "")
		row, ok := env.l2Store.get(key)
		if !ok {
			t.Fatalf("vod_search row for key %s missing", key)
		}
		if row.HitCount != 1 || row.ResultCount != 1 || len(row.ResultIDs) != 1 {
			t.Fatalf("vod_search row = %+v, want hit_count=1 result_count=1 ids=[{1,1}]", row)
		}
		if r1.Total != 1 || r1.Items[0].Name != "A" {
			t.Fatalf("r1 = %+v, want total=1 name=A", r1)
		}

		// Different page → response-cache miss, vod_search hit → hit_count=2, no new UNION.
		_, err = svc.Search(ctx, Input{Raw: map[string]string{"wd": "y", "module": "vod", "page": "2"}, Lang: "zh-Hans"})
		if err != nil {
			t.Fatalf("Search #2: %v", err)
		}
		if env.rebuildProvider.searchCount() != oneUnion {
			t.Fatalf("UNION module queries after l2 hit = %d, want still %d", env.rebuildProvider.searchCount(), oneUnion)
		}
		if row, _ := env.l2Store.get(key); row.HitCount != 2 {
			t.Fatalf("hit_count = %d, want 2", row.HitCount)
		}
	})

	t.Run("G03/response_cache_hit_skips_rebuild", func(t *testing.T) {
		svc, env := newTestService(t)
		now := env.clock.Now()
		env.rebuildProvider.hits = map[int8][]rebuild.Hit{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, UpdatedAt: now, Status: 1}},
		}
		env.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, Name: "A", Status: 1}},
		}

		in := Input{Raw: map[string]string{"wd": "y", "module": "vod"}, Lang: "zh-Hans"}
		r1, err := svc.Search(ctx, in)
		if err != nil {
			t.Fatalf("Search #1: %v", err)
		}
		r2, err := svc.Search(ctx, in)
		if err != nil {
			t.Fatalf("Search #2: %v", err)
		}
		if !reflect.DeepEqual(r1, r2) {
			t.Fatalf("cached result differs: %+v vs %+v", r1, r2)
		}
		if env.rebuildProvider.searchCount() != oneUnion {
			t.Fatalf("UNION module queries = %d, want %d (second search was a response-cache hit)", env.rebuildProvider.searchCount(), oneUnion)
		}
	})

	t.Run("G03/l2_cache_expiry_rebuilds", func(t *testing.T) {
		svc, env := newTestService(t)
		now := env.clock.Now()
		env.rebuildProvider.hits = map[int8][]rebuild.Hit{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, UpdatedAt: now, Status: 1}},
		}
		env.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, Name: "old", Status: 1}},
		}

		// Cold search writes vod_search at T0.
		if _, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": "y", "module": "vod"}, Lang: "zh-Hans"}); err != nil {
			t.Fatalf("Search #1: %v", err)
		}
		if env.rebuildProvider.searchCount() != oneUnion {
			t.Fatalf("UNION module queries = %d, want %d", env.rebuildProvider.searchCount(), oneUnion)
		}

		// Content changes, then the l2 TTL lapses: the next search must rebuild
		// and reflect the new state (two-level cache 失效).
		env.rebuildProvider.rows[rebuild.MIDVod] = []rebuild.Row{{Mid: rebuild.MIDVod, ID: 1, Name: "new", Status: 1}}
		env.clock.Advance(time.Duration(env.cfg.CacheMinutes+1) * time.Minute)

		r2, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": "y", "module": "vod"}, Lang: "zh-Hans"})
		if err != nil {
			t.Fatalf("Search #2: %v", err)
		}
		if env.rebuildProvider.searchCount() != 2*oneUnion {
			t.Fatalf("UNION module queries after l2 expiry = %d, want %d", env.rebuildProvider.searchCount(), 2*oneUnion)
		}
		if len(r2.Items) != 1 || r2.Items[0].Name != "new" {
			t.Fatalf("r2 = %+v, want name=new", r2)
		}
	})

	t.Run("G03/response_cache_expiry_rebuilds", func(t *testing.T) {
		svc, env := newTestService(t, func(e *testEnv) { e.cfg.DataTTL = 30 * time.Second })
		now := env.clock.Now()
		env.rebuildProvider.hits = map[int8][]rebuild.Hit{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, UpdatedAt: now, Status: 1}},
		}
		env.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, Name: "old", Status: 1}},
		}

		in := Input{Raw: map[string]string{"wd": "y", "module": "vod"}, Lang: "zh-Hans"}
		if _, err := svc.Search(ctx, in); err != nil {
			t.Fatalf("Search #1: %v", err)
		}
		env.rebuildProvider.rows[rebuild.MIDVod] = []rebuild.Row{{Mid: rebuild.MIDVod, ID: 1, Name: "new", Status: 1}}
		env.clock.Advance(31 * time.Second)

		r2, err := svc.Search(ctx, in)
		if err != nil {
			t.Fatalf("Search #2: %v", err)
		}
		if len(r2.Items) != 1 || r2.Items[0].Name != "new" {
			t.Fatalf("r2 = %+v, want name=new (response cache expired)", r2)
		}
	})

	t.Run("G04/meili_hit_ordered_recall", func(t *testing.T) {
		svc, env := newTestService(t, func(e *testEnv) { e.meili = true })
		env.meiliClient.err = nil
		env.meiliClient.resp = gateway.SearchResponse{
			Hits: []gateway.RawHit{
				{Mid: 1, Rid: 30},
				{Mid: 1, Rid: 10},
				{Mid: 1, Rid: 20},
			},
		}
		env.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod: {
				{Mid: rebuild.MIDVod, ID: 10, Name: "b", Status: 1},
				{Mid: rebuild.MIDVod, ID: 20, Name: "c", Status: 1},
				{Mid: rebuild.MIDVod, ID: 30, Name: "a", Status: 1},
			},
		}

		r, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": "x", "module": "vod"}, Lang: "zh-Hans"})
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		got := make([]int32, len(r.Items))
		for i, it := range r.Items {
			got[i] = it.ID
		}
		// Meili relevance order is preserved by FetchRowsForPage.
		if want := []int32{30, 10, 20}; !reflect.DeepEqual(got, want) {
			t.Fatalf("meili item order = %v, want %v", got, want)
		}
		// No UNION ran (Meili hit), and vod_search was not written.
		if env.rebuildProvider.searchCount() != 0 {
			t.Fatalf("UNION calls = %d, want 0 (Meili hit)", env.rebuildProvider.searchCount())
		}
		if _, ok := env.l2Store.get(l2cache.Key("x", l2cache.ProfileNative, "")); ok {
			t.Fatalf("Meili hit wrote vod_search, want untouched")
		}
	})

	t.Run("G04/meili_failure_falls_back", func(t *testing.T) {
		svc, env := newTestService(t, func(e *testEnv) { e.meili = true })
		env.meiliClient.err = errors.New("meili down")
		now := env.clock.Now()
		env.rebuildProvider.hits = map[int8][]rebuild.Hit{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, UpdatedAt: now, Status: 1}},
		}
		env.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, Name: "A", Status: 1}},
		}

		r, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": "x", "module": "vod"}, Lang: "zh-Hans"})
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(r.Items) != 1 || r.Items[0].Name != "A" {
			t.Fatalf("result = %+v, want MySQL fallback item A", r)
		}
		if env.rebuildProvider.searchCount() != oneUnion {
			t.Fatalf("UNION module queries = %d, want %d (Meili failed → fallback)", env.rebuildProvider.searchCount(), oneUnion)
		}
		if env.logger.errorCount() == 0 {
			t.Fatalf("Meili failure was not logged")
		}
	})

	t.Run("G04/meili_breaker_open_skips", func(t *testing.T) {
		svc, env := newTestService(t, func(e *testEnv) { e.meili = true })
		env.meiliClient.err = errors.New("meili down")
		now := env.clock.Now()
		env.rebuildProvider.hits = map[int8][]rebuild.Hit{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, UpdatedAt: now, Status: 1}},
		}
		env.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, Name: "A", Status: 1}},
		}

		// threshold = 2: the first two failing searches trip the breaker.
		for _, wd := range []string{"a", "b"} {
			if _, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": wd, "module": "vod"}, Lang: "zh-Hans"}); err != nil {
				t.Fatalf("Search(%s): %v", wd, err)
			}
		}
		if env.meiliClient.callCount() != 2 {
			t.Fatalf("Meili calls after two failures = %d, want 2", env.meiliClient.callCount())
		}

		// Breaker open: the next search must skip Meili entirely (count frozen)
		// and still return MySQL results.
		if _, err := svc.Search(ctx, Input{Raw: map[string]string{"wd": "c", "module": "vod"}, Lang: "zh-Hans"}); err != nil {
			t.Fatalf("Search(c): %v", err)
		}
		if env.meiliClient.callCount() != 2 {
			t.Fatalf("Meili calls after breaker open = %d, want still 2", env.meiliClient.callCount())
		}
		if env.rebuildProvider.searchCount() == 0 {
			t.Fatalf("UNION never ran, want MySQL fallback on all requests")
		}
	})

	t.Run("G05/concurrent_same_word_single_union", func(t *testing.T) {
		svc, env := newTestService(t)
		now := env.clock.Now()
		env.rebuildProvider.searchDelay = 30 * time.Millisecond
		env.rebuildProvider.hits = map[int8][]rebuild.Hit{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, UpdatedAt: now, Status: 1}},
		}
		env.rebuildProvider.rows = map[int8][]rebuild.Row{
			rebuild.MIDVod: {{Mid: rebuild.MIDVod, ID: 1, Name: "A", Status: 1}},
		}

		const n = 24
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, n)
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				_, errs[i] = svc.Search(context.Background(), Input{Raw: map[string]string{"wd": "z", "module": "vod"}, Lang: "zh-Hans"})
			}(i)
		}
		close(start)
		wg.Wait()

		for i, err := range errs {
			if err != nil {
				t.Fatalf("search #%d: %v", i, err)
			}
		}
		if got := env.rebuildProvider.searchCount(); got != oneUnion {
			t.Fatalf("UNION module queries = %d, want %d (single-flight coalesced concurrent cold queries into one UNION)", got, oneUnion)
		}
	})

	t.Run("G05/search_wait_timeout_429", func(t *testing.T) {
		svc, env := newTestService(t, func(e *testEnv) {
			e.cfg.FlightWait = 40 * time.Millisecond
			e.cfg.FlightPoll = 5 * time.Millisecond
		})

		// Pre-acquire the flight lock so Search becomes a waiter that never
		// sees a result: it must overload to 429, not self-query.
		searchKey := l2cache.Key("x", l2cache.ProfileNative, "")
		ok, err := env.flightStore.SetNX(context.Background(), singleflight.LockKeyPrefix+searchKey, "held", time.Minute)
		if err != nil || !ok {
			t.Fatalf("pre-acquire: ok=%v err=%v", ok, err)
		}

		_, err = svc.Search(ctx, Input{Raw: map[string]string{"wd": "x", "module": "vod"}, Lang: "zh-Hans"})
		if err == nil {
			t.Fatal("Search = nil error, want 429")
		}
		if code := singleflight.Code(err); code != singleflight.CodeTooManyRequests {
			t.Fatalf("code = %q, want %q", code, singleflight.CodeTooManyRequests)
		}
		if ra := singleflight.RetryAfter(err); ra <= 0 {
			t.Fatalf("RetryAfter = %v, want > 0", ra)
		}
		if env.rebuildProvider.searchCount() != 0 {
			t.Fatalf("UNION calls = %d, want 0 (waiter must not self-query on search)", env.rebuildProvider.searchCount())
		}
	})
}
