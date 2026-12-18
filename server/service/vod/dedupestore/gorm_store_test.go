// Gorm store adapter tests. They exercise the production dedupestore.GormStore
// — the vod-table replacement for dedupe.MemoryStore — against an isolated
// temp-file SQLite database whose vod tables are created from the
// service/vod/entity models (so the test runs the same column/unique contracts
// the adapter queries and the cascade deletes against). All data is synthetic
// and lives in t.TempDir() — no MySQL, network or real data is involved.
//
// The acceptance surface mirrors the task: TestD02/V12726 (retain=min keeps the
// smallest id and clears the doomed rows' split tables; retain=max, invalid
// retain, no-duplicates and recycled-rows-don't-participate negatives) and
// TestD02/G02 (the recycle-then-delete cascade clears the split tables; the
// reused deletecascade gate rejects a whole batch containing a non-recycled row
// and deletes nothing). Two extra chunk-boundary tests lock the fix for a
// leading empty chunk: unknown ids or an already-deleted first chunk must not
// abort the later chunks.
package dedupestore

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/deletecascade"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database whose schema mirrors the v11 vod
// tables via the entity models. The soft delete is the physical recycled_at
// column, not GORM's deleted_at.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "dedupestore.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := db.AutoMigrate(
		&entity.Vod{}, &entity.VodI18n{}, &entity.VodPerson{},
		&entity.VodPlaySource{}, &entity.VodPlayURL{},
		&entity.VodDownSource{}, &entity.VodDownURL{},
		&entity.VodPlot{},
	); err != nil {
		t.Fatalf("automigrate vod tables: %v", err)
	}
	return db
}

// seedVod inserts one synthetic vod row with an explicit id, name and recycle
// state.
func seedVod(t *testing.T, db *gorm.DB, id uint32, name string, recycledAt *time.Time) {
	t.Helper()
	if err := db.Create(&entity.Vod{ID: id, Name: name, RecycledAt: recycledAt}).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

// seedSplitTables populates one row in every split table the cascade deletes,
// so a test can prove the children are cleared (or, on a rejected batch, that
// they survive untouched).
func seedSplitTables(t *testing.T, db *gorm.DB, vodID uint32) {
	t.Helper()
	ps := entity.VodPlaySource{VodID: vodID, SID: 1, Flag: "m3u8"}
	if err := db.Create(&ps).Error; err != nil {
		t.Fatalf("seed play source for vod %d: %v", vodID, err)
	}
	if err := db.Create(&entity.VodPlayURL{VodID: vodID, SourceID: ps.ID, SID: 1, NID: 1, Name: "第1集", URL: "http://example.com/1.m3u8"}).Error; err != nil {
		t.Fatalf("seed play url for vod %d: %v", vodID, err)
	}
	ds := entity.VodDownSource{VodID: vodID, SID: 1, Flag: "mp4"}
	if err := db.Create(&ds).Error; err != nil {
		t.Fatalf("seed down source for vod %d: %v", vodID, err)
	}
	if err := db.Create(&entity.VodDownURL{VodID: vodID, SourceID: ds.ID, SID: 1, NID: 1, Name: "第1集", URL: "http://example.com/1.mp4"}).Error; err != nil {
		t.Fatalf("seed down url for vod %d: %v", vodID, err)
	}
	if err := db.Create(&entity.VodPerson{VodID: vodID, Role: 1, Name: "张三"}).Error; err != nil {
		t.Fatalf("seed person for vod %d: %v", vodID, err)
	}
	if err := db.Create(&entity.VodPlot{VodID: vodID, NID: 1, Name: "第1集"}).Error; err != nil {
		t.Fatalf("seed plot for vod %d: %v", vodID, err)
	}
	if err := db.Create(&entity.VodI18n{VodID: vodID, Lang: "en", Name: "Test"}).Error; err != nil {
		t.Fatalf("seed i18n for vod %d: %v", vodID, err)
	}
}

// countMain returns the number of vod rows with the given id.
func countMain(t *testing.T, db *gorm.DB, id uint32) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&entity.Vod{}).Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("count vod %d: %v", id, err)
	}
	return n
}

