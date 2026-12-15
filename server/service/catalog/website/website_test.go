package website

import (
	"context"
	"errors"
	"testing"
	"time"
)

func fixedNow() time.Time {
	return time.Date(2026, 12, 15, 20, 57, 40, 0, time.UTC)
}

// newSvc returns a service with a deterministic recycle clock plus its store.
func newSvc(seed ...Row) (*Service, *MemoryStore) {
	store := NewMemoryStore(seed...)
	svc := New(store)
	svc.now = fixedNow
	return svc, store
}

func TestStatusValid(t *testing.T) {
	cases := []struct {
		s    Status
		want bool
	}{
		{StatusPending, true},
		{StatusApproved, true},
		{Status(-1), false},
		{Status(2), false},
	}
	for _, c := range cases {
		if got := c.s.Valid(); got != c.want {
			t.Errorf("Status(%d).Valid() = %v, want %v", c.s, got, c.want)
		}
	}
}

func TestVisible(t *testing.T) {
	at := fixedNow()
	cases := []struct {
		name       string
		status     Status
		recycledAt *time.Time
		want       bool
	}{
		{"approved and not recycled", StatusApproved, nil, true},
		{"approved but recycled", StatusApproved, &at, false},
		{"pending and not recycled", StatusPending, nil, false},
		{"pending and recycled", StatusPending, &at, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Visible(c.status, c.recycledAt); got != c.want {
				t.Fatalf("Visible(%v, %v) = %v, want %v", c.status, c.recycledAt, got, c.want)
			}
		})
	}
}

func TestRecycleSetsTimestampOnNonRecycledRows(t *testing.T) {
	svc, store := newSvc(
		Row{ID: 1, Status: StatusApproved},
		Row{ID: 2, Status: StatusPending},
	)
	ctx := context.Background()

	got, err := svc.Recycle(ctx, []int32{1, 2})
	if err != nil {
		t.Fatalf("Recycle: %v", err)
	}
	if got != 2 {
		t.Fatalf("Recycle count = %d, want 2", got)
	}
	for _, id := range []int32{1, 2} {
		r := store.rows[id]
		if r.RecycledAt == nil {
			t.Fatalf("row %d recycled_at = nil, want set", id)
		}
		if !r.RecycledAt.Equal(fixedNow()) {
			t.Fatalf("row %d recycled_at = %v, want %v", id, r.RecycledAt, fixedNow())
		}
	}
}

func TestRecycleIgnoresAlreadyRecycledAndMissing(t *testing.T) {
	already := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, store := newSvc(
		Row{ID: 1, Status: StatusApproved},
		Row{ID: 2, Status: StatusApproved, RecycledAt: &already},
	)
	ctx := context.Background()

	// id 2 already recycled, id 99 missing: only id 1 is counted.
	got, err := svc.Recycle(ctx, []int32{1, 2, 99})
	if err != nil {
		t.Fatalf("Recycle: %v", err)
	}
	if got != 1 {
		t.Fatalf("Recycle count = %d, want 1", got)
	}
	if !store.rows[2].RecycledAt.Equal(already) {
		t.Fatalf("row 2 recycled_at changed to %v, want unchanged %v", store.rows[2].RecycledAt, already)
	}
}

func TestRecycleIsIdempotent(t *testing.T) {
	svc, _ := newSvc(Row{ID: 7, Status: StatusApproved})
	ctx := context.Background()

	if n, err := svc.Recycle(ctx, []int32{7}); err != nil || n != 1 {
		t.Fatalf("first Recycle = (%d, %v), want (1, nil)", n, err)
	}
	if n, err := svc.Recycle(ctx, []int32{7}); err != nil || n != 0 {
		t.Fatalf("second Recycle = (%d, %v), want (0, nil)", n, err)
	}
}

func TestRecycleEmptyIDs(t *testing.T) {
	svc, _ := newSvc(Row{ID: 1, Status: StatusApproved})
	if n, err := svc.Recycle(context.Background(), nil); err != nil || n != 0 {
		t.Fatalf("Recycle(nil) = (%d, %v), want (0, nil)", n, err)
	}
}

func TestRestoreClearsRecycledAt(t *testing.T) {
	at := fixedNow()
	svc, store := newSvc(
		Row{ID: 1, Status: StatusApproved, RecycledAt: &at},
		Row{ID: 2, Status: StatusApproved}, // not recycled -> untouched
	)
	ctx := context.Background()

	got, err := svc.Restore(ctx, []int32{1, 2, 99})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got != 1 {
		t.Fatalf("Restore count = %d, want 1", got)
	}
	if store.rows[1].RecycledAt != nil {
		t.Fatalf("row 1 recycled_at = %v, want nil", store.rows[1].RecycledAt)
	}
	if store.rows[2].RecycledAt != nil {
		t.Fatalf("row 2 recycled_at = %v, want nil (was already nil)", store.rows[2].RecycledAt)
	}
}

