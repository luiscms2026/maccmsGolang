package tags

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// pinyinFake is a deterministic stand-in for v11 Pinyin::slug. It maps the
// few inputs this test needs and returns "" (→ hash fallback) for anything
// else that has no Latin form.
func pinyinFake(name string) string {
	switch name {
	case "好":
		return "hao"
	case "hao":
		return "hao"
	case "café":
		return "cafe"
	case "cafe":
		return "cafe"
	case "热血":
		return "re-xue"
	default:
		return ""
	}
}

func newSvc(slug SlugFunc) (*Service, *MemoryStore) {
	store := NewMemoryStore()
	return New(store, slug), store
}

func TestNormalizeName(t *testing.T) {
	cases := map[string]string{
		"  热血   番剧  ":      "热血 番剧",
		"  foo\tbar\nbaz ": "foo bar baz",
		"already-normal":   "already-normal",
		"   \t\n  ":        "",
		"\u3000好\u3000":    " 好 ",
		"\f x \f":          " x ",
		"\u00a0x\u3000":    " x ",
		" \t\n\r\x00\x0b ": "",
	}
	for in, want := range cases {
		if got := NormalizeName(in); got != want {
			t.Errorf("NormalizeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCreateSlugConflictAppendsNumericSuffix(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	ctx := context.Background()

	// "好" and "hao" are distinct names (and distinct in utf8mb4_0900_ai_ci)
	// but transliterate to the same slug "hao".
	first, err := svc.Create(ctx, "好")
	if err != nil {
		t.Fatalf("Create(好): %v", err)
	}
	if first.Slug != "hao" {
		t.Fatalf("first slug = %q, want %q", first.Slug, "hao")
	}

	second, err := svc.Create(ctx, "hao")
	if err != nil {
		t.Fatalf("Create(hao): %v", err)
	}
	if second.Slug != "hao-2" {
		t.Fatalf("second slug = %q, want %q", second.Slug, "hao-2")
	}
	if second.Name != "hao" {
		t.Fatalf("second name = %q, want %q", second.Name, "hao")
	}
}

func TestCreateAccentNameProducesAsciiSlug(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	tag, err := svc.Create(context.Background(), "café")
	if err != nil {
		t.Fatalf("Create(café): %v", err)
	}
	if tag.Slug != "cafe" {
		t.Fatalf("slug = %q, want %q", tag.Slug, "cafe")
	}
}

func TestCreateDuplicateName(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	ctx := context.Background()

	if _, err := svc.Create(ctx, "热血"); err != nil {
		t.Fatalf("first Create: %v", err)
	}
	if _, err := svc.Create(ctx, "热血"); !errors.Is(err, ErrNameDuplicate) {
		t.Fatalf("second Create error = %v, want ErrNameDuplicate", err)
	}
}

func TestCreateEmptySlugFallsBackToHash(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	tag, err := svc.Create(context.Background(), "🎬🎬🎬")
	if err != nil {
		t.Fatalf("Create(emoji): %v", err)
	}
	re := regexp.MustCompile(`^t-[0-9a-f]{10}$`)
	if !re.MatchString(tag.Slug) {
		t.Fatalf("slug = %q, want t-<10 hex>", tag.Slug)
	}
	if tag.Name != "🎬🎬🎬" {
		t.Fatalf("name = %q, want preserved emoji name", tag.Name)
	}
}

func TestCreateValidation(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	ctx := context.Background()

	if _, err := svc.Create(ctx, "   "); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("empty name error = %v, want ErrValidationFailed", err)
	}

	long := strings.Repeat("汉", nameMaxLength+1)
	if _, err := svc.Create(ctx, long); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("over-long name error = %v, want ErrValidationFailed", err)
	}
}

func TestDeleteUnreferencedSucceeds(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	tag, err := svc.Create(ctx, "待删")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Delete(ctx, []int32{tag.ID}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, found, err := store.FindByID(ctx, tag.ID); err != nil || found {
		t.Fatalf("after delete: found=%v err=%v, want not found", found, err)
	}
}

func TestDeleteReferencedRejected(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	tag, err := svc.Create(ctx, "被引用")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	store.Attach(tag.ID)

	err = svc.Delete(ctx, []int32{tag.ID})
	if !errors.Is(err, ErrTagInUse) {
		t.Fatalf("Delete error = %v, want ErrTagInUse", err)
	}
	if _, found, _ := store.FindByID(ctx, tag.ID); !found {
		t.Fatalf("referenced tag must not be deleted")
	}
}

func TestDeleteUnknownID(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	if err := svc.Delete(context.Background(), []int32{70000}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete error = %v, want ErrNotFound", err)
	}
}

func TestDeleteDedupesIDs(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	ctx := context.Background()

	tag, err := svc.Create(ctx, "去重")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// [id, id] must not be misread as "one id missing" → NotFound.
	if err := svc.Delete(ctx, []int32{tag.ID, tag.ID}); err != nil {
		t.Fatalf("Delete([id,id]): %v", err)
	}
}

func TestDeleteRejectsWholeBatchWhenOneInUse(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	a, err := svc.Create(ctx, "a")
	if err != nil {
		t.Fatalf("Create(a): %v", err)
	}
	b, err := svc.Create(ctx, "b")
	if err != nil {
		t.Fatalf("Create(b): %v", err)
	}
	store.Attach(b.ID)

	err = svc.Delete(ctx, []int32{a.ID, b.ID})
	if !errors.Is(err, ErrTagInUse) {
		t.Fatalf("Delete error = %v, want ErrTagInUse", err)
	}
	// All-or-nothing: even the unreferenced a must remain.
	if _, found, _ := store.FindByID(ctx, a.ID); !found {
		t.Fatalf("batch delete must be atomic: unreferenced tag a was removed")
	}
}

func TestSlugSuffixExhaustionUsesHashSuffix(t *testing.T) {
	// Every name transliterates to the same base slug "x", so the numeric
	// pass fills x, x-2 .. x-21 and the next row must fall through to the
	// hash-suffix pass.
	slug := func(string) string { return "x" }
	svc, _ := newSvc(slug)
	ctx := context.Background()

	var slugs []string
	// Numeric pass covers the base slug + slugSuffixAttempts suffixes
	// (x, x-2 .. x-21); the next one triggers the hash pass.
	for i := 0; i < slugSuffixAttempts+2; i++ {
		tag, err := svc.Create(ctx, fmt.Sprintf("n%d", i))
		if err != nil {
			t.Fatalf("Create #%d: %v", i, err)
		}
		slugs = append(slugs, tag.Slug)
	}

	if slugs[0] != "x" {
		t.Fatalf("first slug = %q, want %q", slugs[0], "x")
	}
	if slugs[1] != "x-2" {
		t.Fatalf("second slug = %q, want %q", slugs[1], "x-2")
	}
	if slugs[slugSuffixAttempts] != "x-21" {
		t.Fatalf("last numeric slug = %q, want %q", slugs[slugSuffixAttempts], "x-21")
	}
	re := regexp.MustCompile(`^x-[0-9a-f]{8}$`)
	if last := slugs[slugSuffixAttempts+1]; !re.MatchString(last) {
		t.Fatalf("post-exhaustion slug = %q, want x-<8 hex> (hash-suffix fallback)", last)
	}
}

// nameRaceStore lets the pre-check pass (FindByName reports false) while the
// store still reports a name conflict on Insert, simulating the uk_name race
// window that v11 create() maps to tag_name_duplicate instead of a 500.
type nameRaceStore struct {
	*MemoryStore
	findCalls int
}

func (s *nameRaceStore) FindByName(ctx context.Context, name string) (*Tag, bool, error) {
	s.findCalls++
	if s.findCalls == 1 {
		return nil, false, nil
	}
	return s.MemoryStore.FindByName(ctx, name)
}

func TestCreateMapsRaceNameConflictToDuplicate(t *testing.T) {
	// Seed a tag so Insert hits uk_name while the first pre-check still passes.
	store := NewMemoryStore(Tag{ID: 1, Name: "热血", Slug: "re-xue"})
	svc := New(&nameRaceStore{MemoryStore: store}, pinyinFake)

	_, err := svc.Create(context.Background(), "热血")
	if !errors.Is(err, ErrNameDuplicate) {
		t.Fatalf("Create error = %v, want ErrNameDuplicate (race-mapped)", err)
	}
}

// failingStore returns a fixed error from every method, simulating a storage
// failure (e.g. DB unreachable) for the error-propagation test.
type failingStore struct {
	err error
}

func (f failingStore) FindByName(context.Context, string) (*Tag, bool, error) {
	return nil, false, f.err
}
func (f failingStore) FindByID(context.Context, int32) (*Tag, bool, error) {
	return nil, false, f.err
}
func (f failingStore) Insert(context.Context, string, string) (*Tag, error) {
	return nil, f.err
}
func (f failingStore) Referenced(context.Context, []int32) (bool, error) {
	return false, f.err
}
func (f failingStore) CountReferences(context.Context) (map[int32]int32, error) {
	return nil, f.err
}
func (f failingStore) SetUseCounts(context.Context, map[int32]int32) error {
	return f.err
}
func (f failingStore) Delete(context.Context, []int32) error { return f.err }
func (f failingStore) Update(context.Context, int32, string, string) (*Tag, error) {
	return nil, f.err
}
func (f failingStore) SetRefs(context.Context, int8, int32, []int32) error {
	return f.err
}

func TestStoreFailurePropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	svc := New(failingStore{err: boom}, pinyinFake)
	ctx := context.Background()

	if _, err := svc.Create(ctx, "x"); !errors.Is(err, boom) {
		t.Fatalf("Create error = %v, want %v", err, boom)
	}
	if err := svc.Delete(ctx, []int32{1}); !errors.Is(err, boom) {
		t.Fatalf("Delete error = %v, want %v", err, boom)
	}
	if err := svc.Recount(ctx); !errors.Is(err, boom) {
		t.Fatalf("Recount error = %v, want %v", err, boom)
	}
	if _, err := svc.Update(ctx, 1, "y"); !errors.Is(err, boom) {
		t.Fatalf("Update error = %v, want %v", err, boom)
	}
	if err := svc.Sync(ctx, 1, 1, []string{"z"}); !errors.Is(err, boom) {
		t.Fatalf("Sync error = %v, want %v", err, boom)
	}
}

// TestRecountSetsUseCountsFromReferences mirrors v11 TagRecountCommandTest: a
// tag referenced by 3 content_tag rows (across different mid/rid) must end up
// with use_count 3, while a tag with no references must be zeroed — including
// one whose stale use_count was deliberately non-zero so a "only update the
// grouped rows" bug cannot hide (7 → 0 looks wrong, unlike 0 → 0).
func TestRecountSetsUseCountsFromReferences(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Tag{ID: 1, Name: "A", Slug: "a", UseCount: 999},
		Tag{ID: 2, Name: "B", Slug: "b", UseCount: 7},
	)
	svc := New(store, pinyinFake)

	store.AttachN(1, 3) // A: three references; B: none.

	if err := svc.Recount(ctx); err != nil {
		t.Fatalf("Recount: %v", err)
	}

	a, _, err := store.FindByID(ctx, 1)
	if err != nil {
		t.Fatalf("FindByID(1): %v", err)
	}
	if a.UseCount != 3 {
		t.Fatalf("A use_count = %d, want 3", a.UseCount)
	}

	b, _, err := store.FindByID(ctx, 2)
	if err != nil {
		t.Fatalf("FindByID(2): %v", err)
	}
	if b.UseCount != 0 {
		t.Fatalf("B use_count = %d, want 0 (unreferenced tags must be zeroed)", b.UseCount)
	}
}

