package dedupe

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// TestD03 is the D03 domain entry for this slice, grouping the V18169
// (POST /admin/arts/dedupe) and V18936 (POST /admin/mangas/dedupe) acceptance
// items under stable sub-test names so `go test -run '^TestD03$'` selects them
// instead of silently matching zero tests. The HTTP routing, bearerAuth
// art.delete|manga.delete permission and shared envelope are the integrator's
// job; here the service-level success and failure branches are exercised.
func TestD03(t *testing.T) {
	t.Run("V18169", func(t *testing.T) {
		t.Run("retain_min_keeps_min_id", testArtRetainMinKeepsMinID)
		t.Run("retain_max_keeps_max_id", testArtRetainMaxKeepsMaxID)
		t.Run("invalid_retain_validation_failed", testArtInvalidRetain)
		t.Run("recycled_rows_not_participating", testArtRecycledRowsNotParticipating)
		t.Run("cascade_clears_related_rows", testArtCascadeClearsRelatedRows)
	})
	t.Run("V18936", func(t *testing.T) {
		t.Run("retain_min_keeps_min_id", testMangaRetainMinKeepsMinID)
		t.Run("retain_max_keeps_max_id", testMangaRetainMaxKeepsMaxID)
		t.Run("invalid_retain_validation_failed", testMangaInvalidRetain)
		t.Run("recycled_rows_not_participating", testMangaRecycledRowsNotParticipating)
		t.Run("cascade_clears_related_rows", testMangaCascadeClearsRelatedRows)
	})
}

// testArtRetainMinKeepsMinID is the art positive acceptance: three same-name
// active rows, retain=min keeps only the smallest id and physically deletes the
// other two.
func testArtRetainMinKeepsMinID(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 10, Name: "同名文章", Related: RelatedCounts{I18n: 2, Tags: 3, Classes: 1}},
		Seed{ID: 20, Name: "同名文章", Related: RelatedCounts{I18n: 2, Tags: 3, Classes: 1}},
		Seed{ID: 30, Name: "同名文章", Related: RelatedCounts{I18n: 2, Tags: 3, Classes: 1}},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(context.Background(), Art, "min")
	if err != nil {
		t.Fatalf("DeleteDuplicates(art, min) err = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteDuplicates(art, min) = %d, want 2", deleted)
	}

	ids := store.ActiveIDs()
	if !reflect.DeepEqual(ids, []int32{10}) {
		t.Fatalf("after retain=min active ids = %v, want [10]", ids)
	}
}

// testArtRetainMaxKeepsMaxID is the art retain=max mirror: keeps the largest id.
func testArtRetainMaxKeepsMaxID(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 10, Name: "同名文章"},
		Seed{ID: 20, Name: "同名文章"},
		Seed{ID: 30, Name: "同名文章"},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(context.Background(), Art, "max")
	if err != nil {
		t.Fatalf("DeleteDuplicates(art, max) err = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteDuplicates(art, max) = %d, want 2", deleted)
	}

	ids := store.ActiveIDs()
	if !reflect.DeepEqual(ids, []int32{30}) {
		t.Fatalf("after retain=max active ids = %v, want [30]", ids)
	}
}

// testArtInvalidRetain covers the art negative acceptance: anything other than
// min/max is rejected before any grouping or deletion.
func testArtInvalidRetain(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 10, Name: "同名文章"},
		Seed{ID: 20, Name: "同名文章"},
	)
	svc := New(store)

	for _, retain := range []string{"", "MAX", "Min", "both", "0"} {
		deleted, err := svc.DeleteDuplicates(context.Background(), Art, retain)
		if !errors.Is(err, ErrInvalidRetain) {
			t.Fatalf("DeleteDuplicates(art, %q) err = %v, want ErrInvalidRetain", retain, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code(%q) = %q, want validation_failed", retain, Code(err))
		}
		if deleted != 0 {
			t.Fatalf("DeleteDuplicates(art, %q) = %d, want 0 on failure", retain, deleted)
		}
	}

	if ids := store.ActiveIDs(); len(ids) != 2 {
		t.Fatalf("after invalid retain active ids = %v, want both rows untouched", ids)
	}
}