// countChildren returns the total number of split-table rows (across the seven
// cascade tables) carrying the given vod_id.
func countChildren(t *testing.T, db *gorm.DB, vodID uint32) int64 {
	t.Helper()
	var n int64
	for _, model := range []interface{}{
		&entity.VodPlayURL{}, &entity.VodPlaySource{},
		&entity.VodDownURL{}, &entity.VodDownSource{},
		&entity.VodPerson{}, &entity.VodPlot{}, &entity.VodI18n{},
	} {
		var c int64
		if err := db.Model(model).Where("vod_id = ?", vodID).Count(&c).Error; err != nil {
			t.Fatalf("count children for vod %d: %v", vodID, err)
		}
		n += c
	}
	return n
}

// loadRecycledAt returns the recycled_at of a vod row, failing when absent.
func loadRecycledAt(t *testing.T, db *gorm.DB, id uint32) *time.Time {
	t.Helper()
	var v entity.Vod
	if err := db.Where("id = ?", id).First(&v).Error; err != nil {
		t.Fatalf("load vod %d: %v", id, err)
	}
	return v.RecycledAt
}

// TestD02 is the domain-02 entry for this slice, grouping the V12726 dedupe
// acceptance and the G02 physical-delete cascade acceptance under stable
// sub-test names so `go test -run '^TestD02$'` selects them instead of
// silently matching zero tests.
func TestD02(t *testing.T) {
	t.Run("V12726", func(t *testing.T) {
		t.Run("retain_min_keeps_min_id_and_clears_split_tables", testRetainMinKeepsMinID)
		t.Run("retain_max_keeps_max_id", testRetainMaxKeepsMaxID)
		t.Run("invalid_retain_422_no_side_effects", testInvalidRetain)
		t.Run("no_duplicate_names_deleted_zero_no_side_effects", testNoDuplicates)
		t.Run("recycled_rows_do_not_participate", testRecycledRowsDoNotParticipate)
	})
	t.Run("G02", func(t *testing.T) {
		t.Run("recycle_then_delete_clears_split_tables", testRecycleThenDeleteClearsSplitTables)
		t.Run("non_recycled_batch_rejected_and_nothing_deleted", testNonRecycledBatchRejected)
	})
}

// testRetainMinKeepsMinID is the V12726 positive acceptance over the real
// adapter: three same-name active rows, retain=min keeps only the smallest id
// and physically deletes the other two together with their split-table rows.
func testRetainMinKeepsMinID(t *testing.T) {
	db := newTestDB(t)
	svc := dedupe.New(NewGormStore(db))
	ctx := context.Background()

	seedVod(t, db, 1, "同名片", nil)
	seedVod(t, db, 2, "同名片", nil)
	seedVod(t, db, 3, "同名片", nil)
	for _, id := range []uint32{1, 2, 3} {
		seedSplitTables(t, db, id)
	}

	deleted, err := svc.DeleteDuplicates(ctx, dedupe.RetainMin)
	if err != nil {
		t.Fatalf("DeleteDuplicates(min) err = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteDuplicates(min) = %d, want 2", deleted)
	}

	// 仅剩最小 id=1，且仍未回收。
	if countMain(t, db, 1) != 1 {
		t.Fatalf("vod 1 should remain")
	}
	if got := loadRecycledAt(t, db, 1); got != nil {
		t.Fatalf("vod 1 recycled_at = %v, want nil (retained active row)", got)
	}
	if got := countChildren(t, db, 1); got != 7 {
		t.Fatalf("vod 1 split-table rows = %d, want 7 (untouched)", got)
	}
	// 删除行主表与拆表行均清空。
	for _, id := range []uint32{2, 3} {
		if countMain(t, db, id) != 0 {
			t.Fatalf("vod %d should be physically deleted", id)
		}
		if got := countChildren(t, db, id); got != 0 {
			t.Fatalf("vod %d split-table rows = %d, want 0 (cascade cleared)", id, got)
		}
	}
}

// testRetainMaxKeepsMaxID is the retain=max mirror of the positive acceptance.
func testRetainMaxKeepsMaxID(t *testing.T) {
	db := newTestDB(t)
	svc := dedupe.New(NewGormStore(db))
	ctx := context.Background()

	seedVod(t, db, 10, "同名片", nil)
	seedVod(t, db, 20, "同名片", nil)
	seedVod(t, db, 30, "同名片", nil)
	for _, id := range []uint32{10, 20, 30} {
		seedSplitTables(t, db, id)
	}

	deleted, err := svc.DeleteDuplicates(ctx, dedupe.RetainMax)
	if err != nil {
		t.Fatalf("DeleteDuplicates(max) err = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteDuplicates(max) = %d, want 2", deleted)
	}
	if countMain(t, db, 30) != 1 || countChildren(t, db, 30) != 7 {
		t.Fatalf("vod 30 should remain with its 7 split-table rows")
	}
	for _, id := range []uint32{10, 20} {
		if countMain(t, db, id) != 0 {
			t.Fatalf("vod %d should be physically deleted", id)
		}
		if got := countChildren(t, db, id); got != 0 {
			t.Fatalf("vod %d split-table rows = %d, want 0", id, got)
		}
	}
}