// TestRecountIgnoresOrphanReferences mirrors v11 recount's UPDATE ... WHERE id
// hitting zero rows: a content_tag reference to a tag id that no longer exists
// must be ignored, not create a phantom tag and not fail the recount.
func TestRecountIgnoresOrphanReferences(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(Tag{ID: 1, Name: "A", Slug: "a", UseCount: 0})
	svc := New(store, pinyinFake)

	store.AttachN(9999, 5) // orphan: no tag with id 9999.

	if err := svc.Recount(ctx); err != nil {
		t.Fatalf("Recount: %v", err)
	}
	if _, found, err := store.FindByID(ctx, 9999); err != nil || found {
		t.Fatalf("orphan reference must not create a tag: found=%v err=%v", found, err)
	}
}

// TestDeleteIgnoresStaleUseCount is the delete-protection regression that ties
// the two halves together: protection keys off actual content_tag rows, never
// use_count. A tag with a stale non-zero use_count (e.g. not yet recounted
// after a sync) but no content_tag reference must still be deletable.
func TestDeleteIgnoresStaleUseCount(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(Tag{ID: 1, Name: "过期计数", Slug: "guo-qi-ji-shu", UseCount: 42})
	svc := New(store, pinyinFake)

	if err := svc.Delete(ctx, []int32{1}); err != nil {
		t.Fatalf("Delete with stale use_count: %v, want success (not ErrTagInUse)", err)
	}
	if _, found, _ := store.FindByID(ctx, 1); found {
		t.Fatalf("tag with stale use_count but no reference must be deleted")
	}
}