// testArtRecycledRowsNotParticipating covers "已回收行不参与判重": a recycled
// row sharing a name must not turn that name into a duplicate group and must
// not be deleted.
func testArtRecycledRowsNotParticipating(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 1, Name: "甲"},
		Seed{ID: 2, Name: "甲", Recycled: true},
		Seed{ID: 10, Name: "乙"},
		Seed{ID: 11, Name: "乙"},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(context.Background(), Art, "min")
	if err != nil {
		t.Fatalf("DeleteDuplicates(art, min) err = %v, want nil", err)
	}
	// Only "乙" is a duplicate group (2 active rows); "甲" has one active row.
	if deleted != 1 {
		t.Fatalf("DeleteDuplicates(art, min) = %d, want 1", deleted)
	}

	if !store.Exists(1) || !store.Exists(10) || store.Exists(11) {
		t.Fatalf("after dedupe existence = {1:%v 10:%v 11:%v}, want {1,10} kept, 11 deleted",
			store.Exists(1), store.Exists(10), store.Exists(11))
	}
	if !store.Recycled(2) {
		t.Fatalf("recycled row id 2 was un-recycled or removed, want untouched")
	}
}

// testArtCascadeClearsRelatedRows proves the art cascade clears content_tag /
// content_class / art_i18n of a deleted row while a retained row's related rows
// stay untouched.
func testArtCascadeClearsRelatedRows(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 1, Name: "同名", Related: RelatedCounts{I18n: 2, Tags: 4, Classes: 3, Relations: 1}},
		Seed{ID: 2, Name: "同名", Related: RelatedCounts{I18n: 5, Tags: 6, Classes: 7, Relations: 8}},
		Seed{ID: 3, Name: "同名", Related: RelatedCounts{I18n: 1, Tags: 1, Classes: 1, Relations: 1}},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(context.Background(), Art, "min")
	if err != nil {
		t.Fatalf("DeleteDuplicates(art, min) err = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteDuplicates(art, min) = %d, want 2", deleted)
	}

	// The retained row (min id 1) keeps its related rows.
	if got := store.Related(1); got != (RelatedCounts{I18n: 2, Tags: 4, Classes: 3, Relations: 1}) {
		t.Fatalf("retained id 1 related = %+v, want unchanged", got)
	}
	// The deleted rows' related rows are gone (the main row is gone, so the
	// aggregate reads zero).
	if got := store.Related(2); got != (RelatedCounts{}) {
		t.Fatalf("deleted id 2 related = %+v, want zero (cascade cleared)", got)
	}
	if got := store.Related(3); got != (RelatedCounts{}) {
		t.Fatalf("deleted id 3 related = %+v, want zero (cascade cleared)", got)
	}
}

// testMangaRetainMinKeepsMinID is the manga positive acceptance mirror of the
// art one.
func testMangaRetainMinKeepsMinID(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 10, Name: "同名漫画", Related: RelatedCounts{I18n: 2, Tags: 3, Classes: 1, Chapters: 5}},
		Seed{ID: 20, Name: "同名漫画", Related: RelatedCounts{I18n: 2, Tags: 3, Classes: 1, Chapters: 5}},
		Seed{ID: 30, Name: "同名漫画", Related: RelatedCounts{I18n: 2, Tags: 3, Classes: 1, Chapters: 5}},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(context.Background(), Manga, "min")
	if err != nil {
		t.Fatalf("DeleteDuplicates(manga, min) err = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteDuplicates(manga, min) = %d, want 2", deleted)
	}

	if ids := store.ActiveIDs(); !reflect.DeepEqual(ids, []int32{10}) {
		t.Fatalf("after retain=min active ids = %v, want [10]", ids)
	}
}