// testInvalidRetain is the negative acceptance: retain outside {min,max} maps to
// validation_failed (422) before any read, so nothing is touched.
func testInvalidRetain(t *testing.T) {
	db := newTestDB(t)
	svc := dedupe.New(NewGormStore(db))
	ctx := context.Background()

	seedVod(t, db, 1, "同名片", nil)
	seedVod(t, db, 2, "同名片", nil)
	seedSplitTables(t, db, 1)
	seedSplitTables(t, db, 2)

	for _, retain := range []string{"", "middle", "MIN", "min,max", "first"} {
		deleted, err := svc.DeleteDuplicates(ctx, retain)
		if err == nil || dedupe.Code(err) != dedupe.CodeValidationFailed {
			t.Fatalf("DeleteDuplicates(%q) code = %q, err = %v; want validation_failed", retain, dedupe.Code(err), err)
		}
		if deleted != 0 {
			t.Fatalf("DeleteDuplicates(%q) = %d, want 0", retain, deleted)
		}
	}
	if countMain(t, db, 1) != 1 || countMain(t, db, 2) != 1 {
		t.Fatalf("rejected retain must not change rows")
	}
	if countChildren(t, db, 1) != 7 || countChildren(t, db, 2) != 7 {
		t.Fatalf("rejected retain must not touch split tables")
	}
}

// testNoDuplicates is the negative acceptance: with no duplicate names,
// deleted=0 and no side effects.
func testNoDuplicates(t *testing.T) {
	db := newTestDB(t)
	svc := dedupe.New(NewGormStore(db))
	ctx := context.Background()

	seedVod(t, db, 1, "片A", nil)
	seedVod(t, db, 2, "片B", nil)
	seedVod(t, db, 3, "片C", nil)
	for _, id := range []uint32{1, 2, 3} {
		seedSplitTables(t, db, id)
	}

	deleted, err := svc.DeleteDuplicates(ctx, dedupe.RetainMin)
	if err != nil {
		t.Fatalf("DeleteDuplicates(min) err = %v, want nil", err)
	}
	if deleted != 0 {
		t.Fatalf("DeleteDuplicates(min) = %d, want 0 (no duplicates)", deleted)
	}
	for _, id := range []uint32{1, 2, 3} {
		if countMain(t, db, id) != 1 || countChildren(t, db, id) != 7 {
			t.Fatalf("vod %d must be untouched when deleted=0", id)
		}
	}
}

// testRecycledRowsDoNotParticipate pins the "recycled 行不参与" rule at the
// adapter level: a recycled row sharing a name with an active row is neither
// kept as a duplicate counter nor deleted.
func testRecycledRowsDoNotParticipate(t *testing.T) {
	db := newTestDB(t)
	svc := dedupe.New(NewGormStore(db))
	ctx := context.Background()

	recycled := time.Now().Add(-time.Hour)
	seedVod(t, db, 1, "同名片", nil)
	seedVod(t, db, 2, "同名片", &recycled)
	seedSplitTables(t, db, 1)
	seedSplitTables(t, db, 2)

	deleted, err := svc.DeleteDuplicates(ctx, dedupe.RetainMin)
	if err != nil {
		t.Fatalf("DeleteDuplicates(min) err = %v, want nil", err)
	}
	if deleted != 0 {
		t.Fatalf("DeleteDuplicates(min) = %d, want 0 (recycled row not a duplicate)", deleted)
	}
	if countMain(t, db, 1) != 1 || loadRecycledAt(t, db, 1) != nil {
		t.Fatalf("vod 1 should remain active")
	}
	if got := loadRecycledAt(t, db, 2); got == nil {
		t.Fatalf("vod 2 recycled_at should stay non-nil (recycled row untouched)")
	}
	if countChildren(t, db, 1) != 7 || countChildren(t, db, 2) != 7 {
		t.Fatalf("children must be untouched")
	}
}

