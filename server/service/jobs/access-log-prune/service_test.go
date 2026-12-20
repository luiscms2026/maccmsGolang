package accesslogprune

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

// tp returns a pointer to t, for seeding nullable created_at timestamps.
func tp(t time.Time) *time.Time { return &t }

// TestPruneRetentionBounds locks the constants against v11
// AccessLogPruneService (DEFAULT_DAYS=30, MIN_DAYS=1, MAX_DAYS=3650).
func TestPruneRetentionBounds(t *testing.T) {
	if DefaultDays != 30 {
		t.Fatalf("DefaultDays = %d, want 30", DefaultDays)
	}
	if MinDays != 1 {
		t.Fatalf("MinDays = %d, want 1 (0 is illegal, not a skip sentinel)", MinDays)
	}
	if MaxDays != 3650 {
		t.Fatalf("MaxDays = %d, want 3650", MaxDays)
	}
}

// TestPruneDeletesOnlyOverAgeRows locks the strict `<` boundary: rows strictly
// older than now-days*86400s are deleted, rows exactly at the cutoff and inside
// the window survive. This is the Go equivalent of v11
// AccessLogPruneBoundaryTest.php — created_at == threshold must survive
// ("超过保留天数" is strictly greater, not "equal or greater").
func TestPruneDeletesOnlyOverAgeRows(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		tp(fixedNow.Add(-2*24*time.Hour)),           // 2 days ago → deleted (id 1)
		tp(fixedNow.Add(-24*time.Hour)),             // exactly the 1-day cutoff → survives (id 2)
		tp(fixedNow.Add(-24*time.Hour+time.Second)), // 1s inside the window → survives (id 3)
		tp(fixedNow.Add(-time.Hour)),                // inside → survives (id 4)
		tp(fixedNow.Add(-24*time.Hour-time.Second)), // 1s older than the cutoff → deleted (id 5)
	)

	res, err := newTestPruner(store).Prune(ctx, 1)
	if err != nil {
		t.Fatalf("Prune(1) = %v", err)
	}
	if res.Deleted != 2 {
		t.Fatalf("Prune(1) Deleted = %d, want 2 (ids 1 and 5)", res.Deleted)
	}

	ids := store.Snapshot()
	if len(ids) != 3 {
		t.Fatalf("rows after Prune(1) = %v, want 3 (ids 2, 3, 4 survive)", ids)
	}
	want := map[int64]bool{2: true, 3: true, 4: true}
	for _, id := range ids {
		if !want[id] {
			t.Fatalf("surviving id %d, want only {2,3,4}", id)
		}
	}
}

// TestPruneTypicalWindow locks the DefaultDays=30 window: rows strictly older
// than 30 days are deleted, the 30-day boundary and newer rows survive.
func TestPruneTypicalWindow(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		tp(fixedNow.Add(-31*24*time.Hour)), // 31 days ago → deleted (id 1)
		tp(fixedNow.Add(-30*24*time.Hour)), // exactly the 30-day cutoff → survives (id 2)
		tp(fixedNow.Add(-29*24*time.Hour)), // inside → survives (id 3)
	)

	res, err := newTestPruner(store).Prune(ctx, 30)
	if err != nil {
		t.Fatalf("Prune(30) = %v", err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Prune(30) Deleted = %d, want 1 (id 1)", res.Deleted)
	}
	ids := store.Snapshot()
	if len(ids) != 2 || ids[0] != 2 || ids[1] != 3 {
		t.Fatalf("surviving ids = %v, want [2 3]", ids)
	}
}

// TestPruneMaxDaysBoundary locks the upper bound with a strict `<` comparison:
// only rows strictly older than 3650 days are deleted, the exact boundary and
// newer rows survive.
func TestPruneMaxDaysBoundary(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		tp(fixedNow.Add(-4000*24*time.Hour)), // older than 3650 days → deleted (id 1)
		tp(fixedNow.Add(-3650*24*time.Hour)), // exactly the 3650-day cutoff → survives (id 2)
		tp(fixedNow.Add(-10*24*time.Hour)),   // inside → survives (id 3)
	)

	res, err := newTestPruner(store).Prune(ctx, 3650)
	if err != nil {
		t.Fatalf("Prune(3650) = %v", err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Prune(3650) Deleted = %d, want 1 (id 1)", res.Deleted)
	}
	ids := store.Snapshot()
	if len(ids) != 2 || ids[0] != 2 || ids[1] != 3 {
		t.Fatalf("surviving ids = %v, want [2 3]", ids)
	}
}

// TestPruneDaysOutOfRangeErrors locks the validation bounds: 0 (illegal here,
// not "skip"), negative and over-large days must return ErrInvalidDays and must
// not mutate the store. The command layer maps a non-nil error to a non-zero
// exit code.
func TestPruneDaysOutOfRangeErrors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		days int
	}{
		{"zero_is_illegal", 0},
		{"negative", -1},
		{"above_max", MaxDays + 1},
		{"acceptance_99999", 99999},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := NewMemoryStore(
				tp(fixedNow.Add(-4000*24*time.Hour)),
				tp(fixedNow),
			)
			res, err := newTestPruner(store).Prune(ctx, c.days)
			if !errors.Is(err, ErrInvalidDays) {
				t.Fatalf("Prune(%d) err = %v, want ErrInvalidDays", c.days, err)
			}
			if res != (Result{}) {
				t.Fatalf("Prune(%d) res = %+v, want zero Result", c.days, res)
			}
			if ids := store.Snapshot(); len(ids) != 2 {
				t.Fatalf("Prune(%d) must not delete: rows=%v", c.days, ids)
			}
		})
	}
}

