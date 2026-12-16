package l2cache

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"
)

// memStore is an in-memory Store for the pure-logic tests. It mirrors the SQL
// semantics this package asserts — the in-place hit_count increment and the
// insert-or-overwrite upsert — using a mutex as the atomicity stand-in for the
// SQL statements in store.go.
type memStore struct {
	mu       sync.Mutex
	rows     map[string]Row
	readMiss int // number of Get calls that returned a miss (for assertions)
}

func newMemStore() *memStore {
	return &memStore{rows: make(map[string]Row)}
}

func (m *memStore) Get(_ context.Context, key string) (Row, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[key]
	if !ok {
		m.readMiss++
		return Row{}, false, nil
	}
	return row, true, nil
}

func (m *memStore) IncrementHit(_ context.Context, key string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[key]
	if !ok {
		return nil // fresh-hit UPDATE of a vanished row is a no-op, like SQL
	}
	row.HitCount++
	row.LastHitAt = now
	m.rows[key] = row
	return nil
}

func (m *memStore) Upsert(_ context.Context, row Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.rows[row.SearchKey]; ok {
		// ON DUPLICATE KEY UPDATE: overwrite cache columns, increment in place.
		row.HitCount = existing.HitCount + 1
	}
	m.rows[row.SearchKey] = row
	return nil
}

func (m *memStore) DeleteExpired(_ context.Context, cutoff time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for key, row := range m.rows {
		if !row.UpdatedAt.IsZero() && !row.UpdatedAt.After(cutoff) {
			delete(m.rows, key)
			n++
		}
	}
	return n, nil
}

// snapshot returns a copy of the row for a key (for assertions).
func (m *memStore) snapshot(key string) (Row, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[key]
	return row, ok
}

func day(n int) time.Time {
	return time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Hour)
}

func TestReadHitIncrementsHitCountTwice(t *testing.T) {
	ctx := context.Background()
	st := newMemStore()
	svc := New(st)
	now := day(0)

	// Seed a fresh row via the rebuild write (hit_count starts at 1).
	if err := svc.Write(ctx, "hello", ProfileNative, "", []ResultID{{Mid: 1, ID: 10}, {Mid: 2, ID: 20}}, now); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// Two fresh hits increment hit_count by exactly 2 (1 -> 3), in place.
	for i := 0; i < 2; i++ {
		ids, hit, err := svc.Read(ctx, "hello", ProfileNative, "", 10, now.Add(time.Duration(i+1)*time.Minute))
		if err != nil {
			t.Fatalf("Read #%d: %v", i+1, err)
		}
		if !hit {
			t.Fatalf("Read #%d: expected fresh hit", i+1)
		}
		if !reflect.DeepEqual(ids, []ResultID{{Mid: 1, ID: 10}, {Mid: 2, ID: 20}}) {
			t.Fatalf("Read #%d ids = %+v", i+1, ids)
		}
	}

	row, ok := st.snapshot(Key("hello", ProfileNative, ""))
	if !ok {
		t.Fatalf("row missing after writes")
	}
	if row.HitCount != 3 {
		t.Fatalf("hit_count = %d, want 3 (1 + two in-place increments)", row.HitCount)
	}
}

func TestReadMissDoesNotWrite(t *testing.T) {
	ctx := context.Background()
	st := newMemStore()
	svc := New(st)
	now := day(0)

	// Absent row: miss, no write.
	ids, hit, err := svc.Read(ctx, "absent", ProfileNative, "", 10, now)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if hit || ids != nil {
		t.Fatalf("absent Read = (%+v, %v), want miss", ids, hit)
	}
	if _, ok := st.snapshot(Key("absent", ProfileNative, "")); ok {
		t.Fatalf("a read miss must not create a vod_search row (Meili-hit path must stay write-free)")
	}

	// Expired row: miss, no increment, row unchanged.
	if err := svc.Write(ctx, "stale", ProfileNative, "", []ResultID{{Mid: 1, ID: 1}}, now); err != nil {
		t.Fatalf("Write: %v", err)
	}
	ids, hit, err = svc.Read(ctx, "stale", ProfileNative, "", 10, now.Add(11*time.Minute))
	if err != nil {
		t.Fatalf("Read stale: %v", err)
	}
	if hit {
		t.Fatalf("expired row must be a miss")
	}
	row, _ := st.snapshot(Key("stale", ProfileNative, ""))
	if row.HitCount != 1 {
		t.Fatalf("expired miss must not increment: hit_count = %d, want 1", row.HitCount)
	}
}

