package art

import (
	"context"
	"errors"
	"testing"
	"time"
)

func strPtr(s string) *string { return &s }
func i32Ptr(v int32) *int32   { return &v }
func i8Ptr(v int8) *int8      { return &v }

// seedTypes registers the article-module taxonomy used across tests.
func seedTypes(m *MemoryStore) {
	m.SeedType(TypeRef{ID: 1, Mid: MID, Pid: 10}) // child of type 10
	m.SeedType(TypeRef{ID: 2, Mid: MID, Pid: 0})  // top-level
	m.SeedType(TypeRef{ID: 3, Mid: 1, Pid: 0})    // wrong mid (vod)
	m.SeedType(TypeRef{ID: 10, Mid: MID, Pid: 0})
}

func newTestService(m *MemoryStore) *Service {
	return New(m, m.LookupType, nil)
}

func mustCreate(t *testing.T, s *Service, in Input) *Art {
	t.Helper()
	a, err := s.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return a
}

// TestD03 is the D03 domain entry for the article-management CRUD slice. It
// aggregates the task's three acceptance assertions so that
// `go test -run '^TestD03$'` genuinely RUNs and PASSes them (the scattered
// TestXxx above/below must not be the only thing matching the domain entry):
//   - Create referencing a non-existent or wrong-mid type_id → art_type_invalid
//     and no write;
//   - List excludes recycled rows by default (Recycle=true returns only them);
//   - Update changes type_id idempotently and never touches art_i18n.
func TestD03(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		t.Run("nonexistent_type_id_rejected", TestCreateNonexistentTypeIDRejected)
		t.Run("wrong_mid_type_id_rejected", TestCreateWrongMidTypeIDRejected)
	})
	t.Run("list", func(t *testing.T) {
		t.Run("excludes_recycled_rows_by_default", TestListExcludesRecycledRowsByDefault)
	})
	t.Run("update", func(t *testing.T) {
		t.Run("change_type_id_idempotently", TestUpdateChangesTypeIDIdempotently)
		t.Run("does_not_pollute_i18n_fields", TestUpdateDoesNotPolluteI18nFields)
	})
}

func TestPageHTMLAndAlias(t *testing.T) {
	store := NewMemoryStore()
	seedTypes(store)
	article := mustCreate(t, newTestService(store), Input{
		TypeID: i32Ptr(1), Name: strPtr("张三"),
		Pages: []PageInput{{Content: "<p>甲</p><script>bad</script>"}, {Content: "乙"}},
	})
	if article.En != "zhangsan" || article.Blurb != "甲 乙" || article.Content != "<p>甲</p>$$$乙" {
		t.Fatalf("article: %+v", article)
	}
	if _, err := newTestService(store).normalizePages([]PageInput{{Content: "$$&#36;"}}); err == nil {
		t.Fatal("cleaned page introduced a separator")
	}
}

func TestCreateDerivesTypeID1FromTypePid(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	s := newTestService(m)

	a := mustCreate(t, s, Input{
		TypeID: i32Ptr(1),
		Name:   strPtr("Article One"),
		Pages:  []PageInput{{Title: "T", Content: "C"}},
	})
	if a.TypeID != 1 || a.TypeID1 != 10 {
		t.Fatalf("type_id=%d type_id_1=%d, want 1/10", a.TypeID, a.TypeID1)
	}
	if a.Status != 0 {
		t.Fatalf("default status = %d, want 0", a.Status)
	}
	if a.Recycled() {
		t.Fatal("created row must be visible (recycled_at nil)")
	}
}

func TestCreateNonexistentTypeIDRejected(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	s := newTestService(m)

	_, err := s.Create(context.Background(), Input{
		TypeID: i32Ptr(999),
		Name:   strPtr("X"),
		Pages:  []PageInput{{Title: "T"}},
	})
	if !errors.Is(err, ErrTypeInvalid) || Code(err) != CodeArtTypeInvalid {
		t.Fatalf("err = %v (code %q), want art_type_invalid", err, Code(err))
	}
	// no write happened
	if _, total, _ := s.List(context.Background(), Filter{}, Query{Page: 1, PerPage: 20}); total != 0 {
		t.Fatalf("total = %d, want 0 (rejected create must not write)", total)
	}
}

func TestCreateWrongMidTypeIDRejected(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	s := newTestService(m)

	_, err := s.Create(context.Background(), Input{
		TypeID: i32Ptr(3), // mid=1 (vod), not art
		Name:   strPtr("X"),
		Pages:  []PageInput{{Title: "T"}},
	})
	if !errors.Is(err, ErrTypeInvalid) {
		t.Fatalf("err = %v, want art_type_invalid", err)
	}
}

