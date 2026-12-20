package classrecount

import (
	"context"
	"errors"
	"testing"
)

// TestRecountSetsUseCountsFromReferences locks the core contract: use_count is
// rebuilt from content_class references — a referenced class gets its exact
// reference count (overwriting a stale value), and an unreferenced class is
// zeroed.
func TestRecountSetsUseCountsFromReferences(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Class{ID: 1, Name: "A", Mid: 1, UseCount: 999},
		Class{ID: 2, Name: "B", Mid: 1, UseCount: 7},
		Class{ID: 3, Name: "C", Mid: 2, UseCount: 0},
	)
	svc := New(store)

	store.AttachN(1, 3) // A: three references; B/C: none.
	store.AttachN(3, 2) // C: two references.

	if _, err := svc.Recount(ctx); err != nil {
		t.Fatalf("Recount: %v", err)
	}

	want := map[int32]int32{1: 3, 2: 0, 3: 2}
	for _, c := range store.Snapshot() {
		if c.UseCount != want[c.ID] {
			t.Fatalf("class %d use_count = %d, want %d", c.ID, c.UseCount, want[c.ID])
		}
	}
}

// TestRecountZeroesStaleCounts pins the zero-out-then-apply ordering: a class
// whose previous use_count was stale (e.g. not yet recounted after its
// references were removed) must be zeroed, not left at the old value.
func TestRecountZeroesStaleCounts(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Class{ID: 1, Name: "曾热门", Mid: 1, UseCount: 42},
	)
	svc := New(store)

	if _, err := svc.Recount(ctx); err != nil {
		t.Fatalf("Recount: %v", err)
	}

	got := store.Snapshot()
	if len(got) != 1 || got[0].UseCount != 0 {
		t.Fatalf("unreferenced class use_count = %+v, want 0", got)
	}
}

// TestRecountIdempotent pins that a second recount over unchanged references
// yields the same use_count (no drift, no double counting).
func TestRecountIdempotent(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Class{ID: 1, Name: "A", Mid: 1, UseCount: 0},
		Class{ID: 2, Name: "B", Mid: 1, UseCount: 99},
	)
	store.AttachN(1, 4)
	store.AttachN(2, 1)
	svc := New(store)

	first, err := svc.Recount(ctx)
	if err != nil {
		t.Fatalf("first Recount: %v", err)
	}
	second, err := svc.Recount(ctx)
	if err != nil {
		t.Fatalf("second Recount: %v", err)
	}
	if first != second {
		t.Fatalf("recount results differ: first=%+v second=%+v", first, second)
	}
	for _, c := range store.Snapshot() {
		want := map[int32]int32{1: 4, 2: 1}[c.ID]
		if c.UseCount != want {
			t.Fatalf("class %d use_count = %d after two recounts, want %d", c.ID, c.UseCount, want)
		}
	}
}

// TestRecountIgnoresOrphanReferences mirrors v11 recount's UPDATE ... WHERE id
// hitting zero rows: a content_class reference to a class_id that no longer
// exists must be ignored — not create a phantom class, not fail the recount,
// and not affect any existing class's count.
func TestRecountIgnoresOrphanReferences(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(Class{ID: 1, Name: "A", Mid: 1, UseCount: 0})
	store.AttachN(1, 2)
	store.AttachN(9999, 5) // orphan: no class with id 9999.
	svc := New(store)

	res, err := svc.Recount(ctx)
	if err != nil {
		t.Fatalf("Recount with orphan reference: %v, want nil", err)
	}
	got := store.Snapshot()
	if len(got) != 1 {
		t.Fatalf("orphan reference must not create a class: classes = %+v", got)
	}
	if got[0].ID != 1 || got[0].UseCount != 2 {
		t.Fatalf("class 1 = %+v, want UseCount=2 (orphan ignored)", got[0])
	}
	if res.Classes != 2 {
		t.Fatalf("Result.Classes = %d, want 2 (orphan id is still in the GROUP BY result)", res.Classes)
	}
}

// TestRecountResultCounts pins the observable Result: Classes is the number of
// distinct referenced class ids, References the total content_class rows.
func TestRecountResultCounts(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Class{ID: 1, Name: "A", Mid: 1, UseCount: 0},
		Class{ID: 2, Name: "B", Mid: 1, UseCount: 0},
	)
	store.AttachN(1, 3)
	store.AttachN(2, 1)
	svc := New(store)

	res, err := svc.Recount(ctx)
	if err != nil {
		t.Fatalf("Recount: %v", err)
	}
	if res.Classes != 2 || res.References != 4 {
		t.Fatalf("Result = %+v, want Classes=2 References=4", res)
	}
}

// errStore is a Store stub whose methods fail with configurable errors. It
// pins the fail-closed contract: a persistence error is returned verbatim and
// never rewritten into a success.
type errStore struct {
	countErr error
	setErr   error
}

func (e *errStore) CountReferences(context.Context) (map[int32]int32, error) {
	return nil, e.countErr
}
func (e *errStore) SetUseCounts(context.Context, map[int32]int32) error {
	return e.setErr
}

// TestRecountPropagatesStoreErrors pins fail-closed: a failure reading the
// reference counts, or writing the use counts, is surfaced verbatim (the
// command layer maps a non-nil error to a non-zero exit code), never swallowed.
func TestRecountPropagatesStoreErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("count_references_error", func(t *testing.T) {
		boom := errors.New("content_class read failed")
		_, err := New(&errStore{countErr: boom}).Recount(ctx)
		if !errors.Is(err, boom) {
			t.Fatalf("Recount err = %v, want the raw CountReferences error", err)
		}
	})

	t.Run("set_use_counts_error", func(t *testing.T) {
		boom := errors.New("class write failed")
		_, err := New(&errStore{setErr: boom}).Recount(ctx)
		if !errors.Is(err, boom) {
			t.Fatalf("Recount err = %v, want the raw SetUseCounts error", err)
		}
	})
}

// TestRecountNilStoreFailsClosed pins that a nil/unwired store is a visible
// failure (ErrStoreUnsupported → non-zero exit), never a silent no-op or a
// faked success.
func TestRecountNilStoreFailsClosed(t *testing.T) {
	ctx := context.Background()
	_, err := New(nil).Recount(ctx)
	if !errors.Is(err, ErrStoreUnsupported) {
		t.Fatalf("Recount(nil store) err = %v, want ErrStoreUnsupported", err)
	}
}

// TestRecountEmptyStoreSucceeds pins that a store with no classes and no
// references recounts successfully (zero classes, zero references) rather than
// erroring.
func TestRecountEmptyStoreSucceeds(t *testing.T) {
	ctx := context.Background()
	res, err := New(NewMemoryStore()).Recount(ctx)
	if err != nil {
		t.Fatalf("Recount(empty) = %v, want nil", err)
	}
	if res.Classes != 0 || res.References != 0 {
		t.Fatalf("Result = %+v, want zero Result", res)
	}
}
