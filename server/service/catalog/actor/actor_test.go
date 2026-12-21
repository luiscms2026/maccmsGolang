package actor

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// fixedNow returns a deterministic clock time.
func fixedNow() time.Time {
	return time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)
}

func at(t time.Time) *time.Time { return &t }

func ptrInt32(v int32) *int32 { return &v }
func ptrInt8(v int8) *int8    { return &v }
func ptrBool(b bool) *bool    { return &b }

// seededStore returns a store with visible and recycled actors under known
// updated_at times for order assertions.
func seededStore() *MemoryStore {
	recycledAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	return NewMemoryStore(
		Actor{ID: 1, Name: "alpha", En: "alpha", Status: 1, Level: 1, UpdatedAt: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)},
		Actor{ID: 2, Name: "beta", Status: 1, UpdatedAt: time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC), RecycledAt: at(recycledAt)},
		Actor{ID: 3, Name: "gamma", Status: 0, UpdatedAt: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)},
	)
}

// crudStore seeds a single visible actor (id 1) under a valid type
// (id 100, mid=8, pid=50).
func crudStore() *MemoryStore {
	return NewMemoryStore(
		Actor{ID: 1, TypeID: 100, TypeID1: 50, Name: "alpha", En: "alpha", Status: 1, UpdatedAt: fixedNow()},
	)
}

func crudTypes() TypeLookup {
	return typeByID(map[int32]TypeRef{
		100: {ID: 100, Mid: MID, Pid: 50},
		200: {ID: 200, Mid: MID, Pid: 0},
		300: {ID: 300, Mid: 1, Pid: 0}, // wrong module
	})
}

// typeByID builds a synthetic TypeLookup from an id -> TypeRef table.
func typeByID(rows map[int32]TypeRef) TypeLookup {
	return func(_ context.Context, id int32) (*TypeRef, error) {
		t, ok := rows[id]
		if !ok {
			return nil, nil
		}
		return &t, nil
	}
}

func newCRUDManager(store Store, types TypeLookup) *Manager {
	return NewManager(store, WithNow(fixedNow), WithTypes(types))
}