// testRecycleThenDeleteClearsSplitTables is the G02 counter-acceptance applied
// to the dedupe adapter's DeleteCascade: the adapter recycles the doomed active
// row, then the cascade physically deletes it and clears its split tables, while
// the retained active row stays untouched.
func testRecycleThenDeleteClearsSplitTables(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedVod(t, db, 1, "同名片", nil) // doomed active row
	seedVod(t, db, 2, "片B", nil)  // retained/other active row
	seedSplitTables(t, db, 1)
	seedSplitTables(t, db, 2)

	n, err := store.DeleteCascade(ctx, []uint32{1})
	if err != nil {
		t.Fatalf("DeleteCascade([1]) err = %v, want nil", err)
	}
	if n != 1 {
		t.Fatalf("DeleteCascade([1]) = %d, want 1", n)
	}
	if countMain(t, db, 1) != 0 {
		t.Fatalf("vod 1 should be physically deleted")
	}
	if got := countChildren(t, db, 1); got != 0 {
		t.Fatalf("vod 1 split-table rows = %d, want 0 (cascade cleared)", got)
	}
	// 未传入的活跃行不受影响。
	if countMain(t, db, 2) != 1 || loadRecycledAt(t, db, 2) != nil {
		t.Fatalf("vod 2 should remain active")
	}
	if got := countChildren(t, db, 2); got != 7 {
		t.Fatalf("vod 2 split-table rows = %d, want 7 (untouched)", got)
	}
}

// testNonRecycledBatchRejected pins the G02 gate the adapter reuses: the
// adapter's cascade is service/vod/deletecascade, whose Delete rejects the whole
// batch with vod_not_in_recycle when any selected row is not recycled, deleting
// nothing. This is the exact "未回收行整批拒绝且不删" behaviour the adapter
// delegates to after its recycle step.
func testNonRecycledBatchRejected(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	recycled := time.Now().Add(-time.Hour)
	seedVod(t, db, 1, "片1", &recycled)
	seedVod(t, db, 2, "片2", nil)
	seedSplitTables(t, db, 1)
	seedSplitTables(t, db, 2)

	n, err := store.cascade.Delete(ctx, []int64{1, 2})
	if code := deletecascade.NotInRecycleCode(err); code != "vod_not_in_recycle" {
		t.Fatalf("cascade.Delete([1,2]) code = %q, err = %v; want vod_not_in_recycle", code, err)
	}
	if n != 0 {
		t.Fatalf("cascade.Delete([1,2]) = %d, want 0", n)
	}
	// 1 仍在回收站，拆表行未清；2 未回收且未被删除。
	if countMain(t, db, 1) != 1 || loadRecycledAt(t, db, 1) == nil {
		t.Fatalf("rejected batch: vod 1 should still be in the recycle bin")
	}
	if got := countChildren(t, db, 1); got != 7 {
		t.Fatalf("rejected batch: vod 1 split-table rows = %d, want 7", got)
	}
	if countMain(t, db, 2) != 1 || loadRecycledAt(t, db, 2) != nil {
		t.Fatalf("rejected batch: vod 2 should remain active")
	}
	if got := countChildren(t, db, 2); got != 7 {
		t.Fatalf("rejected batch: vod 2 split-table rows = %d, want 7", got)
	}
}

// TestActiveRowsFiltersRecycled pins the ActiveRows projection: only non-
// recycled rows are returned, id-ascending, with their name.
func TestActiveRowsFiltersRecycled(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	recycled := time.Now().Add(-time.Hour)
	seedVod(t, db, 1, "片A", nil)
	seedVod(t, db, 2, "片B", &recycled)
	seedVod(t, db, 3, "片C", nil)

	rows, err := store.ActiveRows(ctx)
	if err != nil {
		t.Fatalf("ActiveRows err = %v, want nil", err)
	}
	want := []dedupe.ActiveRow{{ID: 1, Name: "片A"}, {ID: 3, Name: "片C"}}
	if len(rows) != len(want) {
		t.Fatalf("ActiveRows = %v, want %v (recycled row excluded)", rows, want)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Fatalf("ActiveRows[%d] = %v, want %v", i, rows[i], want[i])
		}
	}
}