// --- Update (rename) -------------------------------------------------------

func TestUpdateRenames(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	tag, err := svc.Create(ctx, "旧名")
	if err != nil {
		t.Fatalf("Create(旧名): %v", err)
	}

	got, err := svc.Update(ctx, tag.ID, "热血")
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Name != "热血" {
		t.Fatalf("renamed name = %q, want %q", got.Name, "热血")
	}
	if got.Slug != "re-xue" {
		t.Fatalf("renamed slug = %q, want %q", got.Slug, "re-xue")
	}
	if got.ID != tag.ID {
		t.Fatalf("id changed to %d, want %d", got.ID, tag.ID)
	}

	// The rename must be visible through the store.
	byID, found, err := store.FindByID(ctx, tag.ID)
	if err != nil || !found {
		t.Fatalf("FindByID after rename: found=%v err=%v", found, err)
	}
	if byID.Name != "热血" || byID.Slug != "re-xue" {
		t.Fatalf("persisted row = %q/%q, want 热血/re-xue", byID.Name, byID.Slug)
	}
}

// TestUpdateRenameSlugConflictAppendsSuffix is the acceptance "改名为已有 slug
// 冲突→自动后缀不报错": renaming a tag to a name whose slug is already taken
// by a different tag must append a numeric suffix instead of failing.
func TestUpdateRenameSlugConflictAppendsSuffix(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	ctx := context.Background()

	// "好" occupies slug "hao".
	if _, err := svc.Create(ctx, "好"); err != nil {
		t.Fatalf("Create(好): %v", err)
	}
	victim, err := svc.Create(ctx, "旧名") // hash slug, name "旧名" free
	if err != nil {
		t.Fatalf("Create(旧名): %v", err)
	}

	got, err := svc.Update(ctx, victim.ID, "hao")
	if err != nil {
		t.Fatalf("Update rename with slug conflict: %v", err)
	}
	if got.Name != "hao" {
		t.Fatalf("renamed name = %q, want %q", got.Name, "hao")
	}
	if got.Slug != "hao-2" {
		t.Fatalf("renamed slug = %q, want %q (auto suffix)", got.Slug, "hao-2")
	}
}