// testMangaRetainMaxKeepsMaxID is the manga retain=max mirror.
func testMangaRetainMaxKeepsMaxID(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 10, Name: "同名漫画"},
		Seed{ID: 20, Name: "同名漫画"},
		Seed{ID: 30, Name: "同名漫画"},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(context.Background(), Manga, "max")
	if err != nil {
		t.Fatalf("DeleteDuplicates(manga, max) err = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteDuplicates(manga, max) = %d, want 2", deleted)
	}

	if ids := store.ActiveIDs(); !reflect.DeepEqual(ids, []int32{30}) {
		t.Fatalf("after retain=max active ids = %v, want [30]", ids)
	}
}

// testMangaInvalidRetain covers the manga negative acceptance.
func testMangaInvalidRetain(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 10, Name: "同名漫画"},
		Seed{ID: 20, Name: "同名漫画"},
	)
	svc := New(store)

	for _, retain := range []string{"", "MAX", "Min", "both", "0"} {
		deleted, err := svc.DeleteDuplicates(context.Background(), Manga, retain)
		if !errors.Is(err, ErrInvalidRetain) {
			t.Fatalf("DeleteDuplicates(manga, %q) err = %v, want ErrInvalidRetain", retain, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code(%q) = %q, want validation_failed", retain, Code(err))
		}
		if deleted != 0 {
			t.Fatalf("DeleteDuplicates(manga, %q) = %d, want 0 on failure", retain, deleted)
		}
	}

	if ids := store.ActiveIDs(); len(ids) != 2 {
		t.Fatalf("after invalid retain active ids = %v, want both rows untouched", ids)
	}
}

// testMangaRecycledRowsNotParticipating covers the manga recycled-row rule.
func testMangaRecycledRowsNotParticipating(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 1, Name: "甲"},
		Seed{ID: 2, Name: "甲", Recycled: true},
		Seed{ID: 10, Name: "乙"},
		Seed{ID: 11, Name: "乙"},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(context.Background(), Manga, "min")
	if err != nil {
		t.Fatalf("DeleteDuplicates(manga, min) err = %v, want nil", err)
	}
	if deleted != 1 {
		t.Fatalf("DeleteDuplicates(manga, min) = %d, want 1", deleted)
	}

	if !store.Exists(1) || !store.Exists(10) || store.Exists(11) {
		t.Fatalf("after dedupe existence = {1:%v 10:%v 11:%v}, want {1,10} kept, 11 deleted",
			store.Exists(1), store.Exists(10), store.Exists(11))
	}
	if !store.Recycled(2) {
		t.Fatalf("recycled row id 2 was un-recycled or removed, want untouched")
	}
}

// testMangaCascadeClearsRelatedRows proves the manga cascade clears manga_i18n /
// manga_chapter / content_tag / content_class of a deleted row.
func testMangaCascadeClearsRelatedRows(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 1, Name: "同名", Related: RelatedCounts{I18n: 2, Tags: 4, Classes: 3, Relations: 1, Chapters: 9}},
		Seed{ID: 2, Name: "同名", Related: RelatedCounts{I18n: 5, Tags: 6, Classes: 7, Relations: 8, Chapters: 9}},
		Seed{ID: 3, Name: "同名", Related: RelatedCounts{I18n: 1, Tags: 1, Classes: 1, Relations: 1, Chapters: 9}},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(context.Background(), Manga, "max")
	if err != nil {
		t.Fatalf("DeleteDuplicates(manga, max) err = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteDuplicates(manga, max) = %d, want 2", deleted)
	}

	if got := store.Related(3); got != (RelatedCounts{I18n: 1, Tags: 1, Classes: 1, Relations: 1, Chapters: 9}) {
		t.Fatalf("retained id 3 related = %+v, want unchanged", got)
	}
	if got := store.Related(1); got != (RelatedCounts{}) {
		t.Fatalf("deleted id 1 related = %+v, want zero (cascade cleared)", got)
	}
	if got := store.Related(2); got != (RelatedCounts{}) {
		t.Fatalf("deleted id 2 related = %+v, want zero (cascade cleared)", got)
	}
}