func TestRestoreEmptyIDs(t *testing.T) {
	at := fixedNow()
	svc, _ := newSvc(Row{ID: 1, Status: StatusApproved, RecycledAt: &at})
	if n, err := svc.Restore(context.Background(), nil); err != nil || n != 0 {
		t.Fatalf("Restore(nil) = (%d, %v), want (0, nil)", n, err)
	}
}

func TestDeleteRemovesOnlyRecycledRows(t *testing.T) {
	at := fixedNow()
	svc, store := newSvc(
		Row{ID: 1, Status: StatusApproved, RecycledAt: &at},
		Row{ID: 2, Status: StatusApproved, RecycledAt: &at},
	)
	ctx := context.Background()

	// id 99 does not exist and is ignored.
	got, err := svc.Delete(ctx, []int32{1, 99})
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got != 1 {
		t.Fatalf("Delete count = %d, want 1", got)
	}
	if _, ok := store.rows[1]; ok {
		t.Fatalf("row 1 still present, want physically deleted")
	}
	if _, ok := store.rows[2]; !ok {
		t.Fatalf("row 2 missing, want untouched")
	}
}

func TestDeleteRejectsWholeBatchWhenAnyLive(t *testing.T) {
	at := fixedNow()
	svc, store := newSvc(
		Row{ID: 1, Status: StatusApproved, RecycledAt: &at},
		Row{ID: 2, Status: StatusApproved}, // live -> triggers all-or-nothing reject
	)
	ctx := context.Background()

	_, err := svc.Delete(ctx, []int32{1, 2})
	if !errors.Is(err, ErrNotInRecycle) {
		t.Fatalf("Delete error = %v, want ErrNotInRecycle", err)
	}
	// All-or-nothing: even the recycled row 1 must remain.
	if _, ok := store.rows[1]; !ok {
		t.Fatalf("row 1 was deleted despite batch reject")
	}
	if _, ok := store.rows[2]; !ok {
		t.Fatalf("row 2 missing")
	}
}

func TestDeleteMissingOnlyReturnsZero(t *testing.T) {
	svc, _ := newSvc(Row{ID: 1, Status: StatusApproved})
	got, err := svc.Delete(context.Background(), []int32{404, 405})
	if err != nil {
		t.Fatalf("Delete(missing) error = %v, want nil", err)
	}
	if got != 0 {
		t.Fatalf("Delete(missing) count = %d, want 0", got)
	}
}

func TestRecycleThenRestoreFlipsVisibility(t *testing.T) {
	svc, _ := newSvc(Row{ID: 10, Status: StatusApproved})
	ctx := context.Background()

	if Visible(StatusApproved, nil) != true {
		t.Fatalf("sanity: approved+not-recycled must be visible")
	}

	if _, err := svc.Recycle(ctx, []int32{10}); err != nil {
		t.Fatalf("Recycle: %v", err)
	}
	// After recycle the row is no longer visible even though status=1.
	row := storeRow(t, svc, 10)
	if row.RecycledAt == nil {
		t.Fatalf("row 10 not recycled after Recycle")
	}
	if Visible(row.Status, row.RecycledAt) {
		t.Fatalf("Visible after recycle = true, want false")
	}

	if _, err := svc.Restore(ctx, []int32{10}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	row = storeRow(t, svc, 10)
	if !Visible(row.Status, row.RecycledAt) {
		t.Fatalf("Visible after restore = false, want true")
	}
}

func storeRow(t *testing.T, svc *Service, id int32) Row {
	t.Helper()
	s := svc.store.(*MemoryStore)
	r, ok := s.rows[id]
	if !ok {
		t.Fatalf("row %d missing", id)
	}
	return *r
}

// failingStore returns a fixed error from every method, simulating a storage
// failure (e.g. DB unreachable) for the error-propagation test.
type failingStore struct {
	err error
}

func (f failingStore) Recycle(context.Context, []int32, time.Time) (int, error) {
	return 0, f.err
}
func (f failingStore) Restore(context.Context, []int32) (int, error) {
	return 0, f.err
}
func (f failingStore) PurgeRecycled(context.Context, []int32) ([]int32, bool, error) {
	return nil, false, f.err
}

func TestStoreFailurePropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	svc := New(failingStore{err: boom})
	ctx := context.Background()

	if _, err := svc.Recycle(ctx, []int32{1}); !errors.Is(err, boom) {
		t.Fatalf("Recycle error = %v, want %v", err, boom)
	}
	if _, err := svc.Restore(ctx, []int32{1}); !errors.Is(err, boom) {
		t.Fatalf("Restore error = %v, want %v", err, boom)
	}
	if _, err := svc.Delete(ctx, []int32{1}); !errors.Is(err, boom) {
		t.Fatalf("Delete error = %v, want %v", err, boom)
	}
}