// TestUpdateRenameDuplicateName is the acceptance "重名→tag_name_duplicate":
// renaming onto another tag's name is rejected.
func TestUpdateRenameDuplicateName(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	ctx := context.Background()

	if _, err := svc.Create(ctx, "热血"); err != nil {
		t.Fatalf("Create(热血): %v", err)
	}
	other, err := svc.Create(ctx, "旧名")
	if err != nil {
		t.Fatalf("Create(旧名): %v", err)
	}

	if _, err := svc.Update(ctx, other.ID, "热血"); !errors.Is(err, ErrNameDuplicate) {
		t.Fatalf("Update error = %v, want ErrNameDuplicate", err)
	}
}

func TestUpdateUnknownID(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	if _, err := svc.Update(context.Background(), 70000, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update error = %v, want ErrNotFound", err)
	}
}

// TestUpdateKeepsOwnNameAndSlugIsIdempotent: renaming a tag to its own name is
// a no-op (self-exclusion in both uk_name and uk_slug), never a conflict.
func TestUpdateToSelfIsIdempotent(t *testing.T) {
	svc, _ := newSvc(pinyinFake)
	ctx := context.Background()

	tag, err := svc.Create(ctx, "热血")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := svc.Update(ctx, tag.ID, "热血")
	if err != nil {
		t.Fatalf("Update to self: %v", err)
	}
	if got.Slug != "re-xue" {
		t.Fatalf("self-rename slug = %q, want %q", got.Slug, "re-xue")
	}
}