// TestDuplicatesToDelete pins the pure grouping/keep/delete decision against a
// mixed multi-group input: two duplicate groups, one single-name row, and an
// out-of-order seed.
func TestDuplicatesToDelete(t *testing.T) {
	rows := []Row{
		{ID: 30, Name: "乙"},
		{ID: 10, Name: "乙"},
		{ID: 20, Name: "乙"},
		{ID: 1, Name: "甲"},
		{ID: 5, Name: "丙"},
		{ID: 7, Name: "丙"},
	}

	if got := duplicatesToDelete(rows, RetainMin); !reflect.DeepEqual(got, []int32{7, 20, 30}) {
		t.Fatalf("duplicatesToDelete(min) = %v, want [7 20 30]", got)
	}
	if got := duplicatesToDelete(rows, RetainMax); !reflect.DeepEqual(got, []int32{5, 10, 20}) {
		t.Fatalf("duplicatesToDelete(max) = %v, want [5 10 20]", got)
	}
}

// TestCode pins the machine-code mapping for the retain rejection.
func TestCode(t *testing.T) {
	if Code(nil) != "" {
		t.Fatalf("Code(nil) = %q, want empty", Code(nil))
	}
	if Code(ErrInvalidRetain) != CodeValidationFailed {
		t.Fatalf("Code(ErrInvalidRetain) = %q, want %q", Code(ErrInvalidRetain), CodeValidationFailed)
	}
	if Code(errors.New("unrelated")) != "" {
		t.Fatalf("Code(unrelated) = %q, want empty", Code(errors.New("unrelated")))
	}
}

// TestNoDuplicatesZeroSideEffects verifies that distinct names produce a 0
// deletion count and leave every row (and its related rows) untouched.
func TestNoDuplicatesZeroSideEffects(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 1, Name: "甲", Related: RelatedCounts{I18n: 1, Tags: 1}},
		Seed{ID: 2, Name: "乙", Related: RelatedCounts{I18n: 2, Tags: 2}},
		Seed{ID: 3, Name: "丙", Related: RelatedCounts{I18n: 3, Tags: 3}},
	)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(context.Background(), Art, "min")
	if err != nil {
		t.Fatalf("DeleteDuplicates(art, min) err = %v, want nil", err)
	}
	if deleted != 0 {
		t.Fatalf("DeleteDuplicates(art, min) = %d, want 0", deleted)
	}
	if ids := store.ActiveIDs(); !reflect.DeepEqual(ids, []int32{1, 2, 3}) {
		t.Fatalf("after no-duplicates active ids = %v, want [1 2 3]", ids)
	}
	if got := store.Related(2); got != (RelatedCounts{I18n: 2, Tags: 2}) {
		t.Fatalf("no-duplicates related(2) = %+v, want unchanged", got)
	}
}

// TestStoreFailurePropagates proves a cascade failure is surfaced verbatim and
// never swallowed, and a nil store fails instead of silently succeeding.
func TestStoreFailurePropagates(t *testing.T) {
	store := NewMemoryStore(
		Seed{ID: 1, Name: "同名"},
		Seed{ID: 2, Name: "同名"},
	)
	boom := errors.New("boom: cascade failed")
	store.FailPurgeCascade(boom)
	svc := New(store)

	deleted, err := svc.DeleteDuplicates(context.Background(), Art, "min")
	if !errors.Is(err, boom) {
		t.Fatalf("DeleteDuplicates err = %v, want %v", err, boom)
	}
	if deleted != 0 {
		t.Fatalf("DeleteDuplicates deleted = %d, want 0 on failure", deleted)
	}
	// The failure happened before deletion, so both rows remain.
	if ids := store.ActiveIDs(); !reflect.DeepEqual(ids, []int32{1, 2}) {
		t.Fatalf("after failed cascade active ids = %v, want [1 2]", ids)
	}

	// Nil store: every call fails rather than silently reporting success.
	empty := New(nil)
	if _, err := empty.DeleteDuplicates(context.Background(), Art, "min"); err == nil {
		t.Fatalf("nil store DeleteDuplicates err = nil, want non-nil")
	}
}
