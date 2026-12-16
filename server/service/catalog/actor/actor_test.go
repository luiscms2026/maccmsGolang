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
func (f failingStore) Find(context.Context, int32) (*Actor, error)           { return nil, f.err }
func (f failingStore) Create(context.Context, *Actor) (*Actor, error)        { return nil, f.err }
func (f failingStore) Update(context.Context, *Actor) (*Actor, error)        { return nil, f.err }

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
	if _, err := svc.Detail(ctx, 1); !errors.Is(err, boom) {
		t.Fatalf("Detail error = %v, want %v", err, boom)
	}
}

// typeByID builds a synthetic TypeLookup from an id -> TypeInfo table. A lookup
// for an id not in the table returns (nil, nil) (type does not exist).
func typeByID(rows map[int32]TypeInfo) TypeLookup {
	return func(_ context.Context, id int32) (*TypeInfo, error) {
		t, ok := rows[id]
		if !ok {
			return nil, nil
		}
		return &t, nil
	}
}

// crudStore seeds a store with a single visible actor (id 1) under a valid
// type (id 100, mid=8, pid=50).
func crudStore() *MemoryStore {
	return NewMemoryStore(
		Actor{ID: 1, TypeID: 100, TypeID1: 50, Name: "alpha", En: "alpha", Status: 1, UpdatedAt: fixedNow()},
	)
}

func crudTypes() TypeLookup {
	return typeByID(map[int32]TypeInfo{
		100: {Mid: MID, Pid: 50},
		200: {Mid: MID, Pid: 0},
		300: {Mid: 1, Pid: 0}, // wrong module
	})
}

func TestDetailFound(t *testing.T) {
	svc := New(crudStore(), fixedNow)
	got, err := svc.Detail(context.Background(), 1)
	if err != nil {
		t.Fatalf("Detail(1): %v", err)
	}
	if got.ID != 1 || got.Name != "alpha" || got.TypeID != 100 || got.TypeID1 != 50 {
		t.Fatalf("Detail(1) = %+v", got)
	}
}

func TestDetailNotFound(t *testing.T) {
	svc := New(crudStore(), fixedNow)
	_, err := svc.Detail(context.Background(), 99)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(99) err = %v, want ErrNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestCreateSuccess(t *testing.T) {
	store := crudStore()
	svc := NewWithTypes(store, fixedNow, crudTypes())
	ctx := context.Background()

	got, err := svc.Create(ctx, CreateInput{TypeID: 100, Name: "  delta  ", Status: 1, Level: 3})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.ID != 2 {
		t.Fatalf("Create assigned id = %d, want 2", got.ID)
	}
	if got.Name != "delta" {
		t.Fatalf("Create name = %q, want trimmed %q", got.Name, "delta")
	}
	if got.TypeID != 100 || got.TypeID1 != 50 {
		t.Fatalf("Create type = %d/%d, want 100/50 (derived pid)", got.TypeID, got.TypeID1)
	}
	if got.Status != 1 || got.Level != 3 {
		t.Fatalf("Create status/level = %d/%d, want 1/3", got.Status, got.Level)
	}

	// The row is visible (not recycled) and appears in the visible list.
	visible, err := svc.List(ctx, false)
	if err != nil {
		t.Fatalf("List(false): %v", err)
	}
	found := false
	for _, a := range visible {
		if a.ID == 2 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("created actor 2 missing from visible list: %+v", visible)
	}
}

func TestCreateMissingTypeID(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	// type_id 0 is absent/non-positive -> validation_failed.
	_, err := svc.Create(ctx, CreateInput{TypeID: 0, Name: "x"})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(type_id=0) err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeValidationFailed)
	}
}

func TestCreateNonexistentTypeID(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	// 999 does not exist in the type table -> actor_type_invalid (422).
	_, err := svc.Create(ctx, CreateInput{TypeID: 999, Name: "x"})
	if !errors.Is(err, ErrTypeInvalid) {
		t.Fatalf("Create(type_id=999) err = %v, want ErrTypeInvalid", err)
	}
	if Code(err) != CodeActorTypeInvalid {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeActorTypeInvalid)
	}
}

func TestCreateWrongMidTypeID(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	// 300 exists but belongs to mid=1 (vod) -> actor_type_invalid.
	_, err := svc.Create(ctx, CreateInput{TypeID: 300, Name: "x"})
	if !errors.Is(err, ErrTypeInvalid) {
		t.Fatalf("Create(type_id=300) err = %v, want ErrTypeInvalid", err)
	}
}

