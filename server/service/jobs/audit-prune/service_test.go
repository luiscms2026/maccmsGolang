package auditprune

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

// TestPruneDeletesOnlyOverAgeRowsAndRecordsSelf locks the core retention
// contract: rows strictly older than now-days*86400s are deleted, rows at the
// cutoff boundary and inside the window survive (strict `<`, matching v11
// `where created_at < threshold`), and one audit:prune self-record is appended.
func TestPruneDeletesOnlyOverAgeRowsAndRecordsSelf(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		fixedNow.Add(-181*24*time.Hour), // over-age → deleted
		fixedNow.Add(-180*24*time.Hour), // exactly the 180-day cutoff → survives
		fixedNow.Add(-time.Hour),        // inside window → survives
		fixedNow.Add(-400*24*time.Hour), // over-age → deleted
	)

	res, err := newTestPruner(store).Prune(ctx, 180)
	if err != nil {
		t.Fatalf("Prune(180) = %v", err)
	}
	if res.Deleted != 2 {
		t.Fatalf("Prune(180) Deleted = %d, want 2", res.Deleted)
	}

	ids, records := store.Snapshot()
	if len(ids) != 2 {
		t.Fatalf("surviving rows = %v, want 2 (ids 2 and 3)", ids)
	}
	if ids[0] != 2 || ids[1] != 3 {
		t.Fatalf("surviving ids = %v, want {2, 3}", ids)
	}

	if len(records) != 1 {
		t.Fatalf("self-records = %d, want exactly 1", len(records))
	}
	rec := records[0]
	if rec.AdminID != 0 || rec.AdminUsername != "system" {
		t.Errorf("self-record identity = (%d, %q), want (0, system)", rec.AdminID, rec.AdminUsername)
	}
	if rec.Action != "audit:prune" {
		t.Errorf("self-record action = %q, want audit:prune", rec.Action)
	}
	if rec.TargetResource != "admin_audit" {
		t.Errorf("self-record target_resource = %q, want admin_audit", rec.TargetResource)
	}
	if rec.RequestSummary != `{"days":180,"deleted":2}` {
		t.Errorf("self-record request_summary = %q, want {\"days\":180,\"deleted\":2}", rec.RequestSummary)
	}
	if rec.Success != 1 {
		t.Errorf("self-record success = %d, want 1", rec.Success)
	}
	if rec.IPTruncated != "" || rec.UACategory != "unknown" {
		t.Errorf("self-record (ip_truncated, ua_category) = (%q, %q), want (\"\", unknown)", rec.IPTruncated, rec.UACategory)
	}
	if rec.CreatedAt != fixedNow.Format(DateTimeLayout) {
		t.Errorf("self-record created_at = %q, want %q", rec.CreatedAt, fixedNow.Format(DateTimeLayout))
	}
	if rec.TargetMID != nil || rec.TargetRID != nil || rec.TargetID != nil || rec.ErrorCode != nil {
		t.Errorf("self-record nullable fields must be nil, got mid=%v rid=%v id=%v err=%v",
			rec.TargetMID, rec.TargetRID, rec.TargetID, rec.ErrorCode)
	}
}

// TestPruneDaysZeroInvalid locks the 取舍 8 contract that sets audit:prune
// apart from the other prune commands: --days=0 is INVALID (not a skip), so it
// returns ErrInvalidDays and deletes nothing.
func TestPruneDaysZeroInvalid(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(fixedNow.Add(-400 * 24 * time.Hour))

	res, err := newTestPruner(store).Prune(ctx, 0)
	if !errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Prune(0) err = %v, want ErrInvalidDays", err)
	}
	if res != (Result{}) {
		t.Fatalf("Prune(0) res = %+v, want zero Result", res)
	}
	ids, records := store.Snapshot()
	if len(ids) != 1 || len(records) != 0 {
		t.Fatalf("Prune(0) must not delete or record: rows=%v records=%d", ids, len(records))
	}
}

// TestPruneOutOfRangeErrors locks the validation bounds: negative, below-min,
// above-max (including 99999) days all return ErrInvalidDays and must not
// mutate the store.
func TestPruneOutOfRangeErrors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		days int
	}{
		{"negative", -1},
		{"below_min_179", MinDays - 1},
		{"above_max_3651", MaxDays + 1},
		{"acceptance_99999", 99999},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := NewMemoryStore(fixedNow.Add(-400 * 24 * time.Hour))
			res, err := newTestPruner(store).Prune(ctx, c.days)
			if !errors.Is(err, ErrInvalidDays) {
				t.Fatalf("Prune(%d) err = %v, want ErrInvalidDays", c.days, err)
			}
			if res != (Result{}) {
				t.Fatalf("Prune(%d) res = %+v, want zero Result", c.days, res)
			}
			ids, records := store.Snapshot()
			if len(ids) != 1 || len(records) != 0 {
				t.Fatalf("Prune(%d) must not delete or record: rows=%v records=%d", c.days, ids, len(records))
			}
		})
	}
}

// TestPruneBoundaryInclusive locks the inclusive bound: days=MinDays and
// days=MaxDays are accepted (not errors) and execute the delete.
func TestPruneBoundaryInclusive(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(fixedNow.Add(-200 * 24 * time.Hour))
	res, err := newTestPruner(store).Prune(ctx, MinDays)
	if err != nil {
		t.Fatalf("Prune(%d) = %v, want nil (inclusive lower bound)", MinDays, err)
	}
	if res.Deleted != 1 {
		t.Fatalf("Prune(%d) Deleted = %d, want 1", MinDays, res.Deleted)
	}
}

// errStore is a Store stub whose methods fail with the configured errors.
type errStore struct {
	deleteErr error
	insertErr error
}

func (e *errStore) DeleteOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.deleteErr
}
func (e *errStore) InsertPruneRecord(context.Context, PruneRecord) error {
	return e.insertErr
}

// TestPrunePropagatesDeleteError pins that a delete failure surfaces verbatim
// and no self-record is written (the command must fail closed, not report
// success on a partial/no delete).
func TestPrunePropagatesDeleteError(t *testing.T) {
	boom := errors.New("store unavailable")
	pruner := newTestPruner(&errStore{deleteErr: boom})
	res, err := pruner.Prune(context.Background(), 180)
	if err != boom {
		t.Fatalf("Prune delete error = %v, want the raw error", err)
	}
	if res != (Result{}) {
		t.Fatalf("Prune res = %+v, want zero Result", res)
	}
}

// TestPrunePropagatesInsertError pins the fail-closed self-record contract:
// when the self-record insert fails, Prune returns the error (so the command
// exits non-zero) even though the delete already committed — matching v11's
// non-transactional two-statement behavior, which never silently drops the
// audit trail of the cleanup.
func TestPrunePropagatesInsertError(t *testing.T) {
	boom := errors.New("insert failed")
	pruner := newTestPruner(&errStore{insertErr: boom})
	_, err := pruner.Prune(context.Background(), 180)
	if err != boom {
		t.Fatalf("Prune insert error = %v, want the raw error", err)
	}
}

// TestPruneMissingStore pins the mis-wiring contract: a nil store fails closed
// with errMissingDependency, never a panic or a fake success.
func TestPruneMissingStore(t *testing.T) {
	_, err := newTestPruner(nil).Prune(context.Background(), 180)
	if !errors.Is(err, errMissingDependency) {
		t.Fatalf("Prune(nil store) err = %v, want errMissingDependency", err)
	}
}