func TestCreateAbsentTypeIDRejected(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	s := newTestService(m)

	_, err := s.Create(context.Background(), Input{
		Name:  strPtr("X"),
		Pages: []PageInput{{Title: "T"}},
	})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want validation_failed", err)
	}
}

func TestCreateEmptyNameRejected(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	s := newTestService(m)

	_, err := s.Create(context.Background(), Input{
		TypeID: i32Ptr(1),
		Name:   strPtr("   "),
		Pages:  []PageInput{{Title: "T"}},
	})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want validation_failed", err)
	}
}

// TestResolveLetterDerivedFromEn asserts the v11 resolveLetter behaviour: the
// first rune of en is uppercased before the [A-Z0-9] check, so a lowercase
// alias yields its uppercase letter (ArtService.php:393-403).
func TestResolveLetterDerivedFromEn(t *testing.T) {
	cases := []struct {
		letter string
		en     string
		want   string
	}{
		{"", "abc", "A"},
		{"", "dongzuo", "D"},
		{"", "Zeta", "Z"},
		{"", "9lives", "9"},
		{"", "张三", ""},
		{"", "", ""},
		{"X", "abc", "X"}, // explicit letter is kept untouched
	}
	for _, c := range cases {
		if got := resolveLetter(c.letter, c.en); got != c.want {
			t.Fatalf("resolveLetter(%q, %q) = %q, want %q", c.letter, c.en, got, c.want)
		}
	}
}

func TestCreateEmptyPagesRejected(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	s := newTestService(m)

	_, err := s.Create(context.Background(), Input{
		TypeID: i32Ptr(1),
		Name:   strPtr("X"),
	})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want validation_failed", err)
	}
}

func TestCreatePageSeparatorRejected(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	s := newTestService(m)

	_, err := s.Create(context.Background(), Input{
		TypeID: i32Ptr(1),
		Name:   strPtr("X"),
		Pages:  []PageInput{{Title: "a$$$b"}},
	})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want validation_failed", err)
	}
}

