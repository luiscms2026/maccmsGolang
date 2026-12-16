package dedupe

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func wantCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want machine code %q", want)
	}
	if got := Code(err); got != want {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", got, want, err)
	}
}

// TestD02 is the domain-02 entry for this slice, grouping the V12726
// (POST /admin/vods/dedupe) acceptance under stable sub-test names so
// `go test -run '^TestD02$'` selects them instead of silently matching zero
// tests.
func TestD02(t *testing.T) {
	t.Run("V12726", func(t *testing.T) {
		t.Run("retain_min_keeps_min_id_and_clears_split_tables", testRetainMinKeepsMinID)
		t.Run("retain_max_keeps_max_id", testRetainMaxKeepsMaxID)
		t.Run("invalid_retain_422_no_side_effects", testInvalidRetain)
		t.Run("no_duplicate_names_deleted_zero_no_side_effects", testNoDuplicates)
		t.Run("recycled_rows_do_not_participate", testRecycledRowsDoNotParticipate)
	})
}

// testRetainMinKeepsMinID is the positive acceptance: three same-name active
// rows, retain=min keeps only the smallest id and physically deletes the other
// two together with their split-table rows.
func testRetainMinKeepsMinID(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Seed{ID: 1, Name: "同名片", Children: 7},
		Seed{ID: 2, Name: "同名片", Children: 7},
		Seed{ID: 3, Name: "同名片", Children: 7},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(ctx, RetainMin)
	if err != nil {
		t.Fatalf("DeleteDuplicates(min) err = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteDuplicates(min) = %d, want 2", deleted)
	}

	// 仅剩最小 id=1。
	if got := store.ActiveIDs(); !reflect.DeepEqual(got, []uint32{1}) {
		t.Fatalf("active ids = %v, want [1]", got)
	}
	if store.Count(1) != 1 {
		t.Fatalf("vod 1 should remain")
	}
	// 保留行的拆表行原样。
	if got := store.Children(1); got != 7 {
		t.Fatalf("vod 1 children = %d, want 7 (untouched)", got)
	}
	// 删除行主表与拆表行均清空。
	for _, id := range []uint32{2, 3} {
		if store.Count(id) != 0 {
			t.Fatalf("vod %d should be physically deleted", id)
		}
		if got := store.Children(id); got != -1 {
			t.Fatalf("vod %d children = %d, want -1 (cascade cleared)", id, got)
		}
	}
}

// testRetainMaxKeepsMaxID is the retain=max mirror of the positive acceptance.
func testRetainMaxKeepsMaxID(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Seed{ID: 10, Name: "同名片", Children: 5},
		Seed{ID: 20, Name: "同名片", Children: 5},
		Seed{ID: 30, Name: "同名片", Children: 5},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(ctx, RetainMax)
	if err != nil {
		t.Fatalf("DeleteDuplicates(max) err = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteDuplicates(max) = %d, want 2", deleted)
	}
	if got := store.ActiveIDs(); !reflect.DeepEqual(got, []uint32{30}) {
		t.Fatalf("active ids = %v, want [30]", got)
	}
	if store.Count(30) != 1 || store.Children(30) != 5 {
		t.Fatalf("vod 30 should remain with its 5 children")
	}
	for _, id := range []uint32{10, 20} {
		if store.Count(id) != 0 {
			t.Fatalf("vod %d should be physically deleted", id)
		}
	}
}

// testInvalidRetain is the negative acceptance: retain outside {min,max} maps to
// validation_failed (422) before any read, so nothing is touched.
func testInvalidRetain(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Seed{ID: 1, Name: "同名片", Children: 7},
		Seed{ID: 2, Name: "同名片", Children: 7},
	)
	svc := New(store)

	for _, retain := range []string{"", "middle", "MIN", "min,max", "first"} {
		deleted, err := svc.DeleteDuplicates(ctx, retain)
		wantCode(t, err, CodeValidationFailed)
		if deleted != 0 {
			t.Fatalf("DeleteDuplicates(%q) = %d, want 0", retain, deleted)
		}
	}

	if got := store.ActiveIDs(); !reflect.DeepEqual(got, []uint32{1, 2}) {
		t.Fatalf("rejected retain must not change rows: active ids = %v, want [1 2]", got)
	}
}

