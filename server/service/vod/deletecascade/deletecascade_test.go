package deletecascade

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database whose schema mirrors the v11 vod
// tables via the entity models (so the test exercises the same column/unique
// contracts the cascade deletes against). All data is synthetic; the file lives
// in t.TempDir() and is removed automatically. The soft delete is the physical
// recycled_at column, not GORM's deleted_at.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "deletecascade.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		&contentTag{}, &contentClass{},
	); err != nil {
		t.Fatalf("automigrate vod tables: %v", err)
	}
	return db
}

// seedVod inserts one synthetic vod row with an explicit id and recycle state.
func seedVod(t *testing.T, db *gorm.DB, id uint32, recycledAt *time.Time) {
	t.Helper()
	if err := db.Create(&entity.Vod{ID: id, Name: fmt.Sprintf("片%d", id), RecycledAt: recycledAt}).Error; err != nil {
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

// seedCatalogLinks populates the D03 catalog association rows for one vod
// (mid=1, rid=vodID): two content_tag rows and two content_class rows, so a
// test can prove they are cleared on a successful delete (and survive a
// rejected batch untouched).
func seedCatalogLinks(t *testing.T, db *gorm.DB, vodID uint32) {
	t.Helper()
	rid := int32(vodID)
	for _, tagID := range []int32{10, 20} {
		if err := db.Create(&contentTag{Mid: midVod, RID: rid, TagID: tagID, Sort: int16(tagID % 10)}).Error; err != nil {
			t.Fatalf("seed content_tag (rid %d, tag %d): %v", vodID, tagID, err)
		}
	}
	for _, classID := range []int32{5, 6} {
		if err := db.Create(&contentClass{Mid: midVod, RID: rid, ClassID: classID, Sort: int16(classID)}).Error; err != nil {
			t.Fatalf("seed content_class (rid %d, class %d): %v", vodID, classID, err)
		}
	}
}

// countCatalogLinks returns the number of content_tag + content_class rows for
// the given vod (mid=1, rid=vodID).
func countCatalogLinks(t *testing.T, db *gorm.DB, vodID uint32) int64 {
	t.Helper()
	var n int64
	for _, model := range []interface{}{&contentTag{}, &contentClass{}} {
		var c int64
		if err := db.Model(model).Where("mid = ? AND rid = ?", midVod, vodID).Count(&c).Error; err != nil {
			t.Fatalf("count catalog links for vod %d: %v", vodID, err)
		}
		n += c
	}
	return n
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

// TestD02 is the domain-02 entry for this slice, grouping the G02 physical
// delete-cascade acceptance under stable sub-test names so `go test -run
// '^TestD02$'` selects them instead of silently matching zero tests.
func TestD02(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("whole_batch_rejected_when_any_not_recycled_and_nothing_deleted", testWholeBatchRejectedWhenAnyNotRecycled)
		t.Run("recycled_only_delete_clears_split_tables", testRecycledOnlyDeleteClearsSplitTables)
	})
}

// testWholeBatchRejectedWhenAnyNotRecycled is domains/02-vod.md G02 positive:
// recycle vod_id=1, then DELETE [1, not-recycled 2] must reject the whole batch
// with vod_not_in_recycle — vod 1 stays in the recycle bin with its split-table
// children intact, and vod 2 is untouched.
func testWholeBatchRejectedWhenAnyNotRecycled(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	recycled := time.Now().Add(-time.Hour)
	seedVod(t, db, 1, &recycled)
	seedVod(t, db, 2, nil)
	seedSplitTables(t, db, 1)
	seedSplitTables(t, db, 2)
	seedCatalogLinks(t, db, 1)
	seedCatalogLinks(t, db, 2)

	n, err := svc.Delete(ctx, []int64{1, 2})
	if code := NotInRecycleCode(err); code != "vod_not_in_recycle" {
		t.Fatalf("Delete([1,2]) code = %q, err = %v; want vod_not_in_recycle", code, err)
	}
	if n != 0 {
		t.Fatalf("Delete([1,2]) = %d, want 0", n)
	}

	// 1 仍在回收站（recycled_at 非空），拆表行清空与否均未发生——整批回滚。
	if countMain(t, db, 1) != 1 {
		t.Fatalf("rejected batch: vod 1 should still exist")
	}
	if got := loadRecycledAt(t, db, 1); got == nil {
		t.Fatalf("rejected batch: vod 1 recycled_at should stay non-nil (still in recycle bin)")
	}
	if got := countChildren(t, db, 1); got != 7 {
		t.Fatalf("rejected batch: vod 1 split-table rows = %d, want 7 (cascade must not run)", got)
	}
	if got := countCatalogLinks(t, db, 1); got != 4 {
		t.Fatalf("rejected batch: vod 1 content_tag/content_class rows = %d, want 4 (rollback leaves no residue)", got)
	}
	// 2 未回收且未被删除。
	if countMain(t, db, 2) != 1 {
		t.Fatalf("rejected batch: vod 2 should still exist")
	}
	if got := countChildren(t, db, 2); got != 7 {
		t.Fatalf("rejected batch: vod 2 split-table rows = %d, want 7 (untouched)", got)
	}
	if got := countCatalogLinks(t, db, 2); got != 4 {
		t.Fatalf("rejected batch: vod 2 content_tag/content_class rows = %d, want 4 (untouched)", got)
	}
}

// testRecycledOnlyDeleteClearsSplitTables is domains/02-vod.md G02 counter:
// DELETE [1] over the recycled row alone returns deleted=1, removes the main
// row, and clears every split-table row by vod_id — while the not-recycled vod 2
// and its children stay untouched.
func testRecycledOnlyDeleteClearsSplitTables(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	recycled := time.Now().Add(-time.Hour)
	seedVod(t, db, 1, &recycled)
	seedVod(t, db, 2, nil)
	seedSplitTables(t, db, 1)
	seedSplitTables(t, db, 2)
	seedCatalogLinks(t, db, 1)
	seedCatalogLinks(t, db, 2)

	n, err := svc.Delete(ctx, []int64{1})
	if err != nil {
		t.Fatalf("Delete([1]) err = %v, want nil", err)
	}
	if n != 1 {
		t.Fatalf("Delete([1]) = %d, want 1", n)
	}

	if countMain(t, db, 1) != 0 {
		t.Fatalf("vod 1 should be physically deleted")
	}
	if got := countChildren(t, db, 1); got != 0 {
		t.Fatalf("vod 1 split-table rows = %d, want 0 (cascade cleared)", got)
	}
	if got := countCatalogLinks(t, db, 1); got != 0 {
		t.Fatalf("vod 1 content_tag/content_class rows = %d, want 0 (association cleared)", got)
	}

	// 未回收的 2 及拆表行不受影响。
	if countMain(t, db, 2) != 1 {
		t.Fatalf("vod 2 should still exist")
	}
	if got := countChildren(t, db, 2); got != 7 {
		t.Fatalf("vod 2 split-table rows = %d, want 7 (untouched)", got)
	}
	if got := countCatalogLinks(t, db, 2); got != 4 {
		t.Fatalf("vod 2 content_tag/content_class rows = %d, want 4 (untouched)", got)
	}
}

// TestDeleteEdgeCases pins the v11 boundary semantics the cascade inherits: an
// empty id list deletes nothing, and unknown ids are ignored (WHERE id IN (...)
// selects only existing rows, so the batch is not rejected for a missing id).
func TestDeleteEdgeCases(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	recycled := time.Now().Add(-time.Hour)
	seedVod(t, db, 1, &recycled)
	seedSplitTables(t, db, 1)

	if n, err := svc.Delete(ctx, nil); err != nil || n != 0 {
		t.Fatalf("Delete(nil) = %d, %v; want 0, nil", n, err)
	}
	if n, err := svc.Delete(ctx, []int64{}); err != nil || n != 0 {
		t.Fatalf("Delete(empty) = %d, %v; want 0, nil", n, err)
	}

	// 未知 id 被忽略：只删存在的 1，未知 999 不引发拒绝。
	if n, err := svc.Delete(ctx, []int64{1, 999}); err != nil {
		t.Fatalf("Delete([1, 999]) err = %v, want nil (unknown id ignored)", err)
	} else if n != 1 {
		t.Fatalf("Delete([1, 999]) = %d, want 1", n)
	}
	if countMain(t, db, 1) != 0 {
		t.Fatalf("vod 1 should be deleted")
	}
	if got := countChildren(t, db, 1); got != 0 {
		t.Fatalf("vod 1 split-table rows = %d, want 0", got)
	}
}

// TestDeleteRollbackOnCatalogLinkFailure is the fault-injection counter for the
// Q1101PRE association cleanup: a failure part-way through the cascade (here a
// BEFORE DELETE trigger aborts the content_tag delete) must roll back the whole
// transaction, leaving no residue — the vod main row, every split-table row and
// every content_tag/content_class row stay intact.
func TestDeleteRollbackOnCatalogLinkFailure(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	recycled := time.Now().Add(-time.Hour)
	seedVod(t, db, 1, &recycled)
	seedSplitTables(t, db, 1)
	seedCatalogLinks(t, db, 1)

	// Reversible fault injection: a trigger aborts any content_tag DELETE, so
	// the cascade (which reaches content_tag only after the seven split tables)
	// fails mid-transaction and must roll back everything.
	if err := db.Exec(`CREATE TRIGGER fail_content_tag_delete
		BEFORE DELETE ON content_tag
		BEGIN SELECT RAISE(ABORT, 'injected content_tag delete failure'); END`).Error; err != nil {
		t.Fatalf("create fault trigger: %v", err)
	}

	n, err := svc.Delete(ctx, []int64{1})
	if err == nil {
		t.Fatalf("Delete([1]) err = nil, want injected failure")
	}
	if n != 0 {
		t.Fatalf("Delete([1]) = %d, want 0 (rolled back)", n)
	}

	// Nothing may be left half-deleted: the main row, all seven split tables
	// and both association tables must be intact after the rollback.
	if countMain(t, db, 1) != 1 {
		t.Fatalf("rollback: vod 1 should still exist")
	}
	if got := countChildren(t, db, 1); got != 7 {
		t.Fatalf("rollback: vod 1 split-table rows = %d, want 7 (no residue)", got)
	}
	if got := countCatalogLinks(t, db, 1); got != 4 {
		t.Fatalf("rollback: vod 1 content_tag/content_class rows = %d, want 4 (no residue)", got)
	}
}
