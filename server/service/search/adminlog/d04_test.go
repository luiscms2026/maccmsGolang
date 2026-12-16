package adminlog

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/l2cache"
)

// TestD04 is the D04 domain acceptance entry for this slice (docs/AGENTS.md
// requires a TestDxx entry per slice; run with
// `go test ./service/search/adminlog/... -run '^TestD04$' -count=1 -v`). It
// aggregates the two remaining SearchService methods owned here, against the
// evidence in the task:
//
//  1. V21496 / 04-search.md A7 (SearchService.php:850) — AdminListLog: the
//     read-only paginated `search_query_log` list with keyword/mid exact-match
//     filters and id-DESC ordering (the "只读不写" acceptance).
//  2. 04-search.md D (SearchService.php:1240) — AppendCollectedVod: prepend the
//     newly collected vod only into matching `vod_search` rows, bump the search
//     cache domain once, and be replay-idempotent.
//
// The granular TestXxx tests cover individual rules; this entry runs the full
// service chain through the in-memory doubles (and the SQLite GORM adapter for
// the read-only list) so a `-run '^TestD04$'` run is never empty.
func TestD04(t *testing.T) {
	ctx := context.Background()

	t.Run("V21496/admin_list_log_paginated_readonly_filter", func(t *testing.T) {
		db := openAdminLogDB(t)
		seedAdminLogDB(t, db)
		svc := New(NewGormRepository(db))

		mid := 1
		got, err := svc.AdminListLog(ctx, LogFilter{Keyword: "hello", Mid: &mid}, 1, 100)
		if err != nil {
			t.Fatalf("AdminListLog: %v", err)
		}
		if got.Total != 2 {
			t.Fatalf("total = %d, want 2", got.Total)
		}
		if len(got.Items) != 2 || got.Items[0].ID != 5 || got.Items[1].ID != 3 {
			t.Fatalf("items = %v, want [5 3] id DESC", rowIDs(got.Items))
		}
		// Read-only: the table still holds exactly the seeded 5 rows.
		var n int64
		if err := db.Raw("SELECT COUNT(*) FROM search_query_log").Scan(&n).Error; err != nil {
			t.Fatalf("count after: %v", err)
		}
		if n != 5 {
			t.Fatalf("row count after AdminListLog = %d, want 5 (no write)", n)
		}
	})

	t.Run("D/append_collected_vod_prepend_invalidate_idempotent", func(t *testing.T) {
		store := newMemCollectStore()
		store.add(nativeKey("hello"), "hello",
			l2cache.ResultID{Mid: 1, ID: 10}, l2cache.ResultID{Mid: 2, ID: 5})
		store.add(nativeKey("world"), "world", l2cache.ResultID{Mid: 1, ID: 20})

		inv := &memInvalidator{}
		c := NewCollector(store, inv, CollectConfig{})

		// First ingest: only "hello" matches "Hello"; prepend + bump.
		if err := c.AppendCollectedVod(ctx, 1, VodRow{Name: "Hello"}); err != nil {
			t.Fatalf("AppendCollectedVod: %v", err)
		}
		want := []l2cache.ResultID{{Mid: 1, ID: 1}, {Mid: 1, ID: 10}, {Mid: 2, ID: 5}}
		if !equalIDs(store.ids(nativeKey("hello")), want) {
			t.Fatalf("hello ids = %v, want %v", store.ids(nativeKey("hello")), want)
		}
		if !equalIDs(store.ids(nativeKey("world")), []l2cache.ResultID{{Mid: 1, ID: 20}}) {
			t.Fatalf("world ids changed = %v, want unchanged", store.ids(nativeKey("world")))
		}
		if inv.calls != 1 {
			t.Fatalf("Bump calls = %d, want 1", inv.calls)
		}

		// Replay: idempotent — no duplicate, no second invalidation.
		if err := c.AppendCollectedVod(ctx, 1, VodRow{Name: "Hello"}); err != nil {
			t.Fatalf("AppendCollectedVod replay: %v", err)
		}
		if !equalIDs(store.ids(nativeKey("hello")), want) {
			t.Fatalf("hello ids after replay = %v, want %v (no duplicate)", store.ids(nativeKey("hello")), want)
		}
		if inv.calls != 1 {
			t.Fatalf("Bump calls after replay = %d, want 1", inv.calls)
		}
	})
}