func TestStatusValidation(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	s := newTestService(m)

	if _, err := s.Create(context.Background(), Input{
		TypeID: i32Ptr(1), Name: strPtr("X"), Status: i8Ptr(2),
		Pages: []PageInput{{Title: "T"}},
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("status=2 err = %v, want validation_failed", err)
	}

	a := mustCreate(t, s, Input{
		TypeID: i32Ptr(1), Name: strPtr("X"), Status: i8Ptr(1),
		Pages: []PageInput{{Title: "T"}},
	})
	if a.Status != 1 {
		t.Fatalf("status = %d, want 1", a.Status)
	}
}

func TestListExcludesRecycledRowsByDefault(t *testing.T) {
	at := time.Now()
	recycled := at.Add(-time.Hour)
	m := NewMemoryStore(
		Art{ID: 1, TypeID: 1, Name: "visible", Status: 1, Content: "c1$$$c2", UpdatedAt: at},
		Art{ID: 2, TypeID: 1, Name: "hidden", Status: 1, Content: "c1", UpdatedAt: at, RecycledAt: &recycled},
	)
	seedTypes(m)
	s := newTestService(m)

	items, total, err := s.List(context.Background(), Filter{}, Query{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != 1 {
		t.Fatalf("visible list = %#v total=%d, want only id 1", items, total)
	}
	if items[0].PageCount != 2 {
		t.Fatalf("page_count = %d, want 2 (content-only segments)", items[0].PageCount)
	}

	recycledItems, total, err := s.List(context.Background(), Filter{Recycle: true}, Query{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(recycledItems) != 1 || recycledItems[0].ID != 2 {
		t.Fatalf("recycle list = %#v total=%d, want only id 2", recycledItems, total)
	}
}

func TestListFiltersStatusAndType(t *testing.T) {
	at := time.Now()
	m := NewMemoryStore(
		Art{ID: 1, TypeID: 1, TypeID1: 10, Name: "a", Status: 1, UpdatedAt: at},
		Art{ID: 2, TypeID: 2, TypeID1: 0, Name: "b", Status: 0, UpdatedAt: at},
		Art{ID: 3, TypeID: 1, TypeID1: 10, Name: "c", Status: 1, UpdatedAt: at},
	)
	s := newTestService(m)

	// status filter
	items, total, _ := s.List(context.Background(), Filter{Status: i8Ptr(1)}, Query{Page: 1, PerPage: 20})
	if total != 2 {
		t.Fatalf("status=1 total = %d, want 2", total)
	}
	_ = items

	// type_id filter matches type_id OR type_id_1 (type 10 matches art 1 and 3 via type_id_1)
	items, total, _ = s.List(context.Background(), Filter{TypeID: i32Ptr(10)}, Query{Page: 1, PerPage: 20})
	if total != 2 {
		t.Fatalf("type_id=10 total = %d, want 2 (type_id_1 match)", total)
	}
}

func TestListOrderingAndPagination(t *testing.T) {
	base := time.Now()
	m := NewMemoryStore(
		Art{ID: 1, Name: "one", Hits: 5, UpdatedAt: base},
		Art{ID: 2, Name: "two", Hits: 50, UpdatedAt: base.Add(time.Hour)},
		Art{ID: 3, Name: "three", Hits: 500, UpdatedAt: base.Add(2 * time.Hour)},
	)
	s := newTestService(m)

	// default updated_at desc, id desc
	items, total, _ := s.List(context.Background(), Filter{}, Query{Page: 1, PerPage: 2})
	if total != 3 || len(items) != 2 {
		t.Fatalf("page1 len=%d total=%d, want 2/3", len(items), total)
	}
	if items[0].ID != 3 || items[1].ID != 2 {
		t.Fatalf("order = %d,%d want 3,2", items[0].ID, items[1].ID)
	}
	items, _, _ = s.List(context.Background(), Filter{}, Query{Page: 2, PerPage: 2})
	if len(items) != 1 || items[0].ID != 1 {
		t.Fatalf("page2 = %#v want [1]", items)
	}

	// hits desc
	items, _, _ = s.List(context.Background(), Filter{}, Query{Page: 1, PerPage: 20, Order: "hits"})
	if items[0].ID != 3 || items[1].ID != 2 || items[2].ID != 1 {
		t.Fatalf("hits order = %d,%d,%d want 3,2,1", items[0].ID, items[1].ID, items[2].ID)
	}
}

func TestListRepeatKeepsOnlyDuplicatedNames(t *testing.T) {
	at := time.Now()
	m := NewMemoryStore(
		Art{ID: 1, Name: "dup", UpdatedAt: at},
		Art{ID: 2, Name: "dup", UpdatedAt: at},
		Art{ID: 3, Name: "unique", UpdatedAt: at},
	)
	s := newTestService(m)

	items, total, _ := s.List(context.Background(), Filter{}, Query{Page: 1, PerPage: 20, Repeat: true})
	if total != 2 {
		t.Fatalf("repeat total = %d, want 2", total)
	}
	if len(items) != 2 || items[0].ID != 1 || items[1].ID != 2 {
		t.Fatalf("repeat items = %#v want [1,2] (name asc, id asc)", items)
	}
}

func TestDetailReturnsPagesAndRecycleBinReadable(t *testing.T) {
	recycled := time.Now().Add(-time.Hour)
	m := NewMemoryStore(
		Art{ID: 7, TypeID: 1, Name: "n", Title: "T1$$$T2", Note: "N1", Content: "C1$$$C2", RecycledAt: &recycled},
	)
	s := newTestService(m)

	d, err := s.Detail(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Pages) != 2 {
		t.Fatalf("pages = %d, want 2", len(d.Pages))
	}
	if d.Pages[1].Title != "T2" || d.Pages[1].Content != "C2" || d.Pages[1].Note != "" {
		t.Fatalf("page 2 = %#v", d.Pages[1])
	}

	if _, err := s.Detail(context.Background(), 404); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing detail err = %v, want not_found", err)
	}
}

func TestUpdateChangesTypeIDIdempotently(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	s := newTestService(m)

	a := mustCreate(t, s, Input{
		TypeID: i32Ptr(1), Name: strPtr("n"),
		Pages: []PageInput{{Title: "T", Content: "C"}},
	})
	if a.TypeID != 1 || a.TypeID1 != 10 {
		t.Fatalf("initial type = %d/%d, want 1/10", a.TypeID, a.TypeID1)
	}

	// change to type 2 (pid 0)
	upd, err := s.Update(context.Background(), a.ID, Input{TypeID: i32Ptr(2), Pages: []PageInput{{Title: "T", Content: "C"}}})
	if err != nil {
		t.Fatal(err)
	}
	if upd.TypeID != 2 || upd.TypeID1 != 0 {
		t.Fatalf("updated type = %d/%d, want 2/0", upd.TypeID, upd.TypeID1)
	}
	// name/pages must survive an update that only submitted type_id
	if upd.Name != "n" || upd.Content != "C" {
		t.Fatalf("update polluted other fields: name=%q content=%q", upd.Name, upd.Content)
	}

	// re-submit the same type_id → still succeeds, unchanged
	upd2, err := s.Update(context.Background(), a.ID, Input{TypeID: i32Ptr(2), Pages: []PageInput{{Title: "T", Content: "C"}}})
	if err != nil {
		t.Fatal(err)
	}
	if upd2.TypeID != 2 || upd2.TypeID1 != 0 {
		t.Fatalf("idempotent re-submit type = %d/%d, want 2/0", upd2.TypeID, upd2.TypeID1)
	}

	// absent type_id keeps current value
	upd3, err := s.Update(context.Background(), a.ID, Input{Pages: []PageInput{{Title: "T", Content: "C"}}})
	if err != nil {
		t.Fatal(err)
	}
	if upd3.TypeID != 2 || upd3.TypeID1 != 0 {
		t.Fatalf("absent type_id changed it: %d/%d, want 2/0", upd3.TypeID, upd3.TypeID1)
	}
}

func TestUpdateDoesNotPolluteI18nFields(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	spy := &spyStore{MemoryStore: m}
	s := New(spy, m.LookupType, nil)

	a := mustCreate(t, s, Input{
		TypeID: i32Ptr(1), Name: strPtr("n"), En: strPtr("custom-en"),
		Pages: []PageInput{{Title: "T", Content: "C"}},
	})

	spy.reset()
	upd, err := s.Update(context.Background(), a.ID, Input{TypeID: i32Ptr(2), Pages: []PageInput{{Title: "T", Content: "C"}}})
	if err != nil {
		t.Fatal(err)
	}
	// The atomic main+related write path is used (Find pre-read + the links
	// write). The absent i18n/en must be preserved, not wiped.
	if len(spy.calls) != 2 || spy.calls[0] != "Find" || spy.calls[1] != "UpdateWithLinks" {
		t.Fatalf("update write path = %v, want [Find UpdateWithLinks]", spy.calls)
	}
	// The submitted en kept (absent keeps existing), proving no field wipe.
	if upd.En != "custom-en" {
		t.Fatalf("en = %q, want custom-en (absent must keep existing)", upd.En)
	}
}

func TestUpdateMissingOrRecycledRowNotFound(t *testing.T) {
	recycled := time.Now().Add(-time.Hour)
	m := NewMemoryStore(
		Art{ID: 9, TypeID: 1, Name: "n", RecycledAt: &recycled},
	)
	seedTypes(m)
	s := newTestService(m)

	if _, err := s.Update(context.Background(), 404, Input{TypeID: i32Ptr(1), Pages: []PageInput{{Title: "T"}}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing update err = %v, want not_found", err)
	}
	if _, err := s.Update(context.Background(), 9, Input{TypeID: i32Ptr(1), Pages: []PageInput{{Title: "T"}}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("recycled update err = %v, want not_found", err)
	}
}

func TestUpdateInvalidTypeIDRejectedWithoutWrite(t *testing.T) {
	m := NewMemoryStore()
	seedTypes(m)
	s := newTestService(m)
	a := mustCreate(t, s, Input{TypeID: i32Ptr(1), Name: strPtr("n"), Pages: []PageInput{{Title: "T"}}})

	_, err := s.Update(context.Background(), a.ID, Input{TypeID: i32Ptr(999), Pages: []PageInput{{Title: "T"}}})
	if !errors.Is(err, ErrTypeInvalid) {
		t.Fatalf("err = %v, want art_type_invalid", err)
	}
	got, _ := s.Detail(context.Background(), a.ID)
	if got.TypeID != 1 || got.TypeID1 != 10 {
		t.Fatalf("rejected update changed type to %d/%d, want 1/10", got.TypeID, got.TypeID1)
	}
}

// spyStore records the Store methods invoked, to assert the write path never
// touches art_i18n (which has no method on the Store interface).
type spyStore struct {
	*MemoryStore
	calls []string
}

func (s *spyStore) reset() { s.calls = nil }

func (s *spyStore) Find(ctx context.Context, id int32) (*Art, error) {
	s.calls = append(s.calls, "Find")
	return s.MemoryStore.Find(ctx, id)
}

func (s *spyStore) List(ctx context.Context, f Filter, q Query) ([]ListItem, int64, error) {
	s.calls = append(s.calls, "List")
	return s.MemoryStore.List(ctx, f, q)
}

func (s *spyStore) Create(ctx context.Context, a *Art) (*Art, error) {
	s.calls = append(s.calls, "Create")
	return s.MemoryStore.Create(ctx, a)
}

func (s *spyStore) Update(ctx context.Context, a *Art) (*Art, error) {
	s.calls = append(s.calls, "Update")
	return s.MemoryStore.Update(ctx, a)
}

func (s *spyStore) CreateWithLinks(ctx context.Context, a *Art, links Links) (*Art, error) {
	s.calls = append(s.calls, "CreateWithLinks")
	return s.MemoryStore.CreateWithLinks(ctx, a, links)
}

func (s *spyStore) UpdateWithLinks(ctx context.Context, a *Art, links Links) (*Art, error) {
	s.calls = append(s.calls, "UpdateWithLinks")
	return s.MemoryStore.UpdateWithLinks(ctx, a, links)
}
