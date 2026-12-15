package actor

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedNow returns a deterministic clock time for recycle timestamps.
func fixedNow() time.Time {
	return time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)
}

// at builds a pointer to a time value.
func at(t time.Time) *time.Time {
	return &t
}

func seededStore() *MemoryStore {
	recycledAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	return NewMemoryStore(
		Actor{ID: 1, Name: "alpha", Status: 1, UpdatedAt: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)},
		Actor{ID: 2, Name: "beta", Status: 1, UpdatedAt: time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC), RecycledAt: at(recycledAt)},
		Actor{ID: 3, Name: "gamma", Status: 0, UpdatedAt: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)},
	)
}

func TestListVisibilityAndOrder(t *testing.T) {
	svc := New(seededStore(), fixedNow)
	ctx := context.Background()

	visible, err := svc.List(ctx, false)
	if err != nil {
		t.Fatalf("List(false): %v", err)
	}
	if len(visible) != 2 {
		t.Fatalf("expected 2 visible actors, got %d", len(visible))
	}
	// Current query order is updated_at DESC, id DESC.
	if visible[0].ID != 3 || visible[1].ID != 1 {
		t.Fatalf("unexpected visible order: got ids [%d %d]", visible[0].ID, visible[1].ID)
	}
	for _, a := range visible {
		if a.Recycled() {
			t.Fatalf("visible list must not contain recycled actor %d", a.ID)
		}
	}

	recycled, err := svc.List(ctx, true)
	if err != nil {
		t.Fatalf("List(true): %v", err)
	}
	if len(recycled) != 1 || recycled[0].ID != 2 {
		t.Fatalf("expected exactly recycled actor 2, got %+v", recycled)
	}
}

func TestRecycleOnlyAffectsVisible(t *testing.T) {
	store := seededStore()
	svc := New(store, fixedNow)
	ctx := context.Background()

	// 1 is visible, 2 is already recycled, 4 does not exist.
	n, err := svc.Recycle(ctx, []int32{1, 2, 4})
	if err != nil {
		t.Fatalf("Recycle: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 row changed, got %d", n)
	}

	visible, err := svc.List(ctx, false)
	if err != nil {
		t.Fatalf("List(false): %v", err)
	}
	if len(visible) != 1 || visible[0].ID != 3 {
		t.Fatalf("after recycle expected only actor 3 visible, got %+v", visible)
	}

	recycled, err := svc.List(ctx, true)
	if err != nil {
		t.Fatalf("List(true): %v", err)
	}
	if len(recycled) != 2 {
		t.Fatalf("after recycle expected 2 recycled actors, got %+v", recycled)
	}
	byID := map[int32]Actor{}
	for _, a := range recycled {
		byID[a.ID] = a
	}
	if got := byID[1].RecycledAt; got == nil || !got.Equal(fixedNow()) {
		t.Fatalf("actor 1 recycled_at = %v, want %v", got, fixedNow())
	}
	// Actor 2 keeps its original recycle timestamp.
	if got := byID[2].RecycledAt; got == nil || got.Equal(fixedNow()) {
		t.Fatalf("actor 2 recycled_at must keep its original value, got %v", got)
	}
}

func TestRestoreOnlyAffectsRecycled(t *testing.T) {
	store := seededStore()
	svc := New(store, fixedNow)
	ctx := context.Background()

	// 2 is recycled, 1 is visible, 4 does not exist.
	n, err := svc.Restore(ctx, []int32{2, 1, 4})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 row changed, got %d", n)
	}

	recycled, err := svc.List(ctx, true)
	if err != nil {
		t.Fatalf("List(true): %v", err)
	}
	if len(recycled) != 0 {
		t.Fatalf("after restore expected no recycled actors, got %+v", recycled)
	}

	visible, err := svc.List(ctx, false)
	if err != nil {
		t.Fatalf("List(false): %v", err)
	}
	if len(visible) != 3 {
		t.Fatalf("after restore expected 3 visible actors, got %+v", visible)
	}
}

func TestRecycleRestoreRoundTrip(t *testing.T) {
	svc := New(seededStore(), fixedNow)
	ctx := context.Background()

	if n, err := svc.Recycle(ctx, []int32{3}); err != nil || n != 1 {
		t.Fatalf("Recycle: n=%d err=%v", n, err)
	}
	if n, err := svc.Restore(ctx, []int32{3}); err != nil || n != 1 {
		t.Fatalf("Restore: n=%d err=%v", n, err)
	}
	visible, err := svc.List(ctx, false)
	if err != nil {
		t.Fatalf("List(false): %v", err)
	}
	if len(visible) != 2 {
		t.Fatalf("after round trip expected 2 visible actors, got %+v", visible)
	}
	for _, a := range visible {
		if a.ID == 3 && a.Recycled() {
			t.Fatalf("actor 3 must be visible after round trip, got %+v", a)
		}
	}
}

func TestIdempotentRecycleAndRestore(t *testing.T) {
	svc := New(seededStore(), fixedNow)
	ctx := context.Background()

	// Re-cycling an already recycled row changes nothing.
	if n, err := svc.Recycle(ctx, []int32{2}); err != nil || n != 0 {
		t.Fatalf("recycle already-recycled: n=%d err=%v, want 0", n, err)
	}
	// Restoring an already visible row changes nothing.
	if n, err := svc.Restore(ctx, []int32{1}); err != nil || n != 0 {
		t.Fatalf("restore already-visible: n=%d err=%v, want 0", n, err)
	}
}

func TestEmptyIDsChangeNothing(t *testing.T) {
	svc := New(seededStore(), fixedNow)
	ctx := context.Background()

	if n, err := svc.Recycle(ctx, nil); err != nil || n != 0 {
		t.Fatalf("Recycle(nil): n=%d err=%v, want 0", n, err)
	}
	if n, err := svc.Restore(ctx, []int32{}); err != nil || n != 0 {
		t.Fatalf("Restore(empty): n=%d err=%v, want 0", n, err)
	}
	visible, err := svc.List(ctx, false)
	if err != nil {
		t.Fatalf("List(false): %v", err)
	}
	if len(visible) != 2 {
		t.Fatalf("empty-id calls must not change visibility, got %+v", visible)
	}
}

// failingStore returns a fixed error from every method, simulating a storage
// failure (e.g. DB unreachable) for the error-propagation test.
type failingStore struct {
	err error
}

func (f failingStore) ListVisible(context.Context) ([]Actor, error)  { return nil, f.err }
func (f failingStore) ListRecycled(context.Context) ([]Actor, error) { return nil, f.err }
func (f failingStore) SetRecycled(context.Context, []int32, time.Time) (int64, error) {
	return 0, f.err
}
func (f failingStore) ClearRecycled(context.Context, []int32) (int64, error) { return 0, f.err }

func TestStoreFailurePropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	svc := New(failingStore{err: boom}, fixedNow)
	ctx := context.Background()

	if _, err := svc.Recycle(ctx, []int32{1}); !errors.Is(err, boom) {
		t.Fatalf("Recycle error = %v, want %v", err, boom)
	}
	if _, err := svc.Restore(ctx, []int32{1}); !errors.Is(err, boom) {
		t.Fatalf("Restore error = %v, want %v", err, boom)
	}
	if _, err := svc.List(ctx, false); !errors.Is(err, boom) {
		t.Fatalf("List error = %v, want %v", err, boom)
	}
}
