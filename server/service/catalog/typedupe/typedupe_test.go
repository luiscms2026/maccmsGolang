package typedupe

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// ctx returns a background context for tests.
func ctx() context.Context { return context.Background() }

// recordingInvalidator implements both CacheInvalidator and PageCacheInvalidator
// and records every call for assertions.
type recordingInvalidator struct {
	domains []string
	ids     []int32
}

func (r *recordingInvalidator) BumpDomain(_ context.Context, domain string) error {
	r.domains = append(r.domains, domain)
	return nil
}

func (r *recordingInvalidator) InvalidateType(_ context.Context, id int32) error {
	r.ids = append(r.ids, id)
	return nil
}

func int32s(vs ...int32) []int32 { return vs }

// TestD03 is the duplicate-category slice acceptance umbrella. It covers the
// preview grouping + recommended_keep rule, the transactional clean (content/
// child/union re-pointing, i18n+type deletion, backup row), and the two
// required validation_failed negatives (keep in delete_ids, empty actions).
func TestD03(t *testing.T) {
	t.Run("preview_groups_and_recommends_keep", testPreviewGroupsAndRecommends)
	t.Run("clean_repoints_and_backs_up", testCleanRepointsAndBacksUp)
	t.Run("clean_keep_in_delete_ids_validation_failed", testCleanKeepInDeleteIDs)
	t.Run("clean_empty_actions_validation_failed", testCleanEmptyActions)
}

// testPreviewGroupsAndRecommends builds two duplicate groups — the same
// (name, pid) under two different mids — and asserts the grouping, the
// maintained-first / content_count-desc / id-asc recommendation, and the
// per-item counts/flags.
func testPreviewGroupsAndRecommends(t *testing.T) {
	store := NewMemoryStore()
	// Group 1: mid=1, pid=0, name="动作".
	store.AddType(Type{ID: 1, Name: "动作", En: "action-1", Mid: 1, Pid: 0})                // content 0, not maintained
	store.AddType(Type{ID: 2, Name: "动作", En: "action-2", Mid: 1, Pid: 0, Sort: 1})       // maintained (sort)
	store.AddType(Type{ID: 3, Name: "动作", En: "action-3", Mid: 1, Pid: 0, Logo: "l.png"}) // maintained (logo), fewer content than 5? see below
	// Give id=2 five vod rows, id=3 two vod rows; id=1 none.
	for i := 0; i < 5; i++ {
		store.AddContent("vod", 2, 0)
	}
	store.AddContent("vod", 3, 0)
	store.AddContent("vod", 0, 3) // derived parent also counts toward id=3
	// Group 2: same name/pid, different mid (art).
	store.AddType(Type{ID: 4, Name: "动作", En: "action-art-1", Mid: 2, Pid: 0})
	store.AddType(Type{ID: 5, Name: "动作", En: "action-art-2", Mid: 2, Pid: 0, Sort: 2})

	svc := New(store)
	groups, err := svc.Preview(ctx())
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}

	// Deterministic order: (mid, pid, name) → mid=1 group first, then mid=2.
	g1 := groups[0]
	if g1.Mid != 1 || g1.Pid != 0 || g1.Name != "动作" {
		t.Fatalf("g1 identity = (%d,%d,%q), want (1,0,动作)", g1.Mid, g1.Pid, g1.Name)
	}
	if len(g1.Items) != 3 {
		t.Fatalf("g1 items = %d, want 3", len(g1.Items))
	}
	// Recommendation: maintained first (id 2, 3), then content_count desc
	// (id 2 has 5, id 3 has 2), then id asc. So order 2, 3, 1 and keep = 2.
	if g1.RecommendedKeep != 2 {
		t.Fatalf("g1 recommended_keep = %d, want 2", g1.RecommendedKeep)
	}
	wantOrder := []int32{2, 3, 1}
	for i, item := range g1.Items {
		if item.ID != wantOrder[i] {
			t.Fatalf("g1 items[%d].ID = %d, want %d", i, item.ID, wantOrder[i])
		}
	}
	// Per-item counts/flags.
	if g1.Items[0].ContentCount != 5 || !g1.Items[0].Maintained {
		t.Fatalf("id2 item = %+v, want content 5, maintained", g1.Items[0])
	}
	if g1.Items[1].ContentCount != 2 || !g1.Items[1].Maintained {
		t.Fatalf("id3 item = %+v, want content 2, maintained (type_id_1 counts)", g1.Items[1])
	}
	if g1.Items[2].ContentCount != 0 || g1.Items[2].Maintained {
		t.Fatalf("id1 item = %+v, want content 0, not maintained", g1.Items[2])
	}

	g2 := groups[1]
	if g2.Mid != 2 || g2.RecommendedKeep != 5 {
		t.Fatalf("g2 = (mid %d, keep %d), want (mid 2, keep 5)", g2.Mid, g2.RecommendedKeep)
	}
}

