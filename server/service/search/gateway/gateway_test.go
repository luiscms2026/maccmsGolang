package gateway

import (
	"context"
	"errors"
	"testing"
	"time"
)

func newTestGateway(clock *fakeClock, client *fakeClient, logger *recordingLogger, threshold int, cooldown time.Duration, cfg Config) (*MeiliGateway, *fakeStore) {
	store := newFakeStore(clock)
	breaker := NewBreaker(store, BreakerConfig{Threshold: threshold, Cooldown: cooldown})
	g := NewGateway(func() Config { return cfg }, breaker, client, logger)
	return g, store
}

func intPtr(n int) *int { return &n }

func TestGatewaySearchDisabledReturnsNilFalse(t *testing.T) {
	ctx := context.Background()
	client := &fakeClient{}
	logger := &recordingLogger{}
	g, _ := newTestGateway(newFakeClock(time.Now()), client, logger, 2, 60*time.Second, Config{Enabled: false})

	hits, ok := g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil)
	if hits != nil || ok {
		t.Fatalf("Search = %v, %v want nil, false (disabled)", hits, ok)
	}
	if client.callCount() != 0 {
		t.Fatalf("client calls = %d, want 0 (disabled)", client.callCount())
	}
	if logger.errorCount() != 0 {
		t.Fatalf("unexpected error log when disabled: %v", logger.errors)
	}
}

func TestGatewaySearchOnlyWdSkipsNonPure(t *testing.T) {
	ctx := context.Background()
	client := &fakeClient{}
	logger := &recordingLogger{}
	cfg := Config{Enabled: true, SearchOnlyWd: true, IndexUID: "content_zh-hans"}
	g, _ := newTestGateway(newFakeClock(time.Now()), client, logger, 2, 60*time.Second, cfg)

	hits, ok := g.Search(ctx, "x", []int{MidVod}, 10, 0, false, nil)
	if hits != nil || ok {
		t.Fatalf("Search(non-pure) = %v, %v want nil, false", hits, ok)
	}
	if client.callCount() != 0 {
		t.Fatalf("client calls = %d, want 0 (search_only_wd non-pure)", client.callCount())
	}

	// A pure keyword query under search_only_wd still reaches Meili.
	client.resp = SearchResponse{Hits: []RawHit{{Mid: MidVod, Rid: 7}}}
	hits, ok = g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil)
	if !ok || hits == nil || len(hits.Items) != 1 || hits.Items[0].ID != 7 {
		t.Fatalf("Search(pure) = %+v, %v want 1 hit id=7, true", hits, ok)
	}
}

func TestGatewaySearchSuccessOrdered(t *testing.T) {
	ctx := context.Background()
	client := &fakeClient{
		resp: SearchResponse{
			Hits: []RawHit{
				{Mid: MidArt, Rid: 10},
				{Mid: MidVod, Rid: 5},
				{Mid: MidManga, Rid: 7},
			},
			EstimatedTotalHits: intPtr(42),
		},
	}
	logger := &recordingLogger{}
	cfg := Config{Enabled: true, IndexUID: "content_zh-hans"}
	g, store := newTestGateway(newFakeClock(time.Now()), client, logger, 2, 60*time.Second, cfg)

	hits, ok := g.Search(ctx, "hëllo", []int{MidVod, MidArt, MidManga}, 20, 10, true, []int{5, 7})
	if !ok || hits == nil {
		t.Fatalf("Search = %v, %v want result, true", hits, ok)
	}

	// Order is preserved (Meili relevance order), rid maps to id.
	wantItems := []Hit{{Mid: MidArt, ID: 10}, {Mid: MidVod, ID: 5}, {Mid: MidManga, ID: 7}}
	if len(hits.Items) != len(wantItems) {
		t.Fatalf("Items = %+v, want %+v", hits.Items, wantItems)
	}
	for i := range wantItems {
		if hits.Items[i] != wantItems[i] {
			t.Fatalf("Items[%d] = %+v, want %+v", i, hits.Items[i], wantItems[i])
		}
	}
	if hits.Total != 42 {
		t.Fatalf("Total = %d, want 42", hits.Total)
	}

	// The client received the correct uid and the exact filter/params.
	if client.lastUID != "content_zh-hans" {
		t.Fatalf("client uid = %q, want %q", client.lastUID, "content_zh-hans")
	}
	if client.lastParams.Q != "hëllo" || client.lastParams.Limit != 20 || client.lastParams.Offset != 10 {
		t.Fatalf("client params = %+v, want q=hëllo limit=20 offset=10", client.lastParams)
	}
	if len(client.lastParams.AttributesToRetrieve) != 2 ||
		client.lastParams.AttributesToRetrieve[0] != "mid" || client.lastParams.AttributesToRetrieve[1] != "rid" {
		t.Fatalf("AttributesToRetrieve = %v, want [mid rid]", client.lastParams.AttributesToRetrieve)
	}
	wantFilter := "(mid = 1 OR mid = 2 OR mid = 12) AND NOT ((mid = 1 OR mid = 2 OR mid = 12) AND type_id IN [5, 7])"
	if client.lastParams.Filter != wantFilter {
		t.Fatalf("Filter = %q, want %q", client.lastParams.Filter, wantFilter)
	}

	// Success clears the failure counter (store.Del called on failuresKey).
	if _, ok := store.get(failuresKey); ok {
		t.Fatalf("failures key present after success, want cleared")
	}
	if logger.errorCount() != 0 {
		t.Fatalf("unexpected error log on success: %v", logger.errors)
	}
}

