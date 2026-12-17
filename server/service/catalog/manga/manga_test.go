package manga

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"
)

func i(n int) *int       { return &n }
func i32(n int32) *int32 { return &n }
func i8(n int8) *int8    { return &n }
func str(s string) *string {
	return &s
}

// catRow is a synthetic `type` row for the TypeLookup hook.
type catRow struct {
	mid int8
	pid int32
}

func typeLookup(rows map[int32]catRow) TypeLookup {
	return func(_ context.Context, id int32) (int8, int32, bool, error) {
		r, ok := rows[id]
		if !ok {
			return 0, 0, false, nil
		}
		return r.mid, r.pid, true, nil
	}
}

// validTypes is a synthetic `type` catalogue with manga (mid=12) categories and
// one non-manga category (mid=1) for the wrong-mid negative case.
func validTypes() map[int32]catRow {
	return map[int32]catRow{
		1: {mid: 12, pid: 0},
		2: {mid: 12, pid: 1},
		3: {mid: 1, pid: 0}, // a vod category, not manga
	}
}

func newService(store *MangaMemoryStore, lookup TypeLookup) *MangaService {
	return NewMangaService(store, lookup)
}

// storedChapters reads the chapter rows a MemoryStore holds for mangaID,
// ordered by (sid, nid). It reaches into unexported state because the test
// lives in the same package.
func storedChapters(store *MemoryStore, mangaID int32) []ChapterRow {
	set := store.rows[mangaID]
	out := make([]ChapterRow, 0, len(set))
	for k := range set {
		out = append(out, ChapterRow{SID: k.sid, NID: k.nid})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SID != out[j].SID {
			return out[i].SID < out[j].SID
		}
		return out[i].NID < out[j].NID
	})
	return out
}

// mainRowCount returns the number of main-table rows in the store (regardless
// of recycle state), used by the no-side-effect regression assertions.
func mainRowCount(store *MangaMemoryStore) int {
	store.mu.RLock()
	defer store.mu.RUnlock()
	return len(store.rows)
}

func TestMangaListExcludesRecycled(t *testing.T) {
	recycledAt := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	older := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)

	store := NewMangaMemoryStore(
		Manga{ID: 1, Name: "live-a", UpdatedAt: older},
		Manga{ID: 2, Name: "live-b", UpdatedAt: newer},
		Manga{ID: 3, Name: "recycled", RecycledAt: &recycledAt, UpdatedAt: older},
	)
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	items, total, err := svc.List(ctx, ListFilter{}, 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 2 {
		t.Fatalf("List total = %d, want 2 (recycled row excluded)", total)
	}
	if len(items) != 2 {
		t.Fatalf("List items = %d, want 2", len(items))
	}
	for _, it := range items {
		if it.Recycled() {
			t.Fatalf("List returned a recycled row: %+v", it)
		}
	}
	// Default order: updated_at DESC, id DESC.
	if items[0].ID != 2 || items[1].ID != 1 {
		t.Fatalf("List order = [%d %d], want [2 1]", items[0].ID, items[1].ID)
	}

	// Recycle dimension: only the recycled row.
	recycled, totalR, err := svc.List(ctx, ListFilter{Recycle: true}, 1, 20)
	if err != nil {
		t.Fatalf("List(recycle): %v", err)
	}
	if totalR != 1 || len(recycled) != 1 || recycled[0].ID != 3 {
		t.Fatalf("List(recycle) = %d/%+v, want only id 3", totalR, recycled)
	}
}

