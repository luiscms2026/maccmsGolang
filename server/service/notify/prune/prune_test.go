package prune

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedNow is the wall clock the tests pin the cutoff to.
var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func newTestPruner(store Store) *Pruner {
	p := New(store)
	p.now = func() time.Time { return fixedNow }
	return p
}

func notifyAt(id, userID int64, created time.Time) Notify {
	return Notify{ID: id, UserID: userID, CreatedAt: created}
}

// TestPruneDaysZeroSkips locks the --days=0 contract (G08): no delete, no
// store mutation, Skipped=true, and the store is not even consulted.
func TestPruneDaysZeroSkips(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		notifyAt(1, 0, fixedNow.Add(-30*24*time.Hour)), // long-expired broadcast
		notifyAt(2, 7, fixedNow),                       // fresh targeted
	)
	store.AddRead(Read{UserID: 7, NotifyID: 1})

	res, err := newTestPruner(store).Prune(ctx, 0)
	if err != nil {
		t.Fatalf("Prune(0) = %v, want nil", err)
	}
	if !res.Skipped || res.Deleted != 0 || res.ReadDeleted != 0 {
		t.Fatalf("Prune(0) = %+v, want Skipped=true Deleted=0 ReadDeleted=0", res)
	}

	ns, rs := store.Snapshot()
	if len(ns) != 2 {
		t.Fatalf("notify rows after Prune(0) = %d, want 2 (nothing deleted)", len(ns))
	}
	if len(rs) != 1 {
		t.Fatalf("notify_read rows after Prune(0) = %d, want 1 (nothing deleted)", len(rs))
	}
}

// TestPruneDaysOutOfRangeErrors locks the validation bounds: negative and
// over-large (including the acceptance case 99999) days must return
// ErrInvalidDays and must not mutate the store. The command layer maps a
// non-nil error to a non-zero exit code.
func TestPruneDaysOutOfRangeErrors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		days int
	}{
		{"negative", -1},
		{"above_max", RetainDaysMax + 1},
		{"acceptance_99999", 99999},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := NewMemoryStore(
				notifyAt(1, 0, fixedNow.Add(-30*24*time.Hour)),
				notifyAt(2, 7, fixedNow),
			)
			store.AddRead(Read{UserID: 7, NotifyID: 1})

			res, err := newTestPruner(store).Prune(ctx, c.days)
			if !errors.Is(err, ErrInvalidDays) {
				t.Fatalf("Prune(%d) err = %v, want ErrInvalidDays", c.days, err)
			}
			if res != (Result{}) {
				t.Fatalf("Prune(%d) res = %+v, want zero Result", c.days, res)
			}
			ns, rs := store.Snapshot()
			if len(ns) != 2 || len(rs) != 1 {
				t.Fatalf("Prune(%d) must not delete: notify=%d read=%d", c.days, len(ns), len(rs))
			}
		})
	}
}

// TestPruneDays99999ExitCodeContract documents the acceptance assertion
// "--days=99999 非 0 退出且不删": the command body returns a non-nil error
// (which the 16-jobs command layer maps to a non-zero exit code) and deletes
// nothing.
func TestPruneDays99999ExitCodeContract(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(notifyAt(1, 0, fixedNow.Add(-30*24*time.Hour)))
	_, err := newTestPruner(store).Prune(ctx, 99999)
	if err == nil {
		t.Fatal("Prune(99999) err = nil, want a non-nil error (→ non-zero exit code)")
	}
	ns, _ := store.Snapshot()
	if len(ns) != 1 {
		t.Fatal("Prune(99999) must not delete any row")
	}
}

// TestPruneDeletesOnlyOverAgeRows locks the G08 "--days=1 只删 created_at
// 超龄行" contract: rows strictly older than now-days*86400s are deleted, rows
// at the cutoff boundary and inside the window survive. The cutoff is strict
// (<, not <=), matching v11 `where created_at < threshold`.
func TestPruneDeletesOnlyOverAgeRows(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		notifyAt(1, 0, fixedNow.Add(-2*24*time.Hour)),  // older than 1 day → deleted
		notifyAt(2, 7, fixedNow.Add(-30*24*time.Hour)), // targeted, over-age → deleted
		notifyAt(3, 0, fixedNow.Add(-24*time.Hour)),    // exactly the 1-day cutoff → survives
		notifyAt(4, 7, fixedNow.Add(-time.Hour)),       // inside window → survives
		notifyAt(5, 0, fixedNow.Add(-25*time.Hour)),    // broadcast, over-age → deleted
	)

	res, err := newTestPruner(store).Prune(ctx, 1)
	if err != nil {
		t.Fatalf("Prune(1) = %v", err)
	}
	if res.Skipped || res.Deleted != 3 {
		t.Fatalf("Prune(1) = %+v, want Skipped=false Deleted=3", res)
	}

	ns, _ := store.Snapshot()
	if len(ns) != 2 {
		t.Fatalf("notify rows after Prune(1) = %d, want 2 (ids 3 and 4 survive)", len(ns))
	}
	ids := map[int64]bool{}
	for _, n := range ns {
		ids[n.ID] = true
	}
	if !ids[3] || !ids[4] {
		t.Fatalf("surviving ids = %v, want {3, 4}", ids)
	}
}

