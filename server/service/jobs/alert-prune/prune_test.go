package alertprune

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

func eventAt(id int64, created time.Time) Event {
	return Event{ID: id, CreatedAt: created}
}

// TestPruneDefault180DeletesOverAgeRows locks the v11 "--days=180 显式传参 /
// 未显式传参时取默认 180 天" contract at the command-body level: rows older
// than 180 days are deleted, fresh rows survive.
func TestPruneDefault180DeletesOverAgeRows(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		eventAt(1, fixedNow.Add(-200*24*time.Hour)), // over-age → deleted
		eventAt(2, fixedNow),                        // fresh → survives
		eventAt(3, fixedNow.Add(-10*24*time.Hour)),  // fresh → survives
	)

	res, err := newTestPruner(store).Prune(ctx, DefaultDays)
	if err != nil {
		t.Fatalf("Prune(%d) = %v, want nil", DefaultDays, err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Prune(%d) Deleted = %d, want 1", DefaultDays, res.Deleted)
	}

	snapshot := store.Snapshot()
	if len(snapshot) != 2 {
		t.Fatalf("rows after Prune(%d) = %d, want 2 (ids 2 and 3 survive)", DefaultDays, len(snapshot))
	}
	ids := map[int64]bool{}
	for _, e := range snapshot {
		ids[e.ID] = true
	}
	if !ids[2] || !ids[3] {
		t.Fatalf("surviving ids = %v, want {2, 3}", ids)
	}
}

// TestPruneDaysZeroIsIllegal locks 取舍 8: --days=0 is an illegal input, NOT a
// "do not prune" sentinel. It must return ErrInvalidDays (→ non-zero exit
// code) and delete nothing. This is the distinguishing contract from other
// prune commands (notify:prune treats 0 as "skip").
func TestPruneDaysZeroIsIllegal(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		eventAt(1, fixedNow.Add(-1000*24*time.Hour)), // ancient → must survive
		eventAt(2, fixedNow),
	)
	before := store.RowCount()

	res, err := newTestPruner(store).Prune(ctx, 0)
	if !errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Prune(0) err = %v, want ErrInvalidDays", err)
	}
	if res != (Result{}) {
		t.Fatalf("Prune(0) res = %+v, want zero Result", res)
	}
	if after := store.RowCount(); after != before {
		t.Fatalf("Prune(0) deleted rows: before=%d after=%d, want unchanged", before, after)
	}
}

// TestPruneDaysOutOfRangeErrors locks the full validation bounds: negative and
// over-large days must return ErrInvalidDays and must not mutate the store.
func TestPruneDaysOutOfRangeErrors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		days int
	}{
		{"negative", -1},
		{"above_max", MaxDays + 1},
		{"above_max_3651", 3651},
		{"huge", 99999},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := NewMemoryStore(
				eventAt(1, fixedNow.Add(-1000*24*time.Hour)),
				eventAt(2, fixedNow),
			)
			res, err := newTestPruner(store).Prune(ctx, c.days)
			if !errors.Is(err, ErrInvalidDays) {
				t.Fatalf("Prune(%d) err = %v, want ErrInvalidDays", c.days, err)
			}
			if res != (Result{}) {
				t.Fatalf("Prune(%d) res = %+v, want zero Result", c.days, res)
			}
			if n := store.RowCount(); n != 2 {
				t.Fatalf("Prune(%d) must not delete: rows=%d, want 2", c.days, n)
			}
		})
	}
}

// TestPruneDaysOneLowerBound locks the "--days=1（下界合法值）真的会清理超过 1 天
// 的事件" contract: rows older than 1 day are deleted, rows at the 1-day cutoff
// and inside the window survive. The cutoff is strict (<, not <=), matching v11
// `where created_at < threshold`.
func TestPruneDaysOneLowerBound(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		eventAt(1, fixedNow.Add(-2*24*time.Hour)), // older than 1 day → deleted
		eventAt(2, fixedNow.Add(-24*time.Hour)),   // exactly the 1-day cutoff → survives
		eventAt(3, fixedNow.Add(-time.Hour)),      // inside window → survives
	)

	res, err := newTestPruner(store).Prune(ctx, 1)
	if err != nil {
		t.Fatalf("Prune(1) = %v", err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Prune(1) Deleted = %d, want 1", res.Deleted)
	}

	snapshot := store.Snapshot()
	if len(snapshot) != 2 {
		t.Fatalf("rows after Prune(1) = %d, want 2 (ids 2 and 3 survive)", len(snapshot))
	}
	ids := map[int64]bool{}
	for _, e := range snapshot {
		ids[e.ID] = true
	}
	if !ids[2] || !ids[3] {
		t.Fatalf("surviving ids = %v, want {2, 3}", ids)
	}
}

// TestPruneDaysUpperBoundValid locks that the inclusive upper bound (3650) is a
// legal value: it still deletes over-age rows rather than being rejected.
func TestPruneDaysUpperBoundValid(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		eventAt(1, fixedNow.Add(-4000*24*time.Hour)), // older than 3650 days → deleted
		eventAt(2, fixedNow.Add(-100*24*time.Hour)),  // inside 3650-day window → survives
	)

	res, err := newTestPruner(store).Prune(ctx, MaxDays)
	if err != nil {
		t.Fatalf("Prune(%d) = %v, want nil", MaxDays, err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Prune(%d) Deleted = %d, want 1", MaxDays, res.Deleted)
	}
	snapshot := store.Snapshot()
	if len(snapshot) != 1 || snapshot[0].ID != 2 {
		t.Fatalf("surviving rows = %+v, want only id 2", snapshot)
	}
}

// errStore is a Store stub whose only method fails with the same error. It pins
// the failure-path contract: a persistence error is returned verbatim and never
// rewritten into ErrInvalidDays or a successful result (fail-closed, no fake
// success).
type errStore struct{ err error }

func (e *errStore) DeleteEventsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.err
}

// TestPrunePropagatesStoreErrors pins that store failures surface verbatim, so
// the command layer maps them to a non-zero exit code (a visible failure) —
// never a silent skip and never a reported success.
func TestPrunePropagatesStoreErrors(t *testing.T) {
	boom := errors.New("store unavailable")
	res, err := newTestPruner(&errStore{err: boom}).Prune(context.Background(), DefaultDays)
	if !errors.Is(err, boom) {
		t.Fatalf("Prune store error = %v, want the raw error", err)
	}
	if res != (Result{}) {
		t.Fatalf("Prune store error res = %+v, want zero Result", res)
	}
}