func TestMangaListTypeIDFilter(t *testing.T) {
	store := NewMangaMemoryStore(
		Manga{ID: 1, TypeID: 2, TypeID1: 0, Name: "by-type"},
		Manga{ID: 2, TypeID: 9, TypeID1: 2, Name: "by-derived"},
		Manga{ID: 3, TypeID: 5, TypeID1: 0, Name: "other"},
	)
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	items, total, err := svc.List(ctx, ListFilter{TypeID: i32(2)}, 1, 20)
	if err != nil {
		t.Fatalf("List(type_id): %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("List(type_id=2) total=%d items=%d, want 2 (type_id OR type_id_1)", total, len(items))
	}
}

func TestMangaCreateTypeInvalid(t *testing.T) {
	svc := newService(NewMangaMemoryStore(), typeLookup(validTypes()))
	ctx := context.Background()

	_, err := svc.Create(ctx, MangaInput{TypeID: i32(999), Name: str("x")})
	if !errors.Is(err, ErrMangaTypeInvalid) {
		t.Fatalf("Create(nonexistent type) err = %v, want ErrMangaTypeInvalid", err)
	}
	if Code(err) != CodeMangaTypeInvalid {
		t.Fatalf("Code = %q, want %q", Code(err), CodeMangaTypeInvalid)
	}
}

func TestMangaCreateWrongMid(t *testing.T) {
	svc := newService(NewMangaMemoryStore(), typeLookup(validTypes()))
	ctx := context.Background()

	// type 3 exists but is a vod category (mid=1), not manga.
	_, err := svc.Create(ctx, MangaInput{TypeID: i32(3), Name: str("x")})
	if !errors.Is(err, ErrMangaTypeInvalid) {
		t.Fatalf("Create(wrong mid) err = %v, want ErrMangaTypeInvalid", err)
	}
}

func TestMangaCreateMissingType(t *testing.T) {
	svc := newService(NewMangaMemoryStore(), typeLookup(validTypes()))
	ctx := context.Background()

	_, err := svc.Create(ctx, MangaInput{Name: str("x")})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(no type_id) err = %v, want ErrValidationFailed", err)
	}
}

func TestMangaCreateNonPositiveType(t *testing.T) {
	svc := newService(NewMangaMemoryStore(), typeLookup(validTypes()))
	ctx := context.Background()

	_, err := svc.Create(ctx, MangaInput{TypeID: i32(0), Name: str("x")})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(type_id=0) err = %v, want ErrValidationFailed", err)
	}
}

func TestMangaCreateEmptyName(t *testing.T) {
	svc := newService(NewMangaMemoryStore(), typeLookup(validTypes()))
	ctx := context.Background()

	_, err := svc.Create(ctx, MangaInput{TypeID: i32(1), Name: str("   ")})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(empty name) err = %v, want ErrValidationFailed", err)
	}
}