// TestDeleteCascadeChunksAndSums proves the 1000-row chunking: a batch larger
// than one chunk is recycled-then-deleted in chunks and the deleted count is the
// sum across chunks. Main rows only (no split tables) keeps this lightweight.
func TestDeleteCascadeChunksAndSums(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	const total = chunkSize + 7
	ids := make([]uint32, total)
	for i := 0; i < total; i++ {
		id := uint32(i + 1)
		if err := db.Create(&entity.Vod{ID: id, Name: fmt.Sprintf("片%d", id)}).Error; err != nil {
			t.Fatalf("seed vod %d: %v", id, err)
		}
		ids[i] = id
	}

	n, err := store.DeleteCascade(ctx, ids)
	if err != nil {
		t.Fatalf("DeleteCascade(%d ids) err = %v, want nil", total, err)
	}
	if n != total {
		t.Fatalf("DeleteCascade(%d ids) = %d, want %d (chunked sum)", total, n, total)
	}
	var remaining int64
	if err := db.Model(&entity.Vod{}).Count(&remaining).Error; err != nil {
		t.Fatalf("count remaining vods: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("remaining vods = %d, want 0", remaining)
	}
}

// TestDeleteCascadeContinuesPastUnknownLeadingChunk is the regression lock for a
// leading empty chunk: a first chunk made entirely of unknown ids removes zero
// rows and must not abort the later chunks that do contain real ids. The store
// contract promises "unknown ids match no row and are ignored"; aborting here
// would silently skip the valid ids while still returning success.
func TestDeleteCascadeContinuesPastUnknownLeadingChunk(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	ids := make([]uint32, 0, chunkSize+7)
	for i := 0; i < chunkSize; i++ {
		ids = append(ids, uint32(100000+i)) // unknown ids (no row exists)
	}
	real := make([]uint32, 7)
	for i := 0; i < 7; i++ {
		id := uint32(9000 + i)
		real[i] = id
		seedVod(t, db, id, fmt.Sprintf("片%d", id), nil)
		seedSplitTables(t, db, id)
	}
	ids = append(ids, real...)

	n, err := store.DeleteCascade(ctx, ids)
	if err != nil {
		t.Fatalf("DeleteCascade(%d ids) err = %v, want nil", len(ids), err)
	}
	if n != 7 {
		t.Fatalf("DeleteCascade(%d ids) = %d, want 7 (unknown leading chunk must not skip real ids)", len(ids), n)
	}
	for _, id := range real {
		if countMain(t, db, id) != 0 {
			t.Fatalf("vod %d should be physically deleted", id)
		}
		if got := countChildren(t, db, id); got != 0 {
			t.Fatalf("vod %d split-table rows = %d, want 0", id, got)
		}
	}
}

// TestDeleteCascadeReplayContinuesPastDeletedChunk is the replay regression
// lock: after the first chunk was already deleted by an earlier call, a replayed
// call over the same id list sees removed == 0 for that chunk and must still
// process the later chunks that were not yet deleted.
func TestDeleteCascadeReplayContinuesPastDeletedChunk(t *testing.T) {
	db := newTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	first := make([]uint32, chunkSize)
	for i := 0; i < chunkSize; i++ {
		id := uint32(i + 1)
		first[i] = id
		if err := db.Create(&entity.Vod{ID: id, Name: fmt.Sprintf("片%d", id)}).Error; err != nil {
			t.Fatalf("seed vod %d: %v", id, err)
		}
	}
	if n, err := store.DeleteCascade(ctx, first); err != nil || n != chunkSize {
		t.Fatalf("DeleteCascade(first) = %d, %v; want %d, nil", n, err, chunkSize)
	}

	second := make([]uint32, 7)
	for i := 0; i < 7; i++ {
		id := uint32(5000 + i)
		second[i] = id
		seedVod(t, db, id, fmt.Sprintf("片%d", id), nil)
		seedSplitTables(t, db, id)
	}

	ids := append(append([]uint32{}, first...), second...)
	n, err := store.DeleteCascade(ctx, ids)
	if err != nil {
		t.Fatalf("DeleteCascade(replay) err = %v, want nil", err)
	}
	if n != 7 {
		t.Fatalf("DeleteCascade(replay) = %d, want 7 (already-deleted first chunk must not skip the rest)", n)
	}
	for _, id := range second {
		if countMain(t, db, id) != 0 {
			t.Fatalf("vod %d should be physically deleted", id)
		}
		if got := countChildren(t, db, id); got != 0 {
			t.Fatalf("vod %d split-table rows = %d, want 0", id, got)
		}
	}
}
