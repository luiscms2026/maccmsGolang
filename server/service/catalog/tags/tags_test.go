package tags

import (
	"context"
	"errors"
	"fmt"
	"regexp"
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