// TestPruneCascadesBroadcastNotifyRead locks the G08 "级联删对应广播 notify_read"
// contract: notify_read rows of the expired broadcasts are removed, the read
// marks of a surviving broadcast are kept, and the cascade touches only
// broadcasts (a targeted row's id never leaks into the broadcast id set).
func TestPruneCascadesBroadcastNotifyRead(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		notifyAt(1, 0, fixedNow.Add(-2*24*time.Hour)), // expired broadcast
		notifyAt(2, 0, fixedNow.Add(-2*24*time.Hour)), // expired broadcast
		notifyAt(3, 0, fixedNow.Add(-time.Hour)),      // fresh broadcast
		notifyAt(4, 7, fixedNow.Add(-2*24*time.Hour)), // expired targeted
	)
	store.AddRead(Read{UserID: 7, NotifyID: 1}) // read mark on expired broadcast 1
	store.AddRead(Read{UserID: 8, NotifyID: 1}) // second member read mark on 1
	store.AddRead(Read{UserID: 7, NotifyID: 2}) // read mark on expired broadcast 2
	store.AddRead(Read{UserID: 7, NotifyID: 3}) // read mark on fresh broadcast 3 (survives)

	res, err := newTestPruner(store).Prune(ctx, 1)
	if err != nil {
		t.Fatalf("Prune(1) = %v", err)
	}
	if res.Deleted != 3 { // ids 1, 2, 4
		t.Fatalf("Prune(1) Deleted = %d, want 3", res.Deleted)
	}
	if res.ReadDeleted != 3 { // read marks on broadcasts 1 (x2) and 2
		t.Fatalf("Prune(1) ReadDeleted = %d, want 3", res.ReadDeleted)
	}

	_, rs := store.Snapshot()
	if len(rs) != 1 {
		t.Fatalf("notify_read rows after Prune(1) = %d, want 1 (only broadcast 3's mark survives)", len(rs))
	}
	if rs[0].UserID != 7 || rs[0].NotifyID != 3 {
		t.Fatalf("surviving read = %+v, want {UserID:7 NotifyID:3}", rs[0])
	}
}

// errStore is a Store stub whose every method fails with the same error. It
// pins the failure-path contract: a persistence error is returned verbatim and
// never rewritten into ErrInvalidDays or a skipped result.
type errStore struct{ err error }

func (e *errStore) ExpiredBroadcastIDs(context.Context, time.Time) ([]int64, error) {
	return nil, e.err
}
func (e *errStore) DeleteReadsByNotifies(context.Context, []int64) (int64, error) {
	return 0, e.err
}
func (e *errStore) DeleteNotifyOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.err
}

// TestPrunePropagatesStoreErrors pins that store failures surface verbatim.
func TestPrunePropagatesStoreErrors(t *testing.T) {
	boom := errors.New("store unavailable")
	_, err := newTestPruner(&errStore{err: boom}).Prune(context.Background(), 1)
	if err != boom {
		t.Fatalf("Prune store error = %v, want the raw error", err)
	}
}

// TestPruneTargetedOnlyStillDeletes pins that a pass with no expired broadcast
// still deletes expired targeted rows (ReadDeleted stays 0, no cascade).
func TestPruneTargetedOnlyStillDeletes(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		notifyAt(1, 7, fixedNow.Add(-2*24*time.Hour)), // expired targeted
		notifyAt(2, 0, fixedNow.Add(-time.Hour)),      // fresh broadcast
	)

	res, err := newTestPruner(store).Prune(ctx, 1)
	if err != nil {
		t.Fatalf("Prune(1) = %v", err)
	}
	if res.Deleted != 1 || res.ReadDeleted != 0 {
		t.Fatalf("Prune(1) = %+v, want Deleted=1 ReadDeleted=0", res)
	}
	ns, _ := store.Snapshot()
	if len(ns) != 1 || ns[0].ID != 2 {
		t.Fatalf("surviving rows = %+v, want only fresh broadcast 2", ns)
	}
}