// nameRaceUpdateStore lets the pre-check pass (FindByName reports false) while
// the store still reports a name conflict on Update, simulating the uk_name
// race window that v11 update() maps to tag_name_duplicate instead of a 500.
type nameRaceUpdateStore struct {
	*MemoryStore
	findCalls int
}

func (s *nameRaceUpdateStore) FindByName(ctx context.Context, name string) (*Tag, bool, error) {
	s.findCalls++
	if s.findCalls == 1 {
		return nil, false, nil
	}
	return s.MemoryStore.FindByName(ctx, name)
}

func TestUpdateMapsRaceNameConflictToDuplicate(t *testing.T) {
	// Seed "热血" (id 1) and a second tag (id 2) to rename. The first
	// FindByName pre-check returns false (race window), but Update hits the
	// seeded name's uk_name.
	store := NewMemoryStore(
		Tag{ID: 1, Name: "热血", Slug: "re-xue"},
		Tag{ID: 2, Name: "旧名", Slug: "t-old"},
	)
	svc := New(&nameRaceUpdateStore{MemoryStore: store}, pinyinFake)

	_, err := svc.Update(context.Background(), 2, "热血")
	if !errors.Is(err, ErrNameDuplicate) {
		t.Fatalf("Update error = %v, want ErrNameDuplicate (race-mapped)", err)
	}
}

// --- sync / resolveIds / attachIds -----------------------------------------

func TestSyncWritesContentTagsInOrder(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	// "  乙  标签 " and "乙 标签" both normalize to "乙 标签" (one tag); the
	// de-dup keeps first-seen order: 乙 标签 (sort 1), 甲标签 (sort 2).
	if err := svc.Sync(ctx, 1, 100, []string{"  乙  标签 ", "甲标签", "乙 标签"}); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	ids := store.Refs(1, 100)
	if len(ids) != 2 {
		t.Fatalf("content_tag rows = %v, want 2", ids)
	}
	first, _, err := store.FindByID(ctx, ids[0])
	if err != nil || first == nil {
		t.Fatalf("FindByID(%d): %v", ids[0], err)
	}
	second, _, err := store.FindByID(ctx, ids[1])
	if err != nil || second == nil {
		t.Fatalf("FindByID(%d): %v", ids[1], err)
	}
	if first.Name != "乙 标签" || second.Name != "甲标签" {
		t.Fatalf("order = [%q, %q], want [乙 标签, 甲标签]", first.Name, second.Name)
	}
}

func TestSyncIdempotent(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	if err := svc.Sync(ctx, 1, 200, []string{"a", "b"}); err != nil {
		t.Fatalf("first Sync: %v", err)
	}
	if err := svc.Sync(ctx, 1, 200, []string{"a", "b"}); err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	if got := store.Refs(1, 200); len(got) != 2 {
		t.Fatalf("content_tag rows = %v, want 2 (idempotent)", got)
	}
}

func TestSyncReplacesDroppedTags(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	if err := svc.Sync(ctx, 1, 300, []string{"a", "b"}); err != nil {
		t.Fatalf("first Sync: %v", err)
	}
	if err := svc.Sync(ctx, 1, 300, []string{"b", "c"}); err != nil {
		t.Fatalf("second Sync: %v", err)
	}

	ids := store.Refs(1, 300)
	if len(ids) != 2 {
		t.Fatalf("content_tag rows = %v, want 2", ids)
	}
	names := make([]string, 0, 2)
	for _, id := range ids {
		tag, _, err := store.FindByID(ctx, id)
		if err != nil || tag == nil {
			t.Fatalf("FindByID(%d): %v", id, err)
		}
		names = append(names, tag.Name)
	}
	sort.Strings(names)
	if names[0] != "b" || names[1] != "c" {
		t.Fatalf("names = %v, want [b c]", names)
	}
}