func TestWriteUpsertIncrementsOnConflict(t *testing.T) {
	ctx := context.Background()
	st := newMemStore()
	svc := New(st)
	now := day(0)

	key := Key("word", ProfileNative, "")

	// First write inserts (hit_count = 1).
	if err := svc.Write(ctx, "word", ProfileNative, "", []ResultID{{Mid: 1, ID: 1}}, now); err != nil {
		t.Fatalf("Write 1: %v", err)
	}
	// Second write conflicts and increments hit_count in place (1 -> 2).
	if err := svc.Write(ctx, "word", ProfileNative, "", []ResultID{{Mid: 2, ID: 2}}, now); err != nil {
		t.Fatalf("Write 2: %v", err)
	}

	row, ok := st.snapshot(key)
	if !ok {
		t.Fatalf("row missing")
	}
	if row.HitCount != 2 {
		t.Fatalf("hit_count = %d, want 2 (insert 1 + conflict increment)", row.HitCount)
	}
	if !reflect.DeepEqual(row.ResultIDs, []ResultID{{Mid: 2, ID: 2}}) {
		t.Fatalf("result_ids = %+v, want the refreshed {2,2}", row.ResultIDs)
	}
	if row.Word != "word" || row.Field != CacheField || row.ResultCount != 1 {
		t.Fatalf("row = %+v, want word/field/result_count refreshed", row)
	}
}

func TestClearExpiredDeletesOnlyExpired(t *testing.T) {
	ctx := context.Background()
	st := newMemStore()
	svc := New(st)
	now := day(0)

	// fresh: 1 minute old (with cache_minutes=10); expired: 10 minutes old
	// (at the boundary) and 11 minutes old.
	seed := func(word string, updatedAt time.Time, id int32) {
		if err := svc.Write(ctx, word, ProfileNative, "", []ResultID{{Mid: 1, ID: id}}, updatedAt); err != nil {
			t.Fatalf("Write(%s): %v", word, err)
		}
	}
	seed("fresh", now.Add(-1*time.Minute), 1)
	seed("boundary", now.Add(-10*time.Minute), 2)
	seed("older", now.Add(-11*time.Minute), 3)

	n, err := svc.ClearExpired(ctx, 10, now)
	if err != nil {
		t.Fatalf("ClearExpired: %v", err)
	}
	if n != 2 {
		t.Fatalf("ClearExpired deleted %d, want 2 (boundary + older)", n)
	}
	if _, ok := st.snapshot(Key("fresh", ProfileNative, "")); !ok {
		t.Fatalf("fresh row must survive")
	}
	if _, ok := st.snapshot(Key("boundary", ProfileNative, "")); ok {
		t.Fatalf("boundary row (updated_at == cutoff) must be deleted")
	}
	if _, ok := st.snapshot(Key("older", ProfileNative, "")); ok {
		t.Fatalf("older row must be deleted")
	}
}

func TestConcurrentReadsDoNotLoseHitCount(t *testing.T) {
	ctx := context.Background()
	st := newMemStore()
	svc := New(st)
	now := day(0)

	if err := svc.Write(ctx, "hot", ProfileNative, "", []ResultID{{Mid: 1, ID: 1}}, now); err != nil {
		t.Fatalf("Write: %v", err)
	}

	const n = 200
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := svc.Read(ctx, "hot", ProfileNative, "", 10, now); err != nil {
				t.Errorf("Read: %v", err)
			}
		}()
	}
	wg.Wait()

	row, ok := st.snapshot(Key("hot", ProfileNative, ""))
	if !ok {
		t.Fatalf("row missing")
	}
	if row.HitCount != int64(n+1) {
		t.Fatalf("hit_count = %d, want %d (1 + %d in-place increments, no lost counts)", row.HitCount, n+1, n)
	}
}
