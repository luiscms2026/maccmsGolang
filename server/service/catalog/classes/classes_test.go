package classes

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func newSvc(seed ...Class) (*Service, *MemoryStore) {
	store := NewMemoryStore(seed...)
	return New(store), store
}

func TestIsAllowedMid(t *testing.T) {
	allowed := map[Mid]bool{}
	for _, m := range AllowedMids {
		allowed[m] = true
	}
	for mid := Mid(-2); mid <= Mid(15); mid++ {
		want := allowed[mid]
		if got := IsAllowedMid(mid); got != want {
			t.Errorf("IsAllowedMid(%d) = %v, want %v", mid, got, want)
		}
	}
}

func TestCreateNormalizesAndStores(t *testing.T) {
	svc, store := newSvc()
	ctx := context.Background()

	c, err := svc.Create(ctx, "  热血   动作  ", Mid(1))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if c.Name != "热血 动作" {
		t.Fatalf("name = %q, want %q", c.Name, "热血 动作")
	}
	if c.Mid != Mid(1) {
		t.Fatalf("mid = %d, want 1", c.Mid)
	}
	if c.UseCount != 0 {
		t.Fatalf("use_count = %d, want 0", c.UseCount)
	}
	if c.ID <= 0 {
		t.Fatalf("id = %d, want positive", c.ID)
	}
	if _, found, _ := store.FindByID(ctx, c.ID); !found {
		t.Fatalf("class not persisted")
	}
}

func TestCreateDuplicateNameSameMid(t *testing.T) {
	svc, _ := newSvc()
	ctx := context.Background()

	if _, err := svc.Create(ctx, "动作", Mid(1)); err != nil {
		t.Fatalf("first Create: %v", err)
	}
	_, err := svc.Create(ctx, "动作", Mid(1))
	if !errors.Is(err, ErrClassNameDuplicate) {
		t.Fatalf("second Create error = %v, want ErrClassNameDuplicate", err)
	}
}

func TestCreateSameNameDifferentMidAllowed(t *testing.T) {
	svc, _ := newSvc()
	ctx := context.Background()

	if _, err := svc.Create(ctx, "动作", Mid(1)); err != nil {
		t.Fatalf("Create(mid=1): %v", err)
	}
	c, err := svc.Create(ctx, "动作", Mid(2))
	if err != nil {
		t.Fatalf("Create(mid=2): %v", err)
	}
	if c.Mid != Mid(2) {
		t.Fatalf("mid = %d, want 2", c.Mid)
	}
}

func TestCreateValidation(t *testing.T) {
	svc, _ := newSvc()
	ctx := context.Background()

	if _, err := svc.Create(ctx, "   ", Mid(1)); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("empty name error = %v, want ErrValidationFailed", err)
	}
	long := strings.Repeat("汉", nameMaxLength+1)
	if _, err := svc.Create(ctx, long, Mid(1)); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("over-long name error = %v, want ErrValidationFailed", err)
	}
	// nameMaxLength is the upper bound: 60 runes must be accepted.
	exact := strings.Repeat("汉", nameMaxLength)
	if _, err := svc.Create(ctx, exact, Mid(1)); err != nil {
		t.Fatalf("exactly-bound name error = %v, want nil", err)
	}
}

func TestCreateInvalidMid(t *testing.T) {
	svc, _ := newSvc()
	for _, mid := range []Mid{4, 5, 6, 7, 10, 13, -1} {
		if _, err := svc.Create(context.Background(), "动作", mid); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Create(mid=%d) error = %v, want ErrValidationFailed", mid, err)
		}
	}
}

// nameRaceStore lets the pre-check pass (FindByName reports false) while the
// store still reports a name conflict on Insert, simulating the uk_mid_name
// race window that v11 create() maps to class_name_duplicate instead of a 500.
type nameRaceStore struct {
	*MemoryStore
	findCalls int
}

func (s *nameRaceStore) FindByName(ctx context.Context, mid Mid, name string) (*Class, bool, error) {
	s.findCalls++
	if s.findCalls == 1 {
		return nil, false, nil
	}
	return s.MemoryStore.FindByName(ctx, mid, name)
}

func TestCreateMapsRaceNameConflictToDuplicate(t *testing.T) {
	store := NewMemoryStore(Class{ID: 1, Name: "动作", Mid: Mid(1)})
	svc := New(&nameRaceStore{MemoryStore: store})

	_, err := svc.Create(context.Background(), "动作", Mid(1))
	if !errors.Is(err, ErrClassNameDuplicate) {
		t.Fatalf("Create error = %v, want ErrClassNameDuplicate (race-mapped)", err)
	}
}

func TestUpdateRename(t *testing.T) {
	svc, store := newSvc(Class{ID: 1, Name: "动作", Mid: Mid(1)})
	ctx := context.Background()

	c, err := svc.Update(ctx, 1, "喜剧", Mid(1))
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if c.Name != "喜剧" || c.Mid != Mid(1) {
		t.Fatalf("updated = %+v, want name=喜剧 mid=1", c)
	}
	if _, found, _ := store.FindByName(ctx, Mid(1), "动作"); found {
		t.Fatalf("old name index not removed")
	}
}

func TestUpdateDuplicateName(t *testing.T) {
	svc, _ := newSvc(
		Class{ID: 1, Name: "动作", Mid: Mid(1)},
		Class{ID: 2, Name: "喜剧", Mid: Mid(1)},
	)
	_, err := svc.Update(context.Background(), 1, "喜剧", Mid(1))
	if !errors.Is(err, ErrClassNameDuplicate) {
		t.Fatalf("Update error = %v, want ErrClassNameDuplicate", err)
	}
}