func TestSyncFiltersEmptyNames(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	if err := svc.Sync(ctx, 1, 400, []string{"", "   ", "有效标签"}); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if got := store.Refs(1, 400); len(got) != 1 {
		t.Fatalf("content_tag rows = %v, want 1", got)
	}
}

func TestSyncOverlongNameRejected(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	long := strings.Repeat("汉", nameMaxLength+1)
	if err := svc.Sync(ctx, 1, 401, []string{long}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Sync error = %v, want ErrValidationFailed", err)
	}
	if got := store.Refs(1, 401); len(got) != 0 {
		t.Fatalf("content_tag rows = %v, want 0 (no partial write)", got)
	}
}

// TestSyncThenDeleteReferencedTagInUse is the acceptance "sync 后 content_tag
// 行数正确且删除仍被引用标签→tag_in_use": a tag linked by sync cannot be
// deleted while the reference remains.
func TestSyncThenDeleteReferencedTagInUse(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	if err := svc.Sync(ctx, 1, 500, []string{"被引用"}); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	tag, found, err := store.FindByName(ctx, "被引用")
	if err != nil || !found {
		t.Fatalf("FindByName(被引用): found=%v err=%v", found, err)
	}

	if err := svc.Delete(ctx, []int32{tag.ID}); !errors.Is(err, ErrTagInUse) {
		t.Fatalf("Delete error = %v, want ErrTagInUse", err)
	}
	if _, found, _ := store.FindByID(ctx, tag.ID); !found {
		t.Fatalf("referenced tag must not be deleted")
	}
}

func TestSyncDereferenceThenDeleteSucceeds(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	if err := svc.Sync(ctx, 1, 501, []string{"a", "b"}); err != nil {
		t.Fatalf("first Sync: %v", err)
	}
	// Re-sync dropping "a": the a reference row is removed but the tag row stays.
	if err := svc.Sync(ctx, 1, 501, []string{"b"}); err != nil {
		t.Fatalf("second Sync: %v", err)
	}

	a, found, err := store.FindByName(ctx, "a")
	if err != nil || !found {
		t.Fatalf("tag a must remain as a dictionary row after deref: found=%v err=%v", found, err)
	}
	if err := svc.Delete(ctx, []int32{a.ID}); err != nil {
		t.Fatalf("Delete after dereference: %v", err)
	}
}

// aliasStore folds the name "a" to the pre-seeded "A" row, simulating the DB's
// utf8mb4_0900_ai_ci collation where distinct strings resolve to one tag_id.
// It proves ResolveIds de-duplicates by resolved tag_id, not by input string.
type aliasStore struct {
	*MemoryStore
}

func (s *aliasStore) FindByName(ctx context.Context, name string) (*Tag, bool, error) {
	if name == "a" {
		name = "A"
	}
	return s.MemoryStore.FindByName(ctx, name)
}

func TestResolveIdsDedupesByTagID(t *testing.T) {
	store := NewMemoryStore(Tag{ID: 1, Name: "A", Slug: "a"})
	svc := New(&aliasStore{MemoryStore: store}, pinyinFake)

	ids, err := svc.ResolveIds(context.Background(), []string{"A", "a"})
	if err != nil {
		t.Fatalf("ResolveIds: %v", err)
	}
	if len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("ids = %v, want [1] (dedup by tag_id)", ids)
	}
}

func TestAttachIdsReplacesRows(t *testing.T) {
	svc, store := newSvc(pinyinFake)
	ctx := context.Background()

	ids, err := svc.ResolveIds(ctx, []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("ResolveIds: %v", err)
	}
	if err := svc.AttachIds(ctx, 1, 700, ids); err != nil {
		t.Fatalf("AttachIds: %v", err)
	}
	if got := store.Refs(1, 700); len(got) != 3 {
		t.Fatalf("content_tag rows = %v, want 3", got)
	}

	// Replace with just the middle id: old rows removed, one row remains with
	// sort 1.
	if err := svc.AttachIds(ctx, 1, 700, ids[1:2]); err != nil {
		t.Fatalf("AttachIds subset: %v", err)
	}
	got := store.Refs(1, 700)
	if len(got) != 1 || got[0] != ids[1] {
		t.Fatalf("after subset content_tag rows = %v, want [%d]", got, ids[1])
	}
}