// testCleanRepointsAndBacksUp exercises the full clean transaction: content
// re-pointing (type_id counted, type_id_1 uncounted), child pid re-pointing,
// union_ids re-pointing, i18n+type deletion and the backup row.
func testCleanRepointsAndBacksUp(t *testing.T) {
	store := NewMemoryStore()
	store.SetNow(func() time.Time { return time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC) })

	keep := Type{ID: 10, Name: "动作", En: "action", Mid: 1, Pid: 0, Sort: 5}
	dup := Type{ID: 20, Name: "动作", En: "action-dup", Mid: 1, Pid: 0}
	store.AddType(keep)
	store.AddType(dup)
	store.AddType(Type{ID: 30, Name: "子分类", En: "sub", Mid: 1, Pid: 20}) // child of dup
	store.AddType(Type{ID: 40, Name: "其他", En: "other", Mid: 1, Pid: 0, UnionIDs: []int32{20, 30, 20}})

	// Content: primary dup row, derived dup row, and a keep row that must not move.
	store.AddContent("vod", 20, 0)
	store.AddContent("vod", 0, 20)
	store.AddContent("vod", 10, 0)

	// i18n for the duplicate.
	store.AddI18n(I18n{TypeID: 20, Lang: "en", Name: "Action"})
	store.AddI18n(I18n{TypeID: 20, Lang: "ja", Name: "アクション"})
	store.AddI18n(I18n{TypeID: 10, Lang: "en", Name: "ActionKeep"}) // must survive

	inv := &recordingInvalidator{}
	svc := New(store, WithCacheInvalidator(inv), WithPageCacheInvalidator(inv))

	res, err := svc.Clean(ctx(), []CleanAction{{KeepID: 10, DeleteIDs: []int32{20}}}, 7)
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if res.Deleted != 1 || res.RepointedContent != 1 || res.RepointedChildren != 1 || res.BackupID != 1 {
		t.Fatalf("Clean result = %+v, want {1 1 1 1}", res)
	}

	// Deleted type and its i18n are gone; keep and its i18n survive.
	if store.Type(20) != nil {
		t.Fatalf("dup type 20 must be deleted")
	}
	if store.Type(10) == nil || store.Type(30) == nil || store.Type(40) == nil {
		t.Fatalf("keep/child/other types must survive")
	}
	remaining := map[int32]bool{}
	for _, r := range store.I18n() {
		remaining[r.TypeID] = true
	}
	if remaining[20] {
		t.Fatalf("i18n for dup type 20 must be removed")
	}
	if !remaining[10] {
		t.Fatalf("i18n for keep type 10 must survive")
	}

	// Content re-pointing: type_id=20 → 10 (counted), type_id_1=20 → 10 (uncounted);
	// the keep row (10,0) is untouched. Three rows remain: two (10,0) and one (0,10).
	rows := store.ContentRows()
	if len(rows) != 3 {
		t.Fatalf("content rows = %d, want 3", len(rows))
	}
	primary, derived := 0, 0
	for _, c := range rows {
		if c.table != "vod" {
			t.Fatalf("unexpected content table %q", c.table)
		}
		switch {
		case c.typeID == 10 && c.typeID1 == 0:
			primary++
		case c.typeID == 0 && c.typeID1 == 10:
			derived++
		default:
			t.Fatalf("unexpected content row %+v", c)
		}
	}
	if primary != 2 || derived != 1 {
		t.Fatalf("content re-pointing wrong: (10,0)=%d (0,10)=%d, want 2/1 (rows %+v)", primary, derived, rows)
	}

	// Child pid re-pointing.
	if got := store.Type(30); got.Pid != 10 {
		t.Fatalf("child 30 pid = %d, want 10", got.Pid)
	}
	// union_ids re-pointing: [20,30,20] → [10,30].
	if got := store.Type(40).UnionIDs; !equalInt32(got, []int32{10, 30}) {
		t.Fatalf("type 40 union_ids = %v, want [10 30]", got)
	}

	// Backup row.
	backups := store.Backups()
	if len(backups) != 1 {
		t.Fatalf("backups = %d, want 1", len(backups))
	}
	b := backups[0]
	if b.adminID != 7 || b.deletedCount != 1 || b.createdAt.UTC() != time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC) {
		t.Fatalf("backup meta = (%d,%d,%v)", b.adminID, b.deletedCount, b.createdAt)
	}
	if len(b.payload.Types) != 1 || b.payload.Types[0].ID != 20 {
		t.Fatalf("backup types = %+v, want [20]", b.payload.Types)
	}
	if len(b.payload.I18n) != 2 {
		t.Fatalf("backup i18n = %d rows, want 2", len(b.payload.I18n))
	}
	if b.payload.Repointed.Content != 1 || b.payload.Repointed.Children != 1 || b.payload.Repointed.UnionIDs != 1 {
		t.Fatalf("backup repointed = %+v, want {1 1 1}", b.payload.Repointed)
	}

	// Cache invalidation fired once per sink, with the deleted id.
	if len(inv.domains) != 1 || inv.domains[0] != "type" {
		t.Fatalf("BumpDomain = %v, want [type]", inv.domains)
	}
	if !equalInt32(inv.ids, []int32{20}) {
		t.Fatalf("InvalidateType ids = %v, want [20]", inv.ids)
	}
}

