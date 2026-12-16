package typebatch

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// ---- helpers ---------------------------------------------------------------

func strPtr(s string) *string { return &s }
func int32Ptr(v int32) *int32 { return &v }

func ctx() context.Context { return context.Background() }

type typeInvalidation struct {
	id  int32
	mid int8
}

type recordingInvalidator struct {
	mu          sync.Mutex
	domains     []string
	invalidated []typeInvalidation
	homeCount   int
}

func (r *recordingInvalidator) BumpDomain(_ context.Context, domain string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.domains = append(r.domains, domain)
	return nil
}

func (r *recordingInvalidator) InvalidateType(_ context.Context, id int32, mid int8) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.invalidated = append(r.invalidated, typeInvalidation{id: id, mid: mid})
	return nil
}

func (r *recordingInvalidator) InvalidateHome(_ context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.homeCount++
	return nil
}

func (r *recordingInvalidator) Domains() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.domains...)
}

func (r *recordingInvalidator) Invalidated() []typeInvalidation {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]typeInvalidation(nil), r.invalidated...)
}

func (r *recordingInvalidator) HomeCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.homeCount
}

func containsStr(s []string, want string) bool {
	for _, v := range s {
		if v == want {
			return true
		}
	}
	return false
}

func hasInvalidation(invs []typeInvalidation, id int32, mid int8) bool {
	for _, inv := range invs {
		if inv.id == id && inv.mid == mid {
			return true
		}
	}
	return false
}

// ---- TestD03 acceptance umbrella -------------------------------------------

// TestD03 is the D03 domain entry for the type batch-write slice. It mirrors
// the task acceptance for V08668 (PATCH /admin/types/status) and V08569
// (PATCH /admin/types/batch): batch status=0 triggers the injected cache
// invalidation, a repeated batchStatus reports a stable updated count, an
// illegal status maps to validation_failed, and a batch update with any
// illegal item rolls back the whole batch with no partial writes.
func TestD03(t *testing.T) {
	t.Run("V08668", func(t *testing.T) {
		t.Run("batch_status_zero_triggers_invalidation", testBatchStatusZeroInvalidates)
		t.Run("batch_status_replay_is_idempotent", testBatchStatusReplay)
		t.Run("batch_status_illegal_status_validation_failed", testBatchStatusIllegalStatus)
	})
	t.Run("V08569", func(t *testing.T) {
		t.Run("batch_update_any_invalid_item_rolls_back", testBatchUpdateRollsBack)
	})
}

// testBatchStatusZeroInvalidates: disabling a batch of types (status=0) fires
// the injected CacheInvalidator — the search/legacy-search domains are bumped,
// the affected types (the ids plus their children) have their page caches
// invalidated, and the home cache is invalidated.
func testBatchStatusZeroInvalidates(t *testing.T) {
	store := NewMemoryStore(
		Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Pid: 0, Status: 1},
		Type{ID: 2, Name: "动作片", En: "action", Mid: 1, Pid: 1, Status: 1},
		Type{ID: 3, Name: "文章", En: "article", Mid: 2, Pid: 0, Status: 1},
	)
	inv := &recordingInvalidator{}
	svc := New(store, WithInvalidator(inv))

	n, err := svc.BatchStatus(ctx(), []int32{1}, 0)
	if err != nil {
		t.Fatalf("BatchStatus([1], 0): %v", err)
	}
	if n != 1 {
		t.Fatalf("updated = %d, want 1", n)
	}

	if got, _ := store.Get(1); got.Status != 0 {
		t.Fatalf("type 1 status = %d, want 0", got.Status)
	}

	domains := inv.Domains()
	for _, want := range []string{"type", "search", "legacy-search", "vod"} {
		if !containsStr(domains, want) {
			t.Fatalf("domains = %v, missing %q", domains, want)
		}
	}
	invs := inv.Invalidated()
	// Affected = type 1 (mid 1) plus its child type 2 (mid 1).
	if !hasInvalidation(invs, 1, 1) || !hasInvalidation(invs, 2, 1) {
		t.Fatalf("invalidated = %+v, want type 1 and its child type 2", invs)
	}
	// Article type 3 is mid 2 and not a child of 1, so it must not be touched.
	if hasInvalidation(invs, 3, 2) {
		t.Fatalf("invalidated = %+v, type 3 must not be invalidated", invs)
	}
	if inv.HomeCount() != 1 {
		t.Fatalf("home invalidations = %d, want 1", inv.HomeCount())
	}
}