func TestListVisibilityAndOrder(t *testing.T) {
	m := newCRUDManager(seededStore(), nil)
	ctx := context.Background()

	items, total, err := m.List(ctx, Filter{}, Query{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("List total/len = %d/%d, want 2/2 (actor 2 recycled)", total, len(items))
	}
	// Order: updated_at DESC, id DESC -> [3, 1].
	if items[0].ID != 3 || items[1].ID != 1 {
		t.Fatalf("unexpected order: [%d %d]", items[0].ID, items[1].ID)
	}

	recycled, total, err := m.List(ctx, Filter{Recycle: true}, Query{})
	if err != nil {
		t.Fatalf("List(recycle): %v", err)
	}
	if total != 1 || len(recycled) != 1 || recycled[0].ID != 2 {
		t.Fatalf("recycle list = %+v total=%d, want [2]/1", recycled, total)
	}
}

func TestListFiltersAndPagination(t *testing.T) {
	m := newCRUDManager(seededStore(), nil)
	ctx := context.Background()

	// status filter.
	items, total, err := m.List(ctx, Filter{Status: ptrInt8(1)}, Query{})
	if err != nil {
		t.Fatalf("List(status): %v", err)
	}
	if total != 1 || items[0].ID != 1 {
		t.Fatalf("status filter = %+v/%d, want [1]/1", items, total)
	}

	// wd filter (case-insensitive substring).
	items, total, _ = m.List(ctx, Filter{Wd: ptrString("AL")}, Query{})
	if total != 1 || items[0].ID != 1 {
		t.Fatalf("wd filter = %+v/%d, want [1]/1", items, total)
	}

	// pagination: page 2 of per_page 1 over 2 visible rows -> id 1.
	items, total, _ = m.List(ctx, Filter{}, Query{Page: 2, PerPage: 1})
	if total != 2 || len(items) != 1 || items[0].ID != 1 {
		t.Fatalf("page 2 = %+v/%d, want [1]/2", items, total)
	}
}

func ptrString(s string) *string { return &s }

func TestDetailFoundAndNotFound(t *testing.T) {
	m := newCRUDManager(crudStore(), nil)
	ctx := context.Background()

	got, err := m.Detail(ctx, 1)
	if err != nil {
		t.Fatalf("Detail(1): %v", err)
	}
	if got.ID != 1 || got.Name != "alpha" || got.TypeID != 100 || got.TypeID1 != 50 {
		t.Fatalf("Detail(1) = %+v", got)
	}

	_, err = m.Detail(ctx, 99)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(99) err = %v, want ErrNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestCreateSuccess(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	ctx := context.Background()

	got, err := m.Create(ctx, Input{
		TypeID: Some[int32](100),
		Name:   Some("  delta  "),
		Status: Some[int8](1),
		Level:  Some[int8](3),
		En:     Some("delta"),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.ID != 2 {
		t.Fatalf("Create id = %d, want 2", got.ID)
	}
	if got.Name != "delta" || got.TypeID != 100 || got.TypeID1 != 50 {
		t.Fatalf("Create name/type = %q %d/%d, want delta 100/50", got.Name, got.TypeID, got.TypeID1)
	}
	if got.Status != 1 || got.Level != 3 {
		t.Fatalf("Create status/level = %d/%d, want 1/3", got.Status, got.Level)
	}
	// Letter derived from en "delta" -> "D".
	if got.Letter != "D" {
		t.Fatalf("Create letter = %q, want D", got.Letter)
	}
}

func TestCreateEnPinyinFallback(t *testing.T) {
	m := NewManager(crudStore(),
		WithNow(fixedNow),
		WithTypes(crudTypes()),
		WithPinyin(func(name string, maxLen int) string { return "zhang-san" }),
	)
	got, err := m.Create(context.Background(), Input{
		TypeID: Some[int32](100),
		Name:   Some("张三"),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.En != "zhang-san" {
		t.Fatalf("Create en = %q, want pinyin fallback zhang-san", got.En)
	}
	// Letter derived from en "zhang-san" -> "Z".
	if got.Letter != "Z" {
		t.Fatalf("Create letter = %q, want Z", got.Letter)
	}
}

func TestCreateBlurbFallbackFromContent(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	got, err := m.Create(context.Background(), Input{
		TypeID:  Some[int32](100),
		Name:    Some("x"),
		Content: Some("<p>hello   world</p>"),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Whitespace collapsed from the raw content (strip_tags is the sanitizer's
	// concern, not re-modeled here).
	if got.Blurb != "<p>hello world</p>" {
		t.Fatalf("Create blurb = %q, want whitespace-collapsed content", got.Blurb)
	}
}

func TestCreateMissingTypeID(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	if _, err := m.Create(context.Background(), Input{Name: Some("x")}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(no type_id) err = %v, want ErrValidationFailed", err)
	}
	// Explicit null type_id is also validation_failed.
	if _, err := m.Create(context.Background(), Input{TypeID: Null[int32](), Name: Some("x")}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(null type_id) err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateNonexistentTypeID(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	_, err := m.Create(context.Background(), Input{TypeID: Some[int32](999), Name: Some("x")})
	if !errors.Is(err, ErrTypeInvalid) {
		t.Fatalf("Create(type_id=999) err = %v, want ErrTypeInvalid", err)
	}
	if Code(err) != CodeActorTypeInvalid {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeActorTypeInvalid)
	}
}

func TestCreateWrongMidTypeID(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	if _, err := m.Create(context.Background(), Input{TypeID: Some[int32](300), Name: Some("x")}); !errors.Is(err, ErrTypeInvalid) {
		t.Fatalf("Create(type_id=300) err = %v, want ErrTypeInvalid", err)
	}
}

func TestCreateEmptyName(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	if _, err := m.Create(context.Background(), Input{TypeID: Some[int32](100), Name: Some("   ")}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(empty name) err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateOutOfRangeLevel(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	if _, err := m.Create(context.Background(), Input{TypeID: Some[int32](100), Name: Some("x"), Level: Some[int8](10)}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(level=10) err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateContentTooLong(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	if _, err := m.Create(context.Background(), Input{TypeID: Some[int32](100), Name: Some("x"), Content: Some(strings.Repeat("a", ContentMaxBytes+1))}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(content too long) err = %v, want ErrValidationFailed", err)
	}
}

func TestCreatePicBadScheme(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	if _, err := m.Create(context.Background(), Input{TypeID: Some[int32](100), Name: Some("x"), Pic: Some("javascript:alert(1)")}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(pic bad scheme) err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateJumpURLInvalid(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	if _, err := m.Create(context.Background(), Input{TypeID: Some[int32](100), Name: Some("x"), JumpURL: Some("//evil.com")}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(jump_url //) err = %v, want ErrValidationFailed", err)
	}
}

func TestUpdateSuccessAndIdempotent(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	ctx := context.Background()

	got, err := m.Update(ctx, 1, Input{Name: Some("renamed"), TypeID: Some[int32](200)})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Name != "renamed" || got.TypeID != 200 || got.TypeID1 != 0 {
		t.Fatalf("Update = name=%q type=%d/%d, want renamed 200/0", got.Name, got.TypeID, got.TypeID1)
	}
	if got.En != "alpha" || got.Status != 1 {
		t.Fatalf("Update must keep unsubmitted fields: en=%q status=%d", got.En, got.Status)
	}

	again, err := m.Update(ctx, 1, Input{Name: Some("renamed"), TypeID: Some[int32](200)})
	if err != nil {
		t.Fatalf("Update replay: %v", err)
	}
	if again.Name != got.Name || again.TypeID != got.TypeID || again.En != got.En {
		t.Fatalf("Update not idempotent: %+v then %+v", got, again)
	}
}

func TestUpdateAbsentTypeIDKeepsExisting(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	got, err := m.Update(context.Background(), 1, Input{Name: Some("n2")})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.TypeID != 100 || got.TypeID1 != 50 || got.Name != "n2" {
		t.Fatalf("Update = %d/%d %q, want 100/50 n2", got.TypeID, got.TypeID1, got.Name)
	}
}

func TestUpdateInvalidTypeID(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	if _, err := m.Update(context.Background(), 1, Input{TypeID: Some[int32](999)}); !errors.Is(err, ErrTypeInvalid) {
		t.Fatalf("Update(type_id=999) err = %v, want ErrTypeInvalid", err)
	}
}

func TestUpdateMissingAndRecycled(t *testing.T) {
	m := newCRUDManager(crudStore(), crudTypes())
	if _, err := m.Update(context.Background(), 99, Input{Name: Some("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(99) err = %v, want ErrNotFound", err)
	}

	recycledAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	store := NewMemoryStore(
		Actor{ID: 7, TypeID: 100, TypeID1: 50, Name: "r", UpdatedAt: fixedNow(), RecycledAt: at(recycledAt)},
	)
	rm := newCRUDManager(store, crudTypes())
	if _, err := rm.Update(context.Background(), 7, Input{Name: Some("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(recycled) err = %v, want ErrNotFound", err)
	}
}

func TestUpdateMadeAtThreeState(t *testing.T) {
	ts := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	store := NewMemoryStore(Actor{ID: 1, TypeID: 100, TypeID1: 50, Name: "a", UpdatedAt: fixedNow(), MadeAt: at(ts)})
	m := newCRUDManager(store, crudTypes())
	ctx := context.Background()

	// Absent keeps the existing made_at.
	got, err := m.Update(ctx, 1, Input{Name: Some("x")})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.MadeAt == nil || !got.MadeAt.Equal(ts) {
		t.Fatalf("Update absent made_at = %v, want kept %v", got.MadeAt, ts)
	}

	// Explicit null clears it.
	got, err = m.Update(ctx, 1, Input{MadeAt: Null[time.Time]()})
	if err != nil {
		t.Fatalf("Update null made_at: %v", err)
	}
	if got.MadeAt != nil {
		t.Fatalf("Update null made_at = %v, want nil", got.MadeAt)
	}

	// A concrete value sets it.
	nt := time.Date(2021, 2, 3, 4, 5, 6, 0, time.UTC)
	got, err = m.Update(ctx, 1, Input{MadeAt: Some(nt)})
	if err != nil {
		t.Fatalf("Update made_at: %v", err)
	}
	if got.MadeAt == nil || !got.MadeAt.Equal(nt) {
		t.Fatalf("Update made_at = %v, want %v", got.MadeAt, nt)
	}
}

func TestUpdateUptimeFalseKeepsUpdatedAt(t *testing.T) {
	store := crudStore()
	orig := store.actors[1].UpdatedAt
	m := newCRUDManager(store, crudTypes())

	got, err := m.Update(context.Background(), 1, Input{Name: Some("x"), Uptime: ptrBool(false)})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !got.UpdatedAt.Equal(orig) {
		t.Fatalf("uptime=false updated_at = %v, want kept %v", got.UpdatedAt, orig)
	}

	got, err = m.Update(context.Background(), 1, Input{Name: Some("y"), Uptime: ptrBool(true)})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !got.UpdatedAt.Equal(fixedNow()) {
		t.Fatalf("uptime=true updated_at = %v, want %v", got.UpdatedAt, fixedNow())
	}
}

// failingStore returns a fixed error from every method.
type failingStore struct{ err error }

func (f failingStore) Find(context.Context, int32) (*Actor, error) { return nil, f.err }
func (f failingStore) List(context.Context, Filter, Query) ([]ListItem, int64, error) {
	return nil, 0, f.err
}
func (f failingStore) Create(context.Context, *Actor) (*Actor, error) { return nil, f.err }
func (f failingStore) Update(context.Context, *Actor) (*Actor, error) { return nil, f.err }

func TestStoreFailurePropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	m := NewManager(failingStore{err: boom}, WithNow(fixedNow))
	ctx := context.Background()

	if _, err := m.Detail(ctx, 1); !errors.Is(err, boom) {
		t.Fatalf("Detail error = %v, want %v", err, boom)
	}
	if _, _, err := m.List(ctx, Filter{}, Query{}); !errors.Is(err, boom) {
		t.Fatalf("List error = %v, want %v", err, boom)
	}
	if _, err := m.Create(ctx, Input{TypeID: Some[int32](100), Name: Some("x")}); !errors.Is(err, boom) {
		t.Fatalf("Create error = %v, want %v", err, boom)
	}
	if _, err := m.Update(ctx, 1, Input{Name: Some("x")}); !errors.Is(err, boom) {
		t.Fatalf("Update error = %v, want %v", err, boom)
	}
}

func TestTypeLookupErrorPropagates(t *testing.T) {
	sentinel := errors.New("db down")
	m := NewManager(crudStore(),
		WithNow(fixedNow),
		WithTypes(func(_ context.Context, _ int32) (*TypeRef, error) { return nil, sentinel }),
	)
	if _, err := m.Create(context.Background(), Input{TypeID: Some[int32](100), Name: Some("x")}); !errors.Is(err, sentinel) {
		t.Fatalf("Create type-lookup error = %v, want sentinel", err)
	}
}

func TestContractModeSkipsTypeLookup(t *testing.T) {
	// Without a type lookup wired, type_id existence/mid is not checked, but
	// presence/positivity still is; type_id_1 stays 0.
	m := NewManager(crudStore(), WithNow(fixedNow))
	got, err := m.Create(context.Background(), Input{TypeID: Some[int32](777), Name: Some("y")})
	if err != nil {
		t.Fatalf("Create(contract) err = %v, want nil", err)
	}
	if got.TypeID != 777 || got.TypeID1 != 0 {
		t.Fatalf("Create(contract) type = %d/%d, want 777/0", got.TypeID, got.TypeID1)
	}
}

func TestCodeUnknown(t *testing.T) {
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(unknown) = %q, want empty", got)
	}
}

// recordingInvalidator records every invalidation call for assertions.
type recordingInvalidator struct {
	bumps    []string
	contents []contentInv
	syncs    []syncInv
}

type contentInv struct {
	domain     string
	id         int32
	categoryID *int32
}

type syncInv struct {
	mid int
	ids []int32
}

func (r *recordingInvalidator) BumpDomain(_ context.Context, domain string) error {
	r.bumps = append(r.bumps, domain)
	return nil
}

func (r *recordingInvalidator) InvalidateContent(_ context.Context, domain string, id int32, categoryID *int32) error {
	r.contents = append(r.contents, contentInv{domain: domain, id: id, categoryID: categoryID})
	return nil
}

func (r *recordingInvalidator) SyncMeili(_ context.Context, mid int, ids []int32) {
	r.syncs = append(r.syncs, syncInv{mid: mid, ids: append([]int32(nil), ids...)})
}

func TestAfterWriteFiresInvalidation(t *testing.T) {
	rec := &recordingInvalidator{}
	m := NewManager(crudStore(), WithNow(fixedNow), WithTypes(crudTypes()), WithInvalidator(rec))

	got, err := m.Create(context.Background(), Input{TypeID: Some[int32](200), Name: Some("new")})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.ID == 0 {
		t.Fatalf("Create id = 0")
	}

	if len(rec.bumps) != 1 || rec.bumps[0] != CacheDomain {
		t.Fatalf("bumps = %v, want [actor]", rec.bumps)
	}
	if len(rec.contents) != 1 || rec.contents[0].domain != CacheDomain || rec.contents[0].id != got.ID || rec.contents[0].categoryID == nil || *rec.contents[0].categoryID != 200 {
		t.Fatalf("contents = %+v, want [actor/%d/type 200]", rec.contents, got.ID)
	}
	if len(rec.syncs) != 1 || rec.syncs[0].mid != int(MID) || len(rec.syncs[0].ids) != 1 || rec.syncs[0].ids[0] != got.ID {
		t.Fatalf("syncs = %+v, want [mid=8 ids=[%d]]", rec.syncs, got.ID)
	}
}

func TestNoInvalidatorIsNoOp(t *testing.T) {
	// Without an invalidator wired, a create must not panic (nil is a no-op).
	m := NewManager(crudStore(), WithNow(fixedNow), WithTypes(crudTypes()))
	if _, err := m.Create(context.Background(), Input{TypeID: Some[int32](100), Name: Some("x")}); err != nil {
		t.Fatalf("Create: %v", err)
	}
}

// TestD03 is the actor-slice acceptance umbrella. It wires the four v11 admin
// endpoints this slice backs (reference/raw/trace.tsv): V19155 (list), V19230
// (create), V19359 (detail), V19390 (update). The HTTP routing, bearerAuth and
// shared envelope are the adapter's job; here the service-level success and
// failure branches are exercised so `-run '^TestD03$'` is never an empty run.
func TestD03(t *testing.T) {
	t.Run("V19155", func(t *testing.T) {
		t.Run("list_excludes_recycled_rows", func(t *testing.T) {
			m := newCRUDManager(seededStore(), nil)
			items, total, err := m.List(context.Background(), Filter{}, Query{})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if total != 2 {
				t.Fatalf("List total = %d, want 2 (actor 2 recycled)", total)
			}
			for _, it := range items {
				if it.RecycledAt != nil {
					t.Fatalf("list returned a recycled row %d", it.ID)
				}
			}
		})
	})
	t.Run("V19230", func(t *testing.T) {
		t.Run("create_nonexistent_type_id_422", func(t *testing.T) {
			m := newCRUDManager(crudStore(), crudTypes())
			_, err := m.Create(context.Background(), Input{TypeID: Some[int32](999), Name: Some("x")})
			if !errors.Is(err, ErrTypeInvalid) {
				t.Fatalf("Create(type_id=999) err = %v, want ErrTypeInvalid", err)
			}
		})
	})
	t.Run("V19359", func(t *testing.T) {
		t.Run("detail_not_found_404", func(t *testing.T) {
			m := newCRUDManager(crudStore(), nil)
			if _, err := m.Detail(context.Background(), 99); !errors.Is(err, ErrNotFound) {
				t.Fatalf("Detail(99) err = %v, want ErrNotFound", err)
			}
		})
	})
	t.Run("V19390", func(t *testing.T) {
		t.Run("update_idempotent", func(t *testing.T) {
			m := newCRUDManager(crudStore(), crudTypes())
			first, err := m.Update(context.Background(), 1, Input{Name: Some("renamed"), TypeID: Some[int32](200)})
			if err != nil {
				t.Fatalf("Update: %v", err)
			}
			second, err := m.Update(context.Background(), 1, Input{Name: Some("renamed"), TypeID: Some[int32](200)})
			if err != nil {
				t.Fatalf("Update replay: %v", err)
			}
			if first.Name != second.Name || first.TypeID != second.TypeID || first.En != second.En {
				t.Fatalf("Update not idempotent: %+v then %+v", first, second)
			}
		})
	})
}