func TestMangaCreateSuccess(t *testing.T) {
	store := NewMangaMemoryStore()
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	m, err := svc.Create(ctx, MangaInput{
		TypeID: i32(2),
		Name:   str("  我的漫画  "),
		Status: i8(1),
		Level:  i8(3),
		Chapters: []Source{
			{Name: "a", Chapters: []Chapter{{NID: i(1), Name: "c1"}, {Name: "c2"}}},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if m.ID != 1 {
		t.Fatalf("Create ID = %d, want 1", m.ID)
	}
	if m.TypeID != 2 || m.TypeID1 != 1 {
		t.Fatalf("Create type = (%d,%d), want (2,1) (type 2 pid=1)", m.TypeID, m.TypeID1)
	}
	if m.Name != "我的漫画" {
		t.Fatalf("Create name = %q, want trimmed", m.Name)
	}
	if m.Status != 1 || m.Level != 3 {
		t.Fatalf("Create status/level = %d/%d, want 1/3", m.Status, m.Level)
	}
	if m.RecycledAt != nil {
		t.Fatalf("Create recycled_at = %v, want nil", m.RecycledAt)
	}

	// Chapters: sid allocated to 1; nid 1 explicit, nid 2 allocated.
	got := storedChapters(store.chapters, 1)
	if len(got) != 2 || got[0].SID != 1 || got[0].NID != 1 || got[1].SID != 1 || got[1].NID != 2 {
		t.Fatalf("stored chapters = %+v, want [(1,1) (1,2)]", got)
	}
}

func TestMangaCreateDuplicateSequence(t *testing.T) {
	store := NewMangaMemoryStore()
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	// Two sources claiming the same explicit sid -> validation_failed (422).
	_, err := svc.Create(ctx, MangaInput{
		TypeID: i32(1),
		Name:   str("dup-sid"),
		Chapters: []Source{
			{SID: i(1), Name: "a", Chapters: []Chapter{{Name: "a1"}}},
			{SID: i(1), Name: "b", Chapters: []Chapter{{Name: "b1"}}},
		},
	})
	if !errors.Is(err, ErrDuplicateSequence) {
		t.Fatalf("Create(dup sid) err = %v, want ErrDuplicateSequence", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code = %q, want %q", Code(err), CodeValidationFailed)
	}
}

// TestMangaCreateInvalidChaptersNoSideEffect is the P1 regression: chapter
// validation runs before the main-table write, so an invalid chapter set
// (duplicate sid) must leave the main table empty.
func TestMangaCreateInvalidChaptersNoSideEffect(t *testing.T) {
	store := NewMangaMemoryStore()
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	_, err := svc.Create(ctx, MangaInput{
		TypeID: i32(1),
		Name:   str("dup-sid"),
		Chapters: []Source{
			{SID: i(1), Name: "a", Chapters: []Chapter{{Name: "a1"}}},
			{SID: i(1), Name: "b", Chapters: []Chapter{{Name: "b1"}}},
		},
	})
	if !errors.Is(err, ErrDuplicateSequence) {
		t.Fatalf("Create(dup sid) err = %v, want ErrDuplicateSequence", err)
	}
	if n := mainRowCount(store); n != 0 {
		t.Fatalf("main rows after rejected create = %d, want 0 (no side effect)", n)
	}
}

// TestMangaCreateDuplicateChapterNoSideEffect is the P1 regression for the
// store-level unique-key conflict: a duplicate (manga_id, sid, nid) must reject
// the create and roll back the main-table write.
func TestMangaCreateDuplicateChapterNoSideEffect(t *testing.T) {
	store := NewMangaMemoryStore()
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	// The next allocated manga id is 1; seed a chapter that already owns
	// (sid 1, nid 1) for that id so the create collides on the unique key.
	if err := store.chapters.Insert(ctx, 1, []ChapterRow{{SID: 1, NID: 1}}); err != nil {
		t.Fatalf("seed chapters: %v", err)
	}

	_, err := svc.Create(ctx, MangaInput{
		TypeID: i32(1),
		Name:   str("dup"),
		Chapters: []Source{
			{Name: "a", Chapters: []Chapter{{NID: i(1), Name: "c1"}}},
		},
	})
	if !errors.Is(err, ErrDuplicateChapter) {
		t.Fatalf("Create(duplicate chapter) err = %v, want ErrDuplicateChapter", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code = %q, want %q (422)", Code(err), CodeValidationFailed)
	}
	if n := mainRowCount(store); n != 0 {
		t.Fatalf("main rows after rejected create = %d, want 0 (rolled back)", n)
	}
}

func TestMangaDetail(t *testing.T) {
	recycledAt := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	store := NewMangaMemoryStore(
		Manga{ID: 1, Name: "live"},
		Manga{ID: 2, Name: "recycled", RecycledAt: &recycledAt},
	)
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	m, err := svc.Detail(ctx, 2)
	if err != nil {
		t.Fatalf("Detail(recycled): %v", err)
	}
	if m.ID != 2 || !m.Recycled() {
		t.Fatalf("Detail returned %+v, want the recycled row (v11 reads the recycle bin)", m)
	}
}

func TestMangaDetailNotFound(t *testing.T) {
	svc := newService(NewMangaMemoryStore(), typeLookup(validTypes()))
	ctx := context.Background()

	_, err := svc.Detail(ctx, 99)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(missing) err = %v, want ErrNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("Code = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestMangaUpdateNotFound(t *testing.T) {
	svc := newService(NewMangaMemoryStore(), typeLookup(validTypes()))
	ctx := context.Background()

	_, err := svc.Update(ctx, 99, MangaInput{Name: str("x")})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(missing) err = %v, want ErrNotFound", err)
	}
}

func TestMangaUpdateRecycled(t *testing.T) {
	recycledAt := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	store := NewMangaMemoryStore(Manga{ID: 1, Name: "recycled", RecycledAt: &recycledAt})
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	_, err := svc.Update(ctx, 1, MangaInput{Name: str("x")})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(recycled) err = %v, want ErrNotFound", err)
	}
}

func TestMangaUpdateTypeInvalid(t *testing.T) {
	store := NewMangaMemoryStore(Manga{ID: 1, TypeID: 1, TypeID1: 0, Name: "a"})
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	_, err := svc.Update(ctx, 1, MangaInput{TypeID: i32(888), Name: str("x")})
	if !errors.Is(err, ErrMangaTypeInvalid) {
		t.Fatalf("Update(bad type) err = %v, want ErrMangaTypeInvalid", err)
	}
}

func TestMangaUpdateKeepsTypeWhenAbsent(t *testing.T) {
	store := NewMangaMemoryStore(Manga{ID: 1, TypeID: 2, TypeID1: 1, Name: "a"})
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	m, err := svc.Update(ctx, 1, MangaInput{Name: str("renamed")})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if m.TypeID != 2 || m.TypeID1 != 1 {
		t.Fatalf("Update type = (%d,%d), want kept (2,1)", m.TypeID, m.TypeID1)
	}
	if m.Name != "renamed" {
		t.Fatalf("Update name = %q, want renamed", m.Name)
	}
}

func TestMangaUpdateReplacesChapters(t *testing.T) {
	store := NewMangaMemoryStore(Manga{ID: 1, TypeID: 1, TypeID1: 0, Name: "a"})
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	if err := store.chapters.Insert(ctx, 1, []ChapterRow{{SID: 1, NID: 1}, {SID: 1, NID: 2}}); err != nil {
		t.Fatalf("seed chapters: %v", err)
	}

	_, err := svc.Update(ctx, 1, MangaInput{
		Chapters: []Source{
			{Name: "a", Chapters: []Chapter{{NID: i(3), Name: "c3"}}},
		},
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}

	got := storedChapters(store.chapters, 1)
	if len(got) != 1 || got[0].SID != 1 || got[0].NID != 3 {
		t.Fatalf("stored chapters after replace = %+v, want [(1,3)]", got)
	}

	// Update with no chapter_sources clears the set (v11 writeChapters).
	if _, err := svc.Update(ctx, 1, MangaInput{}); err != nil {
		t.Fatalf("Update(clear chapters): %v", err)
	}
	if got := storedChapters(store.chapters, 1); len(got) != 0 {
		t.Fatalf("chapters after clearing update = %+v, want empty", got)
	}
}

// TestMangaUpdateInvalidChaptersNoSideEffect is the P1 regression: chapter
// validation runs before the main-table write, so an invalid chapter set on
// update must leave the existing row untouched.
func TestMangaUpdateInvalidChaptersNoSideEffect(t *testing.T) {
	store := NewMangaMemoryStore(Manga{ID: 1, TypeID: 1, TypeID1: 0, Name: "orig", Status: 0})
	svc := newService(store, typeLookup(validTypes()))
	ctx := context.Background()

	_, err := svc.Update(ctx, 1, MangaInput{
		Name:   str("changed"),
		Status: i8(1),
		Chapters: []Source{
			{SID: i(1), Name: "a", Chapters: []Chapter{{Name: "a1"}}},
			{SID: i(1), Name: "b", Chapters: []Chapter{{Name: "b1"}}},
		},
	})
	if !errors.Is(err, ErrDuplicateSequence) {
		t.Fatalf("Update(dup sid) err = %v, want ErrDuplicateSequence", err)
	}

	got, _, err := store.FindByID(ctx, 1)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got.Name != "orig" || got.Status != 0 {
		t.Fatalf("main row after rejected update = %+v, want name=orig status=0 unchanged", got)
	}
}

func TestMangaCodeMapping(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrValidationFailed, CodeValidationFailed},
		{ErrMangaTypeInvalid, CodeMangaTypeInvalid},
		{ErrNotFound, CodeNotFound},
		{ErrDuplicateChapter, CodeValidationFailed},
		{ErrSequenceOutOfRange, CodeValidationFailed},
		{ErrDuplicateSequence, CodeValidationFailed},
		{ErrSequenceOverflow, CodeValidationFailed},
		{errors.New("other"), ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.want {
			t.Fatalf("Code(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func TestMangaTypeLookupRequired(t *testing.T) {
	// No type lookup wired: a submitted type_id surfaces the capability gap,
	// never a silent pass.
	svc := NewMangaService(NewMangaMemoryStore(), nil)
	ctx := context.Background()

	_, err := svc.Create(ctx, MangaInput{TypeID: i32(1), Name: str("x")})
	if !errors.Is(err, ErrTypeLookupRequired) {
		t.Fatalf("Create(no lookup) err = %v, want ErrTypeLookupRequired", err)
	}
}
