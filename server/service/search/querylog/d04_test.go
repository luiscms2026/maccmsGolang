package querylog

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hot"
	"gorm.io/gorm"
)

// TestD04 is the D04 domain acceptance entry for the search_query_log slice
// (docs/AGENTS.md requires a TestDxx entry per slice; run with
// `go test ./service/search/... -run '^TestD04$' -count=1 -v`). It aggregates
// the two card assertions from inventory.json#D04.gaps[5] and the 04-search.md
// A4/A7 + G7 clauses owned by this slice:
//
//  1. the same (user_id, mid, wd) key within the dedupe window lands exactly
//     one search_query_log row after the buffer is flushed;
//  2. RefreshHotWords drains the buffer into the table, the hot aggregation
//     over those rows counts correctly, and the hot cache is invalidated.
//
// The granular TestXxx tests in querylog_test.go cover the individual rules;
// this entry runs the full Record → flush/refresh → aggregate chain through the
// real Flusher against SQLite, so a `-run '^TestD04$'` run is never empty.
func TestD04(t *testing.T) {
	ctx := context.Background()

	t.Run("G07/dedupe_window_lands_single_row", func(t *testing.T) {
		buf := newMemBuffer()
		rec := NewRecorder(buf, newMemSetNX())

		// The same key twice within the window, plus a distinct keyword.
		for i := 0; i < 2; i++ {
			if err := rec.Record(ctx, input("hello", []string{"vod"}, "zh-Hans", 0, true, 120)); err != nil {
				t.Fatalf("Record(hello) #%d: %v", i+1, err)
			}
		}
		if err := rec.Record(ctx, input("world", []string{"vod"}, "zh-Hans", 0, true, 120)); err != nil {
			t.Fatalf("Record(world): %v", err)
		}

		// Drain the buffer through the real Flusher into SQLite.
		db := openQueryLogDB(t)
		rows := drainMembers(buf)
		flushRows(t, db, NewFlusher(), rows)

		// Two distinct keys → two rows; the duplicated "hello" collapsed to one.
		if got := countLog(t, db); got != 2 {
			t.Fatalf("rows after dedupe+flush = %d, want 2 (hello once + world once)", got)
		}
		var hello int64
		if err := db.Raw("SELECT COUNT(*) FROM search_query_log WHERE keyword = ?", "hello").Scan(&hello).Error; err != nil {
			t.Fatalf("count hello rows: %v", err)
		}
		if hello != 1 {
			t.Fatalf("rows for keyword 'hello' = %d, want 1 (dedupe window)", hello)
		}
	})

	t.Run("G07/refresh_aggregation_count_and_cache_invalidation", func(t *testing.T) {
		buf := newMemBuffer()
		rec := NewRecorder(buf, newMemSetNX())

		// alpha once (guest); beta twice under different users (dedupe does not
		// collapse them); hello twice under the same key (dedupe collapses it).
		if err := rec.Record(ctx, input("alpha", []string{"vod"}, "zh-Hans", 0, true, 120)); err != nil {
			t.Fatalf("Record(alpha): %v", err)
		}
		if err := rec.Record(ctx, input("beta", []string{"vod"}, "zh-Hans", 1, true, 120)); err != nil {
			t.Fatalf("Record(beta u1): %v", err)
		}
		if err := rec.Record(ctx, input("beta", []string{"vod"}, "zh-Hans", 2, true, 120)); err != nil {
			t.Fatalf("Record(beta u2): %v", err)
		}
		for i := 0; i < 2; i++ {
			if err := rec.Record(ctx, input("hello", []string{"vod"}, "zh-Hans", 0, true, 120)); err != nil {
				t.Fatalf("Record(hello) #%d: %v", i+1, err)
			}
		}

		// RefreshHotWords drives the real Flusher into SQLite, then invalidates
		// the hot cache through the HotCache boundary.
		db := openQueryLogDB(t)
		hotCache := &fakeHotCache{}
		refresher := NewRefresher(&flushServiceAdapter{db: db, buf: buf}, hotCache)

		res, err := refresher.RefreshHotWords(ctx)
		if err != nil {
			t.Fatalf("RefreshHotWords: %v", err)
		}
		if !res.Locked {
			t.Fatalf("RefreshHotWords result Locked = false, want true")
		}
		if !hotCache.called {
			t.Fatal("hot cache not invalidated after refresh")
		}

		// Aggregation over the flushed rows (the path hotWords() runs after the
		// refresh invalidates its cache): alpha=1, beta=2, hello=1 (deduped).
		if got := countLog(t, db); got != 4 {
			t.Fatalf("rows after refresh = %d, want 4 (alpha 1 + beta 2 + hello 1)", got)
		}
		var logs []logRow
		if err := db.Order("id").Find(&logs).Error; err != nil {
			t.Fatalf("find flushed rows: %v", err)
		}
		hotRows := make([]hot.LogRow, 0, len(logs))
		for _, l := range logs {
			hotRows = append(hotRows, hot.LogRow{Keyword: l.Keyword, CreatedAt: l.CreatedAt})
		}
		got := hot.Aggregate(hotRows, 10)
		byKeyword := map[string]int{}
		for _, w := range got {
			byKeyword[w.Keyword] = w.Count
		}
		if byKeyword["alpha"] != 1 || byKeyword["beta"] != 2 || byKeyword["hello"] != 1 {
			t.Fatalf("aggregate counts = %v, want alpha=1 beta=2 hello=1", byKeyword)
		}
	})
}

// flushServiceAdapter adapts a memBuffer to the FlushService boundary: it
// drains the in-memory buffer through the real Flusher into SQLite, standing in
// for the D16 bufferflush.Service (which drains the same member=>count shape
// from Valkey) so RefreshHotWords can be exercised end-to-end.
type flushServiceAdapter struct {
	db  *gorm.DB
	buf *memBuffer
}

func (a *flushServiceAdapter) Flush(ctx context.Context, name string) (bufferflush.FlushResult, error) {
	if name != BufferName {
		return bufferflush.FlushResult{}, errors.New("querylog: adapter: unexpected buffer name")
	}
	rows := drainMembers(a.buf)
	if err := NewFlusher().UpsertChunk(ctx, a.db, rows); err != nil {
		return bufferflush.FlushResult{}, err
	}
	return bufferflush.FlushResult{Locked: true, Batches: 1, Rows: len(rows)}, nil
}

// drainMembers snapshots the buffer's member=>count map in the shape the
// Flusher consumes, without consuming the in-memory buffer.
func drainMembers(buf *memBuffer) map[string]map[string]uint32 {
	buf.mu.Lock()
	defer buf.mu.Unlock()
	rows := make(map[string]map[string]uint32, len(buf.counts))
	for m, c := range buf.counts {
		rows[m] = map[string]uint32{FieldCount: c}
	}
	return rows
}