// testBatchStatusReplay: a repeated batchStatus returns the same stable
// updated count (the deduplicated id count), and the persisted status is
// unchanged by the replay.
func testBatchStatusReplay(t *testing.T) {
	store := NewMemoryStore(
		Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1},
		Type{ID: 2, Name: "剧集", En: "series", Mid: 1, Status: 1},
	)
	svc := New(store)

	first, err := svc.BatchStatus(ctx(), []int32{1, 2, 1}, 0)
	if err != nil {
		t.Fatalf("first BatchStatus: %v", err)
	}
	// Deduplicated id count: [1,2] → 2.
	if first != 2 {
		t.Fatalf("first updated = %d, want 2", first)
	}

	second, err := svc.BatchStatus(ctx(), []int32{1, 2, 1}, 0)
	if err != nil {
		t.Fatalf("second BatchStatus: %v", err)
	}
	if second != first {
		t.Fatalf("replay updated = %d, want stable %d", second, first)
	}

	for _, id := range []int32{1, 2} {
		if got, _ := store.Get(id); got.Status != 0 {
			t.Fatalf("type %d status = %d, want 0", id, got.Status)
		}
	}
}

// testBatchStatusIllegalStatus: any status other than 0/1 maps to
// validation_failed with no write.
func testBatchStatusIllegalStatus(t *testing.T) {
	store := NewMemoryStore(Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1})
	svc := New(store)

	for _, status := range []int8{2, -1, 127} {
		_, err := svc.BatchStatus(ctx(), []int32{1}, status)
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("BatchStatus(status=%d) err = %v, want ErrValidationFailed", status, err)
		}
		if code := Code(err); code != CodeValidationFailed {
			t.Fatalf("Code = %q, want %q", code, CodeValidationFailed)
		}
	}

	// The illegal statuses must leave the row untouched.
	if got, _ := store.Get(1); got.Status != 1 {
		t.Fatalf("type 1 status = %d, want unchanged 1", got.Status)
	}
}

// testBatchUpdateRollsBack: a batch update where any item is illegal (missing
// id, duplicate en, empty pinyin) leaves every row untouched — no partial
// writes.
func testBatchUpdateRollsBack(t *testing.T) {
	t.Run("missing_id_rolls_back", func(t *testing.T) {
		store := NewMemoryStore(Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1})
		svc := New(store)

		_, err := svc.BatchUpdate(ctx(), []BatchUpdateItem{
			{ID: 1, Name: strPtr("电影改"), En: strPtr("movie2")},
			{ID: 999, Name: strPtr("不存在")},
		})
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}

		if got, _ := store.Get(1); got.Name != "电影" || got.En != "movie" {
			t.Fatalf("type 1 = %+v, want unchanged (no partial write)", got)
		}
	})

	t.Run("duplicate_en_rolls_back", func(t *testing.T) {
		store := NewMemoryStore(
			Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1},
			Type{ID: 2, Name: "剧集", En: "series", Mid: 1, Status: 1},
		)
		svc := New(store)

		_, err := svc.BatchUpdate(ctx(), []BatchUpdateItem{
			{ID: 1, Name: strPtr("电影改"), En: strPtr("renamed")},
			{ID: 2, Name: strPtr("剧集改"), En: strPtr("renamed")}, // 批内重复
		})
		if !errors.Is(err, ErrEnDuplicate) {
			t.Fatalf("err = %v, want ErrEnDuplicate", err)
		}

		if got, _ := store.Get(1); got.En != "movie" {
			t.Fatalf("type 1 en = %q, want unchanged %q", got.En, "movie")
		}
		if got, _ := store.Get(2); got.En != "series" {
			t.Fatalf("type 2 en = %q, want unchanged %q", got.En, "series")
		}
	})

	t.Run("empty_pinyin_rolls_back", func(t *testing.T) {
		store := NewMemoryStore(
			Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1},
			Type{ID: 2, Name: "剧集", En: "series", Mid: 1, Status: 1},
		)
		// ASCII-only pinyin table: a name of pure symbols yields an empty alias.
		svc := New(store)

		_, err := svc.BatchUpdate(ctx(), []BatchUpdateItem{
			{ID: 1, Name: strPtr("电影改"), En: strPtr("renamed")},
			{ID: 2, Name: strPtr("!!!"), En: nil}, // pinyin("!!!") == "" → validation_failed
		})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("err = %v, want ErrValidationFailed", err)
		}

		if got, _ := store.Get(1); got.En != "movie" {
			t.Fatalf("type 1 en = %q, want unchanged %q", got.En, "movie")
		}
		if got, _ := store.Get(2); got.En != "series" {
			t.Fatalf("type 2 en = %q, want unchanged %q", got.En, "series")
		}
	})
}

