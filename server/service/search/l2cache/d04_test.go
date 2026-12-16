// TestD04 is the D04 domain acceptance entry for the vod_search second-level
// cache slice (docs/AGENTS.md requires a TestDxx entry per slice; run with
// `go test ./service/search/... -run '^TestD04$' -count=1 -v`). It aggregates
// the three card assertions from inventory.json#D04.gaps[3]:
//
//  1. two hits increment hit_count by 2 and concurrent hits do not lose counts
//     (SQL in-place `hit_count = hit_count + 1`);
//  2. expired rows are physically deleted by ClearExpired
//     (`updated_at <= now - cache_minutes`);
//  3. a Meili hit never writes this table — the read path performs no write,
//     so any path that skips the rebuild (a Meili hit) leaves vod_search
//     untouched.
package l2cache

import (
	"context"
	"sync"
	"testing"
	"time"
)

// runConcurrentReads drives n concurrent fresh Read calls over svc for word,
// reporting any error through t.
func runConcurrentReads(t *testing.T, svc *Service, word string, now time.Time, n int) {
	t.Helper()
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := svc.Read(context.Background(), word, ProfileNative, "", 10, now); err != nil {
				t.Errorf("Read: %v", err)
			}
		}()
	}
	wg.Wait()
}

func TestD04(t *testing.T) {
	ctx := context.Background()

	t.Run("G03/two_hits_increment_by_two_without_lost_concurrent_count", func(t *testing.T) {
		now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

		// SQL-level proof: the GORM Store runs real `hit_count = hit_count + 1`
		// statements, so N concurrent hits are all counted.
		svc, db := newSQLiteService(t)
		if err := svc.Write(ctx, "hot", ProfileNative, "", []ResultID{{Mid: 1, ID: 1}}, now); err != nil {
			t.Fatalf("Write: %v", err)
		}
		runConcurrentReads(t, svc, "hot", now, 50)

		m := readRow(t, db, Key("hot", ProfileNative, ""))
		if m.HitCount != 51 {
			t.Fatalf("hit_count = %d, want 51 (insert 1 + 50 in-place increments)", m.HitCount)
		}

		// Sequential two-hit check (the card's literal assertion) against the
		// in-memory store.
		st := newMemStore()
		svc2 := New(st)
		if err := svc2.Write(ctx, "w", ProfileNative, "", []ResultID{{Mid: 2, ID: 2}}, now); err != nil {
			t.Fatalf("Write: %v", err)
		}
		for i := 1; i <= 2; i++ {
			if _, hit, err := svc2.Read(ctx, "w", ProfileNative, "", 10, now.Add(time.Duration(i)*time.Minute)); err != nil || !hit {
				t.Fatalf("Read #%d = hit %v err %v", i, hit, err)
			}
		}
		if row, _ := st.snapshot(Key("w", ProfileNative, "")); row.HitCount != 3 {
			t.Fatalf("two hits increment by 2: hit_count = %d, want 3", row.HitCount)
		}
	})

	t.Run("G03/expired_rows_are_physically_deleted", func(t *testing.T) {
		now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		st := newMemStore()
		svc := New(st)

		seed := func(word string, updatedAt time.Time, id int32) {
			if err := svc.Write(ctx, word, ProfileNative, "", []ResultID{{Mid: 1, ID: id}}, updatedAt); err != nil {
				t.Fatalf("Write(%s): %v", word, err)
			}
		}
		seed("fresh", now.Add(-time.Minute), 1)
		seed("expired", now.Add(-10*time.Minute), 2)

		n, err := svc.ClearExpired(ctx, 10, now)
		if err != nil {
			t.Fatalf("ClearExpired: %v", err)
		}
		if n != 1 {
			t.Fatalf("ClearExpired deleted %d, want 1", n)
		}
		if _, ok := st.snapshot(Key("fresh", ProfileNative, "")); !ok {
			t.Fatalf("fresh row must survive")
		}
		if _, ok := st.snapshot(Key("expired", ProfileNative, "")); ok {
			t.Fatalf("expired row (updated_at <= cutoff) must be physically deleted")
		}
	})

	t.Run("G03/meili_hit_never_writes_this_table", func(t *testing.T) {
		now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		st := newMemStore()
		svc := New(st)

		// A Meili hit returns ordered ids without ever reaching this slice; the
		// only way this table is written is an explicit Write after a MySQL
		// rebuild. A read of an absent keyword must therefore perform no write:
		ids, hit, err := svc.Read(ctx, "meili-hit", ProfileNative, "", 10, now)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if hit || ids != nil {
			t.Fatalf("Read of absent row = (%+v, %v), want a miss", ids, hit)
		}
		if _, ok := st.snapshot(Key("meili-hit", ProfileNative, "")); ok {
			t.Fatalf("a read miss must not create a vod_search row — Meili 命中不写本表")
		}
	})
}