func TestUpdateSelfNameAllowed(t *testing.T) {
	svc, _ := newSvc(Class{ID: 1, Name: "动作", Mid: Mid(1)})
	// Re-submitting its own name (even padded) must not self-collide.
	if _, err := svc.Update(context.Background(), 1, " 动作 ", Mid(1)); err != nil {
		t.Fatalf("Update(self): %v", err)
	}
}

func TestUpdateMidChangeAllowed(t *testing.T) {
	svc, store := newSvc(Class{ID: 1, Name: "动作", Mid: Mid(1)})
	c, err := svc.Update(context.Background(), 1, "动作", Mid(2))
	if err != nil {
		t.Fatalf("Update(mid change): %v", err)
	}
	if c.Mid != Mid(2) {
		t.Fatalf("mid = %d, want 2", c.Mid)
	}
	if _, found, _ := store.FindByName(context.Background(), Mid(2), "动作"); !found {
		t.Fatalf("new mid index missing")
	}
	if _, found, _ := store.FindByName(context.Background(), Mid(1), "动作"); found {
		t.Fatalf("old mid index not removed")
	}
}

func TestUpdateMidChangeReferenced(t *testing.T) {
	svc, store := newSvc(Class{ID: 1, Name: "动作", Mid: Mid(1)})
	store.Attach(1)

	_, err := svc.Update(context.Background(), 1, "动作", Mid(2))
	if !errors.Is(err, ErrClassMidLocked) {
		t.Fatalf("Update error = %v, want ErrClassMidLocked", err)
	}
	// Name-only rename on the same referenced row stays allowed.
	if _, err := svc.Update(context.Background(), 1, "动作片", Mid(1)); err != nil {
		t.Fatalf("Update(rename while referenced): %v", err)
	}
}

func TestUpdateUnknownID(t *testing.T) {
	svc, _ := newSvc()
	if _, err := svc.Update(context.Background(), 70000, "动作", Mid(1)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update error = %v, want ErrNotFound", err)
	}
}

func TestDeleteUnreferencedSucceeds(t *testing.T) {
	svc, store := newSvc(Class{ID: 1, Name: "待删", Mid: Mid(1)})
	if err := svc.Delete(context.Background(), []int32{1}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, found, _ := store.FindByID(context.Background(), 1); found {
		t.Fatalf("class not deleted")
	}
}

func TestDeleteReferencedRejected(t *testing.T) {
	svc, store := newSvc(Class{ID: 1, Name: "被引用", Mid: Mid(1)})
	store.Attach(1)

	err := svc.Delete(context.Background(), []int32{1})
	if !errors.Is(err, ErrClassInUse) {
		t.Fatalf("Delete error = %v, want ErrClassInUse", err)
	}
	if _, found, _ := store.FindByID(context.Background(), 1); !found {
		t.Fatalf("referenced class must not be deleted")
	}
}

func TestDeleteUnknownID(t *testing.T) {
	svc, _ := newSvc()
	if err := svc.Delete(context.Background(), []int32{70000}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete error = %v, want ErrNotFound", err)
	}
}

func TestDeleteDedupesIDs(t *testing.T) {
	svc, _ := newSvc(Class{ID: 1, Name: "去重", Mid: Mid(1)})
	// [id, id] must not be misread as "one id missing" → NotFound.
	if err := svc.Delete(context.Background(), []int32{1, 1}); err != nil {
		t.Fatalf("Delete([id,id]): %v", err)
	}
}

func TestDeleteRejectsWholeBatchWhenOneInUse(t *testing.T) {
	svc, store := newSvc(
		Class{ID: 1, Name: "a", Mid: Mid(1)},
		Class{ID: 2, Name: "b", Mid: Mid(1)},
	)
	store.Attach(2)

	err := svc.Delete(context.Background(), []int32{1, 2})
	if !errors.Is(err, ErrClassInUse) {
		t.Fatalf("Delete error = %v, want ErrClassInUse", err)
	}
	// All-or-nothing: even the unreferenced class 1 must remain.
	if _, found, _ := store.FindByID(context.Background(), 1); !found {
		t.Fatalf("batch delete must be atomic: unreferenced class 1 was removed")
	}
}

// failingStore returns a fixed error from every method, simulating a storage
// failure (e.g. DB unreachable) for the error-propagation test.
type failingStore struct {
	err error
}

func (f failingStore) FindByName(context.Context, Mid, string) (*Class, bool, error) {
	return nil, false, f.err
}
func (f failingStore) FindByID(context.Context, int32) (*Class, bool, error) {
	return nil, false, f.err
}
func (f failingStore) List(context.Context, *Mid) ([]Class, error) { return nil, f.err }
func (f failingStore) Insert(context.Context, string, Mid) (*Class, error) {
	return nil, f.err
}
func (f failingStore) Update(context.Context, int32, string, Mid) (*Class, error) {
	return nil, f.err
}
func (f failingStore) Referenced(context.Context, []int32) (bool, error) {
	return false, f.err
}
func (f failingStore) Delete(context.Context, []int32) error { return f.err }

func TestStoreFailurePropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	svc := New(failingStore{err: boom})
	ctx := context.Background()

	if _, err := svc.Create(ctx, "x", Mid(1)); !errors.Is(err, boom) {
		t.Fatalf("Create error = %v, want %v", err, boom)
	}
	if _, err := svc.Update(ctx, 1, "x", Mid(1)); !errors.Is(err, boom) {
		t.Fatalf("Update error = %v, want %v", err, boom)
	}
	if err := svc.Delete(ctx, []int32{1}); !errors.Is(err, boom) {
		t.Fatalf("Delete error = %v, want %v", err, boom)
	}
}