// testCleanKeepInDeleteIDs asserts the keep∈delete_ids negative → validation_failed.
func testCleanKeepInDeleteIDs(t *testing.T) {
	store := NewMemoryStore()
	store.AddType(Type{ID: 1, Name: "动作", En: "a1", Mid: 1})
	store.AddType(Type{ID: 2, Name: "动作", En: "a2", Mid: 1})

	svc := New(store)
	_, err := svc.Clean(ctx(), []CleanAction{{KeepID: 1, DeleteIDs: []int32{1, 2}}}, 0)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Clean err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want %q", Code(err), CodeValidationFailed)
	}
	// No mutation.
	if store.Type(1) == nil || store.Type(2) == nil {
		t.Fatalf("rejected clean must leave rows in place")
	}
}

// testCleanEmptyActions asserts the empty-actions negative → validation_failed.
func testCleanEmptyActions(t *testing.T) {
	svc := New(NewMemoryStore())
	_, err := svc.Clean(ctx(), nil, 0)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Clean(nil) err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want %q", Code(err), CodeValidationFailed)
	}
}

// TestCleanDifferentGroupRejected asserts a delete row with a different
// name/pid/mid → validation_failed and no mutation.
func TestCleanDifferentGroupRejected(t *testing.T) {
	store := NewMemoryStore()
	store.AddType(Type{ID: 1, Name: "动作", En: "a1", Mid: 1})
	store.AddType(Type{ID: 2, Name: "动作", En: "a2", Mid: 1})
	store.AddType(Type{ID: 3, Name: "剧情", En: "b1", Mid: 1}) // different name

	svc := New(store)
	_, err := svc.Clean(ctx(), []CleanAction{{KeepID: 1, DeleteIDs: []int32{3}}}, 0)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Clean err = %v, want ErrValidationFailed", err)
	}
	if store.Type(3) == nil {
		t.Fatalf("different-group row must not be deleted")
	}
}

// TestCleanMissingKeepNotFound asserts a missing keep id → not_found.
func TestCleanMissingKeepNotFound(t *testing.T) {
	store := NewMemoryStore()
	store.AddType(Type{ID: 2, Name: "动作", En: "a2", Mid: 1})

	svc := New(store)
	_, err := svc.Clean(ctx(), []CleanAction{{KeepID: 999, DeleteIDs: []int32{2}}}, 0)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Clean err = %v, want ErrNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("code = %q, want %q", Code(err), CodeNotFound)
	}
}

// TestCleanMissingDeleteNotFound asserts a missing delete id → not_found, even
// though the keep row exists.
func TestCleanMissingDeleteNotFound(t *testing.T) {
	store := NewMemoryStore()
	store.AddType(Type{ID: 1, Name: "动作", En: "a1", Mid: 1})

	svc := New(store)
	_, err := svc.Clean(ctx(), []CleanAction{{KeepID: 1, DeleteIDs: []int32{888}}}, 0)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Clean err = %v, want ErrNotFound", err)
	}
}

// TestCleanOverLimitRejected asserts the validate-layer bounds: >100 actions
// and >100 delete ids both → validation_failed.
func TestCleanOverLimitRejected(t *testing.T) {
	store := NewMemoryStore()
	store.AddType(Type{ID: 1, Name: "动作", En: "a1", Mid: 1})

	svc := New(store)
	// 101 actions.
	manyActions := make([]CleanAction, 101)
	for i := range manyActions {
		manyActions[i] = CleanAction{KeepID: 1, DeleteIDs: []int32{2}}
	}
	if _, err := svc.Clean(ctx(), manyActions, 0); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("101 actions err = %v, want ErrValidationFailed", err)
	}
	// 101 delete ids in one action.
	manyIDs := make([]int32, 101)
	for i := range manyIDs {
		manyIDs[i] = int32(i + 2)
	}
	if _, err := svc.Clean(ctx(), []CleanAction{{KeepID: 1, DeleteIDs: manyIDs}}, 0); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("101 delete ids err = %v, want ErrValidationFailed", err)
	}
}