func TestCreateEmptyName(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	_, err := svc.Create(ctx, CreateInput{TypeID: 100, Name: "   "})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(empty name) err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateOutOfRangeLevel(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	if _, err := svc.Create(ctx, CreateInput{TypeID: 100, Name: "x", Level: 10}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(level=10) err = %v, want ErrValidationFailed", err)
	}
	if _, err := svc.Create(ctx, CreateInput{TypeID: 100, Name: "x", Level: -1}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(level=-1) err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateContractModeSkipsTypeLookup(t *testing.T) {
	// Without a type lookup wired, type_id existence/mid is not checked
	// (contract-test mode), but presence/positivity still is.
	svc := New(crudStore(), fixedNow)
	got, err := svc.Create(context.Background(), CreateInput{TypeID: 777, Name: "y"})
	if err != nil {
		t.Fatalf("Create(contract) err = %v, want nil", err)
	}
	if got.TypeID != 777 {
		t.Fatalf("Create(contract) type_id = %d, want 777", got.TypeID)
	}
}

func TestUpdateSuccessAndIdempotent(t *testing.T) {
	store := crudStore()
	svc := NewWithTypes(store, fixedNow, crudTypes())
	ctx := context.Background()

	// Partial update: only name and type_id change; en/status keep their
	// existing values.
	name := "renamed"
	newType := int32(200)
	got, err := svc.Update(ctx, 1, UpdateInput{Name: &name, TypeID: &newType})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Name != "renamed" || got.TypeID != 200 || got.TypeID1 != 0 {
		t.Fatalf("Update = %+v, want name=renamed type_id=200 type_id_1=0", got)
	}
	if got.En != "alpha" || got.Status != 1 {
		t.Fatalf("Update must keep unsubmitted fields: en=%q status=%d", got.En, got.Status)
	}

	// Re-applying the same input is idempotent (fields unchanged, no error).
	again, err := svc.Update(ctx, 1, UpdateInput{Name: &name, TypeID: &newType})
	if err != nil {
		t.Fatalf("Update (replay): %v", err)
	}
	if again.Name != got.Name || again.TypeID != got.TypeID || again.TypeID1 != got.TypeID1 || again.En != got.En {
		t.Fatalf("Update replay changed fields: first %+v then %+v", got, again)
	}
}

func TestUpdateAbsentTypeIDKeepsExisting(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	name := "n2"
	got, err := svc.Update(ctx, 1, UpdateInput{Name: &name})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.TypeID != 100 || got.TypeID1 != 50 {
		t.Fatalf("Update must keep existing type_id when absent: got %d/%d", got.TypeID, got.TypeID1)
	}
	if got.Name != "n2" {
		t.Fatalf("Update name = %q, want n2", got.Name)
	}
}

func TestUpdateInvalidTypeID(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	bad := int32(999)
	_, err := svc.Update(ctx, 1, UpdateInput{TypeID: &bad})
	if !errors.Is(err, ErrTypeInvalid) {
		t.Fatalf("Update(type_id=999) err = %v, want ErrTypeInvalid", err)
	}
	if Code(err) != CodeActorTypeInvalid {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeActorTypeInvalid)
	}
}

func TestUpdateEmptyNameFails(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	name := "  "
	if _, err := svc.Update(ctx, 1, UpdateInput{Name: &name}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Update(empty name) err = %v, want ErrValidationFailed", err)
	}
}

func TestUpdateMissingRow(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	if _, err := svc.Update(ctx, 99, UpdateInput{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(99) err = %v, want ErrNotFound", err)
	}
}

func TestUpdateRecycledRowNotFound(t *testing.T) {
	recycledAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	store := NewMemoryStore(
		Actor{ID: 1, TypeID: 100, TypeID1: 50, Name: "alpha", UpdatedAt: fixedNow(), RecycledAt: at(recycledAt)},
	)
	svc := NewWithTypes(store, fixedNow, crudTypes())

	if _, err := svc.Update(context.Background(), 1, UpdateInput{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(recycled) err = %v, want ErrNotFound", err)
	}
}

func TestUpdateLevelOutOfRange(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	level := int8(10)
	if _, err := svc.Update(ctx, 1, UpdateInput{Level: &level}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Update(level=10) err = %v, want ErrValidationFailed", err)
	}
}

func TestTypeLookupErrorPropagates(t *testing.T) {
	sentinel := errors.New("db down")
	svc := NewWithTypes(crudStore(), fixedNow, func(_ context.Context, _ int32) (*TypeInfo, error) {
		return nil, sentinel
	})

	if _, err := svc.Create(context.Background(), CreateInput{TypeID: 100, Name: "x"}); !errors.Is(err, sentinel) {
		t.Fatalf("Create type-lookup error = %v, want sentinel", err)
	}
}

func TestCodeUnknown(t *testing.T) {
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(unknown) = %q, want empty", got)
	}
}

// TestD03 is the actor-slice acceptance umbrella. It wires the four v11 admin
// endpoints this slice backs (reference/raw/trace.tsv): V19155 (list), V19230
// (create), V19359 (detail), V19390 (update). The HTTP routing, bearerAuth and
// shared envelope that turn these into the full 200/401/403/404/422 contract
// are the integrator's job; here the service-level success and failure
// branches are exercised so `-run '^TestD03$'` is never an empty run.
func TestD03(t *testing.T) {
	t.Run("V19155", func(t *testing.T) {
		t.Run("list_excludes_recycled_rows", testActorListV19155)
	})
	t.Run("V19230", func(t *testing.T) {
		t.Run("create_nonexistent_type_id_422", testActorCreateV19230)
	})
	t.Run("V19359", func(t *testing.T) {
		t.Run("detail_not_found_404", testActorDetailV19359)
	})
	t.Run("V19390", func(t *testing.T) {
		t.Run("update_idempotent", testActorUpdateV19390)
	})
}

func testActorListV19155(t *testing.T) {
	svc := New(seededStore(), fixedNow)
	visible, err := svc.List(context.Background(), false)
	if err != nil {
		t.Fatalf("List(false): %v", err)
	}
	for _, a := range visible {
		if a.Recycled() {
			t.Fatalf("List(false) must not contain recycled actor %d", a.ID)
		}
	}
	if len(visible) != 2 {
		t.Fatalf("List(false) = %d rows, want 2 (actor 2 is recycled)", len(visible))
	}
}

func testActorCreateV19230(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	// Negative: a type_id that does not hit the type table -> actor_type_invalid
	// (422). The service maps the machine code via Code.
	_, err := svc.Create(ctx, CreateInput{TypeID: 999, Name: "x"})
	if !errors.Is(err, ErrTypeInvalid) {
		t.Fatalf("Create(type_id=999) err = %v, want ErrTypeInvalid", err)
	}
	if Code(err) != CodeActorTypeInvalid {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeActorTypeInvalid)
	}

	// Positive: a valid type_id persists with the derived parent.
	got, err := svc.Create(ctx, CreateInput{TypeID: 100, Name: "delta"})
	if err != nil {
		t.Fatalf("Create(valid) err = %v, want nil", err)
	}
	if got.TypeID != 100 || got.TypeID1 != 50 {
		t.Fatalf("Create(valid) type = %d/%d, want 100/50", got.TypeID, got.TypeID1)
	}
}

func testActorDetailV19359(t *testing.T) {
	svc := New(crudStore(), fixedNow)
	ctx := context.Background()

	if got, err := svc.Detail(ctx, 1); err != nil || got.Name != "alpha" {
		t.Fatalf("Detail(1) = %+v, %v", got, err)
	}
	// Negative: a missing id maps to not_found (404).
	if _, err := svc.Detail(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(99) err = %v, want ErrNotFound", err)
	}
}

func testActorUpdateV19390(t *testing.T) {
	svc := NewWithTypes(crudStore(), fixedNow, crudTypes())
	ctx := context.Background()

	name := "renamed"
	newType := int32(200)
	first, err := svc.Update(ctx, 1, UpdateInput{Name: &name, TypeID: &newType})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	// Re-applying the same patch is idempotent: same persisted fields, no error.
	second, err := svc.Update(ctx, 1, UpdateInput{Name: &name, TypeID: &newType})
	if err != nil {
		t.Fatalf("Update (replay): %v", err)
	}
	if first.Name != second.Name || first.TypeID != second.TypeID || first.TypeID1 != second.TypeID1 || first.En != second.En {
		t.Fatalf("Update not idempotent: first %+v then %+v", first, second)
	}
}
