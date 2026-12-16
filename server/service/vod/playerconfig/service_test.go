package playerconfig

import (
	"context"
	"testing"
)

func newService(seed ...SeededRow) (*Service, *MemoryStore) {
	store := NewMemoryStore(seed...)
	return New(store, LangPolicy{}), store
}

func wantCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want machine code %q", want)
	}
	if got := Code(err); got != want {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", got, want, err)
	}
}

// TestD02 is the domain-02 entry for this slice. It owns the three task
// acceptance criteria under stable sub-test names:
//
//	V10559 POST /admin/players duplicate code → 422 player_code_duplicate
//	V10635 DELETE player referenced by vod_play_source.flag → 422 player_in_use
//	V10918 PATCH /admin/players/sorts one-shot per-code ordering
//
// so `go test -run '^TestD02$'` selects them, mirroring the other domain-slice
// entries. The broader V10494–V12012 coverage lives in the other Test* functions
// in this package.
func TestD02(t *testing.T) {
	t.Run("V10559", func(t *testing.T) {
		t.Run("duplicate_code_422", testPlayerDuplicateCode)
		t.Run("pure_digit_code_normalized", testPlayerDigitCode)
		t.Run("case_insensitive_duplicate", testPlayerCaseDup)
	})
	t.Run("V10635", func(t *testing.T) {
		t.Run("referenced_delete_422_in_use", testPlayerInUseDelete)
		t.Run("missing_delete_404", testPlayerMissingDelete)
		t.Run("unreferenced_delete_ok", testPlayerDeleteOK)
	})
	t.Run("V10918", func(t *testing.T) {
		t.Run("one_shot_sort", testPlayerSorts)
		t.Run("sort_last_wins_and_skips_missing", testPlayerSortsLastWins)
	})
}

func testPlayerDuplicateCode(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService()
	if _, err := svc.Create(ctx, KindPlayer, map[string]any{"code": "dplayer", "name": "DPlayer"}); err != nil {
		t.Fatalf("first create err = %v, want nil", err)
	}
	_, err := svc.Create(ctx, KindPlayer, map[string]any{"code": "dplayer"})
	wantCode(t, err, CodePlayerCodeDuplicate)
}

func testPlayerDigitCode(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService()
	got, err := svc.Create(ctx, KindPlayer, map[string]any{"code": "123"})
	if err != nil {
		t.Fatalf("create(123) err = %v, want nil", err)
	}
	if got["code"] != "123_" {
		t.Fatalf("create(123).code = %v, want %q (pure digit gets trailing _)", got["code"], "123_")
	}
	// Re-importing the raw digit must upsert the same row, not create a second.
	got2, err := svc.Create(ctx, KindPlayer, map[string]any{"code": "123"})
	wantCode(t, err, CodePlayerCodeDuplicate)
	_ = got2
}

func testPlayerCaseDup(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService()
	if _, err := svc.Create(ctx, KindPlayer, map[string]any{"code": "dplayer"}); err != nil {
		t.Fatal(err)
	}
	// uk_code is case-insensitive: "DPLAYER" collides with "dplayer".
	_, err := svc.Create(ctx, KindPlayer, map[string]any{"code": "DPLAYER"})
	wantCode(t, err, CodePlayerCodeDuplicate)
}

func testPlayerInUseDelete(t *testing.T) {
	ctx := context.Background()
	svc, store := newService(SeededRow{KindPlayer, Row{ID: 1, Code: "a", Name: "a", Status: 1}})
	store.Reference(KindPlayer, "vod_play_source", "flag", "a")
	err := svc.Delete(ctx, KindPlayer, []string{"a"})
	wantCode(t, err, CodePlayerInUse)
}

func testPlayerMissingDelete(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(SeededRow{KindPlayer, Row{ID: 1, Code: "a", Name: "a", Status: 1}})
	err := svc.Delete(ctx, KindPlayer, []string{"a", "missing"})
	wantCode(t, err, CodeNotFound)
}

func testPlayerDeleteOK(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(SeededRow{KindPlayer, Row{ID: 1, Code: "a", Name: "a", Status: 1}})
	if err := svc.Delete(ctx, KindPlayer, []string{"a"}); err != nil {
		t.Fatalf("Delete(a) err = %v, want nil", err)
	}
	if _, err := svc.Show(ctx, KindPlayer, "a"); Code(err) != CodeNotFound {
		t.Fatalf("Show(a) after delete err = %v, want not_found", err)
	}
}

func testPlayerSorts(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(
		SeededRow{KindPlayer, Row{ID: 1, Code: "a", Name: "a", Sort: 0}},
		SeededRow{KindPlayer, Row{ID: 2, Code: "b", Name: "b", Sort: 0}},
		SeededRow{KindPlayer, Row{ID: 3, Code: "c", Name: "c", Sort: 0}},
	)
	updated, err := svc.Sorts(ctx, KindPlayer, []SortItem{{Code: "a", Sort: 30}, {Code: "b", Sort: 10}, {Code: "c", Sort: 20}})
	if err != nil {
		t.Fatalf("Sorts err = %v, want nil", err)
	}
	if updated != 3 {
		t.Fatalf("Sorts updated = %d, want 3", updated)
	}
	// List is ordered by sort ASC: b(10), c(20), a(30).
	res, err := svc.List(ctx, KindPlayer, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 3 || res.Items[0]["code"] != "b" || res.Items[1]["code"] != "c" || res.Items[2]["code"] != "a" {
		t.Fatalf("List order = %v, want [b c a]", res.Items)
	}
}

func testPlayerSortsLastWins(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(SeededRow{KindPlayer, Row{ID: 1, Code: "a", Name: "a", Sort: 0}})
	updated, err := svc.Sorts(ctx, KindPlayer, []SortItem{{Code: "a", Sort: 5}, {Code: "a", Sort: 9}, {Code: "nope", Sort: 1}})
	if err != nil {
		t.Fatalf("Sorts err = %v, want nil", err)
	}
	if updated != 1 {
		t.Fatalf("Sorts updated = %d, want 1 (missing code skipped)", updated)
	}
	row, _ := svc.Show(ctx, KindPlayer, "a")
	if row["sort"] != 9 {
		t.Fatalf("sort after last-wins = %v, want 9", row["sort"])
	}
}