func TestGatewaySearchClientFailureLogsAndRecordsFailure(t *testing.T) {
	ctx := context.Background()
	client := &fakeClient{err: errors.New("Meilisearch 不可达")}
	logger := &recordingLogger{}
	cfg := Config{Enabled: true, IndexUID: "content_zh-hans"}
	g, store := newTestGateway(newFakeClock(time.Now()), client, logger, 3, 60*time.Second, cfg)

	hits, ok := g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil)
	if hits != nil || ok {
		t.Fatalf("Search = %v, %v want nil, false (client failure)", hits, ok)
	}
	if client.callCount() != 1 {
		t.Fatalf("client calls = %d, want 1", client.callCount())
	}
	if !logger.hasErrorContaining("meili 查询失败") {
		t.Fatalf("error log missing 'meili 查询失败': %v", logger.errors)
	}
	// The failure was recorded into the breaker (one Eval = one failure count).
	if store.evalCalls != 1 {
		t.Fatalf("breaker Eval calls = %d, want 1 (failure recorded)", store.evalCalls)
	}
}

func TestGatewayBreakerOpenStopsRequests(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	client := &fakeClient{err: errors.New("Meilisearch 不可达")}
	logger := &recordingLogger{}
	cfg := Config{Enabled: true, IndexUID: "content_zh-hans"}
	g, _ := newTestGateway(clock, client, logger, 2, 60*time.Second, cfg)

	// Failure #1 → request sent, counter=1.
	if _, ok := g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil); ok {
		t.Fatalf("Search #1 ok=true, want false")
	}
	// Failure #2 → request sent, counter reaches threshold → breaker trips.
	if _, ok := g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil); ok {
		t.Fatalf("Search #2 ok=true, want false")
	}
	if got := client.callCount(); got != 2 {
		t.Fatalf("client calls after 2 failures = %d, want 2", got)
	}
	if !logger.hasErrorContaining("熔断开启") {
		t.Fatalf("missing open-transition log: %v", logger.errors)
	}

	// Search #3 → breaker open, NO request sent, call count stops growing.
	hits, ok := g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil)
	if hits != nil || ok {
		t.Fatalf("Search #3 = %v, %v want nil, false (breaker open)", hits, ok)
	}
	if got := client.callCount(); got != 2 {
		t.Fatalf("client calls grew to %d after breaker open, want still 2 (request count must stop)", got)
	}
	if !logger.hasNoticeContaining("熔断中") {
		t.Fatalf("missing breaker-open notice log: %v", logger.notices)
	}
}

func TestGatewayBreakerAutoRecovery(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	client := &fakeClient{err: errors.New("Meilisearch 不可达")}
	logger := &recordingLogger{}
	cfg := Config{Enabled: true, IndexUID: "content_zh-hans"}
	g, _ := newTestGateway(clock, client, logger, 2, 60*time.Second, cfg)

	// Two failures trip the breaker.
	g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil)
	g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil)
	if got := client.callCount(); got != 2 {
		t.Fatalf("client calls = %d, want 2", got)
	}

	// Still within cooldown: no request.
	g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil)
	if got := client.callCount(); got != 2 {
		t.Fatalf("client calls grew during cooldown: %d, want 2", got)
	}

	// Cooldown expires → auto recovery → request is sent again.
	clock.Advance(61 * time.Second)
	client.err = nil
	client.resp = SearchResponse{Hits: []RawHit{{Mid: MidVod, Rid: 9}}}
	hits, ok := g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil)
	if !ok || hits == nil || len(hits.Items) != 1 || hits.Items[0].ID != 9 {
		t.Fatalf("Search after recovery = %+v, %v want 1 hit id=9, true", hits, ok)
	}
	if got := client.callCount(); got != 3 {
		t.Fatalf("client calls after recovery = %d, want 3", got)
	}
}