// ---- batchUpdate unit tests -------------------------------------------------

func TestBatchUpdateResolvesNameAndEn(t *testing.T) {
	store := NewMemoryStore(Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1})
	svc := New(store)

	n, err := svc.BatchUpdate(ctx(), []BatchUpdateItem{
		{ID: 1, Name: strPtr(" 动作片 "), En: strPtr("ACTION")},
	})
	if err != nil {
		t.Fatalf("BatchUpdate: %v", err)
	}
	if n != 1 {
		t.Fatalf("updated = %d, want 1", n)
	}

	got, _ := store.Get(1)
	// en is trimmed + lower-cased; name keeps its (non-blank) value verbatim.
	if got.En != "action" {
		t.Fatalf("en = %q, want %q", got.En, "action")
	}
	if got.Name != " 动作片 " {
		t.Fatalf("name = %q, want verbatim %q", got.Name, " 动作片 ")
	}
}

func TestBatchUpdateBlankNameDefaultsToUnknown(t *testing.T) {
	store := NewMemoryStore(Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1})
	svc := New(store, WithPinyin(func(name string, maxLen int) string {
		return "weizhi"
	}))

	_, err := svc.BatchUpdate(ctx(), []BatchUpdateItem{{ID: 1, Name: strPtr("   "), En: nil}})
	if err != nil {
		t.Fatalf("BatchUpdate: %v", err)
	}

	got, _ := store.Get(1)
	if got.Name != unknownName {
		t.Fatalf("name = %q, want %q", got.Name, unknownName)
	}
	if got.En != "weizhi" {
		t.Fatalf("en = %q, want pinyin fallback %q", got.En, "weizhi")
	}
}

func TestBatchUpdateOptionalFieldsMerge(t *testing.T) {
	store := NewMemoryStore(Type{
		ID: 1, Name: "电影", En: "movie", Mid: 1, Sort: 3,
		Tpl: "a", TplList: "b", TplDetail: "c", Status: 1,
	})
	svc := New(store)

	_, err := svc.BatchUpdate(ctx(), []BatchUpdateItem{
		{ID: 1, Name: strPtr("电影"), En: strPtr("movie"), Sort: int32Ptr(9), Tpl: strPtr("x")},
	})
	if err != nil {
		t.Fatalf("BatchUpdate: %v", err)
	}

	got, _ := store.Get(1)
	if got.Sort != 9 {
		t.Fatalf("sort = %d, want 9", got.Sort)
	}
	if got.Tpl != "x" {
		t.Fatalf("tpl = %q, want %q", got.Tpl, "x")
	}
	// Not submitted → keep existing.
	if got.TplList != "b" || got.TplDetail != "c" {
		t.Fatalf("tpl_list/tpl_detail = %q/%q, want kept %q/%q", got.TplList, got.TplDetail, "b", "c")
	}
}

func TestBatchUpdateSelfEnUnchangedIsAllowed(t *testing.T) {
	store := NewMemoryStore(Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1})
	svc := New(store)

	_, err := svc.BatchUpdate(ctx(), []BatchUpdateItem{
		{ID: 1, Name: strPtr("电影改"), En: strPtr("movie")}, // en unchanged → self-excluded, ok
	})
	if err != nil {
		t.Fatalf("BatchUpdate: %v", err)
	}
	if got, _ := store.Get(1); got.Name != "电影改" {
		t.Fatalf("name = %q, want %q", got.Name, "电影改")
	}
}

func TestBatchUpdateDuplicateEnWithExistingRow(t *testing.T) {
	store := NewMemoryStore(
		Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1},
		Type{ID: 2, Name: "剧集", En: "series", Mid: 1, Status: 1},
	)
	svc := New(store)

	_, err := svc.BatchUpdate(ctx(), []BatchUpdateItem{
		{ID: 1, Name: strPtr("电影改"), En: strPtr("series")}, // series 已被 type 2 占用
	})
	if !errors.Is(err, ErrEnDuplicate) {
		t.Fatalf("err = %v, want ErrEnDuplicate", err)
	}
}