// TestCleanUnsupportedStore asserts the capability gap is reported when the
// store does not implement Cleaner.
func TestCleanUnsupportedStore(t *testing.T) {
	svc := New(previewOnlyStore{})
	_, err := svc.Clean(ctx(), []CleanAction{{KeepID: 1, DeleteIDs: []int32{2}}}, 0)
	if !errors.Is(err, ErrCleanUnsupported) {
		t.Fatalf("Clean err = %v, want ErrCleanUnsupported", err)
	}
}

// TestPreviewReadOnly asserts preview performs no mutation.
func TestPreviewReadOnly(t *testing.T) {
	store := NewMemoryStore()
	store.AddType(Type{ID: 1, Name: "动作", En: "a1", Mid: 1})
	store.AddType(Type{ID: 2, Name: "动作", En: "a2", Mid: 1})

	svc := New(store)
	if _, err := svc.Preview(ctx()); err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if len(store.Types()) != 2 {
		t.Fatalf("preview must not mutate types")
	}
	if len(store.Backups()) != 0 {
		t.Fatalf("preview must not write backups")
	}
}

// TestCleanAllOrNothingAcrossActions asserts the single-transaction contract:
// when the second action fails, the first action's deletions/re-pointings must
// roll back too (v11 Db::transaction). No partial success is visible.
func TestCleanAllOrNothingAcrossActions(t *testing.T) {
	store := NewMemoryStore()
	store.AddType(Type{ID: 1, Name: "动作", En: "a1", Mid: 1})
	store.AddType(Type{ID: 2, Name: "动作", En: "a2", Mid: 1})
	store.AddType(Type{ID: 3, Name: "剧情", En: "b1", Mid: 1})
	store.AddType(Type{ID: 4, Name: "剧情", En: "b2", Mid: 1})

	svc := New(store)
	// First action is valid; second action's keep id (999) is missing.
	_, err := svc.Clean(ctx(), []CleanAction{
		{KeepID: 1, DeleteIDs: []int32{2}},
		{KeepID: 999, DeleteIDs: []int32{4}},
	}, 0)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Clean err = %v, want ErrNotFound", err)
	}
	// Nothing from the first action may have leaked: id 2 still exists and no
	// backup was written.
	if store.Type(2) == nil {
		t.Fatalf("first action must have rolled back: id 2 must still exist")
	}
	if store.Type(1) == nil {
		t.Fatalf("keep id 1 must still exist")
	}
	if len(store.Backups()) != 0 {
		t.Fatalf("failed clean must not write a backup")
	}
}

// TestCleanEmptyDeleteIDsRejected asserts a delete_ids that collapses to empty
// (all duplicates of the keep id) → validation_failed.
func TestCleanEmptyDeleteIDsRejected(t *testing.T) {
	store := NewMemoryStore()
	store.AddType(Type{ID: 1, Name: "动作", En: "a1", Mid: 1})
	store.AddType(Type{ID: 2, Name: "动作", En: "a2", Mid: 1})

	svc := New(store)
	_, err := svc.Clean(ctx(), []CleanAction{{KeepID: 1, DeleteIDs: []int32{}}}, 0)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("empty delete_ids err = %v, want ErrValidationFailed", err)
	}
}

// TestMarshalPayload asserts the backup payload marshals to the v11
// type_clean_backup.payload JSON shape (UTF-8 unescaped, the four keys).
func TestMarshalPayload(t *testing.T) {
	p := BackupPayload{
		Types:     []Type{{ID: 20, Name: "动作", En: "action-dup", Mid: 1}},
		I18n:      []I18n{{TypeID: 20, Lang: "en", Name: "Action"}},
		Actions:   []CleanAction{{KeepID: 10, DeleteIDs: []int32{20}}},
		Repointed: BackupRepointed{Content: 1, Children: 1, UnionIDs: 1},
	}
	b, err := MarshalPayload(p)
	if err != nil {
		t.Fatalf("MarshalPayload: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("payload is not valid JSON: %v", err)
	}
	for _, k := range []string{"types", "i18n", "actions", "repointed"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("payload missing key %q: %s", k, b)
		}
	}
}

// previewOnlyStore implements only Store (not Cleaner), for the capability-gap
// test.
type previewOnlyStore struct{}

func (previewOnlyStore) DuplicateKeys(context.Context) ([]DupKey, error) { return nil, nil }
func (previewOnlyStore) FindGroup(context.Context, string, int32, int8) ([]*Type, error) {
	return nil, nil
}
func (previewOnlyStore) ContentCount(context.Context, int8, int32) (int, error) { return 0, nil }
func (previewOnlyStore) ChildCount(context.Context, int32) (int, error)         { return 0, nil }

func equalInt32(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