// testNoDuplicates is the negative acceptance: with no duplicate names,
// deleted=0 and no side effects (every row and its children survive).
func testNoDuplicates(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Seed{ID: 1, Name: "片A", Children: 3},
		Seed{ID: 2, Name: "片B", Children: 4},
		Seed{ID: 3, Name: "片C", Children: 5},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(ctx, RetainMin)
	if err != nil {
		t.Fatalf("DeleteDuplicates(min) err = %v, want nil", err)
	}
	if deleted != 0 {
		t.Fatalf("DeleteDuplicates(min) = %d, want 0 (no duplicates)", deleted)
	}

	if got := store.ActiveIDs(); !reflect.DeepEqual(got, []uint32{1, 2, 3}) {
		t.Fatalf("active ids = %v, want [1 2 3]", got)
	}
	if store.Children(1) != 3 || store.Children(2) != 4 || store.Children(3) != 5 {
		t.Fatalf("children must be untouched when deleted=0")
	}
}

// testRecycledRowsDoNotParticipate pins the "recycled 行不参与" rule: a recycled
// row sharing a name with an active row is neither kept as a duplicate counter
// nor deleted, so the single active row has no active sibling and nothing is
// deleted.
func testRecycledRowsDoNotParticipate(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		Seed{ID: 1, Name: "同名片", Children: 7},
		Seed{ID: 2, Name: "同名片", Recycled: true, Children: 9},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(ctx, RetainMin)
	if err != nil {
		t.Fatalf("DeleteDuplicates(min) err = %v, want nil", err)
	}
	if deleted != 0 {
		t.Fatalf("DeleteDuplicates(min) = %d, want 0 (recycled row not a duplicate)", deleted)
	}
	if got := store.ActiveIDs(); !reflect.DeepEqual(got, []uint32{1}) {
		t.Fatalf("active ids = %v, want [1]", got)
	}
	if store.Count(2) != 1 {
		t.Fatalf("recycled vod 2 must remain untouched")
	}
	if store.Children(1) != 7 || store.Children(2) != 9 {
		t.Fatalf("children must be untouched")
	}
}

// TestDuplicatesToDelete pins the pure grouping/retain decision independently of
// the store.
func TestDuplicatesToDelete(t *testing.T) {
	rows := []ActiveRow{
		{ID: 5, Name: "A"},
		{ID: 1, Name: "A"},
		{ID: 9, Name: "A"},
		{ID: 2, Name: "B"},
		{ID: 3, Name: "C"},
		{ID: 4, Name: "C"},
	}

	if got := duplicatesToDelete(rows, RetainMin); !reflect.DeepEqual(got, []uint32{4, 5, 9}) {
		t.Fatalf("duplicatesToDelete(min) = %v, want [4 5 9]", got)
	}
	if got := duplicatesToDelete(rows, RetainMax); !reflect.DeepEqual(got, []uint32{1, 3, 5}) {
		t.Fatalf("duplicatesToDelete(max) = %v, want [1 3 5]", got)
	}
	if got := duplicatesToDelete(nil, RetainMin); len(got) != 0 {
		t.Fatalf("duplicatesToDelete(nil) = %v, want empty", got)
	}
}

// TestDeleteDuplicatesPropagatesStoreErrors proves a store read/cascade failure
// is surfaced, never swallowed.
func TestDeleteDuplicatesPropagatesStoreErrors(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")

	store := NewMemoryStore(
		Seed{ID: 1, Name: "同名片", Children: 7},
		Seed{ID: 2, Name: "同名片", Children: 7},
	)
	svc := New(store)

	store.FailDeleteCascade(boom)
	deleted, err := svc.DeleteDuplicates(ctx, RetainMin)
	if !errors.Is(err, boom) {
		t.Fatalf("DeleteDuplicates err = %v, want boom", err)
	}
	if deleted != 0 {
		t.Fatalf("DeleteDuplicates = %d, want 0 on failure", deleted)
	}
	// 故障注入后行未被删除（无副作用）。
	if got := store.ActiveIDs(); !reflect.DeepEqual(got, []uint32{1, 2}) {
		t.Fatalf("active ids = %v, want [1 2] (cascade failure must not delete)", got)
	}
	store.FailDeleteCascade(nil)

	// nil store 必须在读阶段失败，不得静默成功。
	if _, err := New(nil).DeleteDuplicates(ctx, RetainMin); err == nil {
		t.Fatal("DeleteDuplicates with nil store = nil, want errNotConfigured")
	}
}