func TestBatchUpdateEmptyItems(t *testing.T) {
	svc := New(NewMemoryStore())
	_, err := svc.BatchUpdate(ctx(), nil)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed", err)
	}
}

func TestBatchUpdateNonPositiveID(t *testing.T) {
	svc := New(NewMemoryStore(Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1}))
	_, err := svc.BatchUpdate(ctx(), []BatchUpdateItem{{ID: 0, Name: strPtr("x"), En: strPtr("x")}})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed", err)
	}
}

func TestBatchUpdateFiresTypeDomainAndTypeInvalidation(t *testing.T) {
	store := NewMemoryStore(
		Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1},
		Type{ID: 2, Name: "文章", En: "art", Mid: 2, Status: 1},
	)
	inv := &recordingInvalidator{}
	svc := New(store, WithInvalidator(inv))

	_, err := svc.BatchUpdate(ctx(), []BatchUpdateItem{
		{ID: 1, Name: strPtr("电影改"), En: strPtr("movie2")},
		{ID: 2, Name: strPtr("文章改"), En: strPtr("art2")},
	})
	if err != nil {
		t.Fatalf("BatchUpdate: %v", err)
	}

	if !containsStr(inv.Domains(), "type") {
		t.Fatalf("domains = %v, missing %q", inv.Domains(), "type")
	}
	invs := inv.Invalidated()
	if !hasInvalidation(invs, 1, 1) || !hasInvalidation(invs, 2, 2) {
		t.Fatalf("invalidated = %+v, want types 1 (mid1) and 2 (mid2)", invs)
	}
	// batchUpdate never invalidates home or the search domains.
	if inv.HomeCount() != 0 {
		t.Fatalf("home invalidations = %d, want 0", inv.HomeCount())
	}
	if containsStr(inv.Domains(), "search") {
		t.Fatalf("domains = %v, must not bump search", inv.Domains())
	}
}

// ---- batchStatus unit tests -------------------------------------------------

func TestBatchStatusNotFound(t *testing.T) {
	store := NewMemoryStore(Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1})
	svc := New(store)

	_, err := svc.BatchStatus(ctx(), []int32{1, 999}, 0)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	// No partial write: type 1 must stay enabled.
	if got, _ := store.Get(1); got.Status != 1 {
		t.Fatalf("type 1 status = %d, want unchanged 1", got.Status)
	}
}

func TestBatchStatusEmptyAndNonPositiveIDs(t *testing.T) {
	svc := New(NewMemoryStore(Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1}))

	if _, err := svc.BatchStatus(ctx(), nil, 0); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("empty ids err = %v, want ErrValidationFailed", err)
	}
	if _, err := svc.BatchStatus(ctx(), []int32{1, -1}, 0); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("non-positive id err = %v, want ErrValidationFailed", err)
	}
}

func TestBatchStatusDeduplicatesIDs(t *testing.T) {
	store := NewMemoryStore(Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1})
	svc := New(store)

	n, err := svc.BatchStatus(ctx(), []int32{1, 1, 1}, 0)
	if err != nil {
		t.Fatalf("BatchStatus: %v", err)
	}
	if n != 1 {
		t.Fatalf("updated = %d, want deduplicated 1", n)
	}
}

func TestBatchStatusInvalidatesContentDomainOnlyForRelevantMids(t *testing.T) {
	store := NewMemoryStore(
		Type{ID: 1, Name: "电影", En: "movie", Mid: 1, Status: 1},
		Type{ID: 8, Name: "演员", En: "actor", Mid: 8, Status: 1},
	)
	inv := &recordingInvalidator{}
	svc := New(store, WithInvalidator(inv))

	_, err := svc.BatchStatus(ctx(), []int32{1, 8}, 0)
	if err != nil {
		t.Fatalf("BatchStatus: %v", err)
	}

	domains := inv.Domains()
	// mid 1 → vod domain; mid 8 (actor) has no content-domain bump.
	if !containsStr(domains, "vod") {
		t.Fatalf("domains = %v, missing %q", domains, "vod")
	}
	for _, bad := range []string{"actor", "website"} {
		if containsStr(domains, bad) {
			t.Fatalf("domains = %v, must not bump %q", domains, bad)
		}
	}
}