func TestGatewaySearchNeverReturnsErrorOnBreakerStoreDown(t *testing.T) {
	ctx := context.Background()
	client := &fakeClient{}
	logger := &recordingLogger{}
	cfg := Config{Enabled: true, IndexUID: "content_zh-hans"}
	g := NewGateway(func() Config { return cfg }, NewBreaker(errStore{}, BreakerConfig{Threshold: 2, Cooldown: 60 * time.Second}), client, logger)

	// IsOpen's Valkey read fails → the gateway must swallow it, log, and return
	// (nil, false) without ever surfacing an error or calling the client.
	hits, ok := g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil)
	if hits != nil || ok {
		t.Fatalf("Search = %v, %v want nil, false (breaker store down)", hits, ok)
	}
	if client.callCount() != 0 {
		t.Fatalf("client calls = %d, want 0 (breaker read failed)", client.callCount())
	}
	if !logger.hasErrorContaining("meili 查询失败") {
		t.Fatalf("missing failure log when breaker store down: %v", logger.errors)
	}
}

func TestGatewayNilLoggerDoesNotPanic(t *testing.T) {
	ctx := context.Background()
	client := &fakeClient{err: errors.New("boom")}
	cfg := Config{Enabled: true, IndexUID: "u"}
	g := NewGateway(func() Config { return cfg }, NewBreaker(newFakeStore(newFakeClock(time.Now())), BreakerConfig{Threshold: 1, Cooldown: 60 * time.Second}), client, nil)

	if _, ok := g.Search(ctx, "x", []int{MidVod}, 10, 0, true, nil); ok {
		t.Fatalf("Search ok=true, want false")
	}
}

func TestBuildFilter(t *testing.T) {
	cases := []struct {
		name    string
		mids    []int
		exclude []int
		want    string
	}{
		{"no exclude", []int{MidVod, MidArt}, nil, "mid = 1 OR mid = 2"},
		{"exclude typed", []int{MidVod, MidArt, MidManga}, []int{5, 7},
			"(mid = 1 OR mid = 2 OR mid = 12) AND NOT ((mid = 1 OR mid = 2 OR mid = 12) AND type_id IN [5, 7])"},
		{"exclude non-typed ignored", []int{MidActor, MidRole}, []int{5}, "mid = 8 OR mid = 9"},
		{"exclude mixed typed subset", []int{MidVod, MidActor}, []int{5},
			"(mid = 1 OR mid = 8) AND NOT ((mid = 1) AND type_id IN [5])"},
		{"single mid exclude", []int{MidVod}, []int{3}, "(mid = 1) AND NOT ((mid = 1) AND type_id IN [3])"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := buildFilter(c.mids, c.exclude); got != c.want {
				t.Fatalf("buildFilter(%v, %v) = %q, want %q", c.mids, c.exclude, got, c.want)
			}
		})
	}
}

func TestMapResponseSkipsHitsMissingMidOrRid(t *testing.T) {
	resp := SearchResponse{Hits: []RawHit{
		{Mid: MidVod, Rid: 3},
		{Mid: 0, Rid: 4},      // missing/invalid mid
		{Mid: MidArt, Rid: 0}, // missing/invalid rid
		{Mid: -1, Rid: -2},    // invalid negatives
		{Mid: MidManga, Rid: 9},
	}}
	hits := mapResponse(resp)
	want := []Hit{{Mid: MidVod, ID: 3}, {Mid: MidManga, ID: 9}}
	if len(hits.Items) != len(want) {
		t.Fatalf("Items = %+v, want %+v", hits.Items, want)
	}
	for i := range want {
		if hits.Items[i] != want[i] {
			t.Fatalf("Items[%d] = %+v, want %+v", i, hits.Items[i], want[i])
		}
	}
	if hits.Total != 2 {
		t.Fatalf("Total = %d, want 2 (filtered hit count fallback)", hits.Total)
	}
}

func TestMapResponseFallsBackToHitCount(t *testing.T) {
	resp := SearchResponse{Hits: []RawHit{{Mid: MidVod, Rid: 1}, {Mid: MidVod, Rid: 2}}}
	hits := mapResponse(resp)
	if hits.Total != 2 {
		t.Fatalf("Total = %d, want 2 (fallback to len(hits))", hits.Total)
	}
	if len(hits.Items) != 2 {
		t.Fatalf("len(Items) = %d, want 2", len(hits.Items))
	}

	hits = mapResponse(SearchResponse{Hits: nil, EstimatedTotalHits: intPtr(99)})
	if hits.Total != 99 {
		t.Fatalf("Total = %d, want 99 (estimatedTotalHits)", hits.Total)
	}
	if len(hits.Items) != 0 {
		t.Fatalf("len(Items) = %d, want 0", len(hits.Items))
	}
}