// TestPruneDaysZeroInvalid locks the 取舍 8 contract: --days=0 is INVALID (not
// a "do not prune" sentinel), so it returns a non-nil error (mapped to a
// non-zero exit code) and deletes nothing.
func TestPruneDaysZeroInvalid(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(tp(fixedNow.Add(-4000 * 24 * time.Hour)))

	res, err := newTestPruner(store).Prune(ctx, 0)
	if !errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Prune(0) err = %v, want ErrInvalidDays", err)
	}
	if res != (Result{}) {
		t.Fatalf("Prune(0) res = %+v, want zero Result", res)
	}
	if ids := store.Snapshot(); len(ids) != 1 {
		t.Fatalf("Prune(0) must not delete: rows=%v", ids)
	}
}

// TestPruneBoundaryInclusive locks the inclusive bounds: days=MinDays (1) and
// days=MaxDays (3650) are accepted and execute the delete (not rejected).
func TestPruneBoundaryInclusive(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		days int
	}{
		{"min_days", MinDays},
		{"max_days", MaxDays},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := NewMemoryStore(tp(fixedNow.Add(-4000 * 24 * time.Hour)))
			res, err := newTestPruner(store).Prune(ctx, c.days)
			if err != nil {
				t.Fatalf("Prune(%d) = %v, want nil (inclusive bound)", c.days, err)
			}
			if res.Deleted != 1 {
				t.Fatalf("Prune(%d) Deleted = %d, want 1", c.days, res.Deleted)
			}
		})
	}
}

// TestPruneNullCreatedAtSurvives locks the NULL contract: access_log.created_at
// is nullable (v11 migration), and a NULL created_at never matches
// `created_at < ?`, so NULL rows must survive the prune.
func TestPruneNullCreatedAtSurvives(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		nil,                                  // NULL created_at → survives (id 1)
		tp(fixedNow.Add(-4000*24*time.Hour)), // over-age → deleted (id 2)
	)

	res, err := newTestPruner(store).Prune(ctx, 30)
	if err != nil {
		t.Fatalf("Prune(30) = %v", err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Prune(30) Deleted = %d, want 1 (id 2 only)", res.Deleted)
	}
	ids := store.Snapshot()
	if len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("surviving ids = %v, want [1] (NULL created_at survives)", ids)
	}
}

// TestPruneTruncatesNowToSecond locks the second-precision cutoff: v11
// truncates clock->now() to integer seconds BEFORE subtracting days*86400, so a
// clock with a sub-second component must produce the same boundary as its
// truncated value — a row just inside the truncated boundary survives rather
// than being deleted by the sub-second remainder.
func TestPruneTruncatesNowToSecond(t *testing.T) {
	ctx := context.Background()
	sub := time.Date(2026, 12, 20, 12, 0, 0, 900_000_000, time.UTC) // 12:00:00.9
	// Row is 0.4s after the truncated cutoff (prev day 12:00:00) but 0.5s before
	// the un-truncated cutoff (prev day 12:00:00.9). Truncation keeps it inside
	// the window; without truncation it would be deleted.
	row := sub.Add(-24 * time.Hour).Add(-400 * time.Millisecond)

	p := New(NewMemoryStore(tp(row)))
	p.now = func() time.Time { return sub }

	res, err := p.Prune(ctx, 1)
	if err != nil {
		t.Fatalf("Prune(1) = %v", err)
	}
	if res.Deleted != 0 {
		t.Fatalf("Prune(1) Deleted = %d, want 0 (cutoff must truncate now to the second)", res.Deleted)
	}
}

// errStore is a Store stub whose method always fails with the same error. It
// pins the failure-path contract: a persistence error is returned verbatim and
// never rewritten into ErrInvalidDays or a fake-success Result.
type errStore struct{ err error }

func (e *errStore) DeleteOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.err
}

// TestPrunePropagatesStoreError pins that a store failure surfaces verbatim
// (the command must fail closed, not report success on a partial/no delete).
func TestPrunePropagatesStoreError(t *testing.T) {
	boom := errors.New("store unavailable")
	pruner := newTestPruner(&errStore{err: boom})
	res, err := pruner.Prune(context.Background(), 30)
	if err != boom {
		t.Fatalf("Prune store error = %v, want the raw error", err)
	}
	if res != (Result{}) {
		t.Fatalf("Prune res = %+v, want zero Result", res)
	}
}

// TestPruneMissingStore pins the mis-wiring contract: a nil store fails closed
// with errMissingDependency, never a panic or a fake success.
func TestPruneMissingStore(t *testing.T) {
	_, err := newTestPruner(nil).Prune(context.Background(), 30)
	if !errors.Is(err, errMissingDependency) {
		t.Fatalf("Prune(nil store) err = %v, want errMissingDependency", err)
	}
}
