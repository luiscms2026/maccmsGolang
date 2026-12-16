package batchapply

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/batch"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database whose schema mirrors the v11 vod
// tables plus the `type` table (for set.type_id) via the entity models and the
// local categoryRow. All data is synthetic; the file lives in t.TempDir(). The
// soft delete is the physical recycled_at column, not GORM's deleted_at.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "batchapply.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
		&categoryRow{},
	); err != nil {
		t.Fatalf("automigrate tables: %v", err)
	}
	return db
}

func seedVod(t *testing.T, db *gorm.DB, id uint32, recycledAt *time.Time) {
	t.Helper()
	if err := db.Create(&entity.Vod{ID: id, Name: "片", RecycledAt: recycledAt}).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

func seedType(t *testing.T, db *gorm.DB, id uint16, mid uint8, pid uint16) {
	t.Helper()
	if err := db.Create(&categoryRow{ID: id, Mid: mid, Pid: pid}).Error; err != nil {
		t.Fatalf("seed type %d: %v", id, err)
	}
}

func seedPlayFlag(t *testing.T, db *gorm.DB, vodID uint32, sid uint8, flag string) {
	t.Helper()
	src := entity.VodPlaySource{VodID: vodID, SID: sid, Flag: flag}
	if err := db.Create(&src).Error; err != nil {
		t.Fatalf("seed play source for vod %d: %v", vodID, err)
	}
	if err := db.Create(&entity.VodPlayURL{VodID: vodID, SourceID: src.ID, SID: sid, NID: 1, Name: "第1集", URL: "http://example.com/1.m3u8"}).Error; err != nil {
		t.Fatalf("seed play url for vod %d: %v", vodID, err)
	}
}

func seedDownFlag(t *testing.T, db *gorm.DB, vodID uint32, sid uint8, flag string) {
	t.Helper()
	src := entity.VodDownSource{VodID: vodID, SID: sid, Flag: flag}
	if err := db.Create(&src).Error; err != nil {
		t.Fatalf("seed down source for vod %d: %v", vodID, err)
	}
	if err := db.Create(&entity.VodDownURL{VodID: vodID, SourceID: src.ID, SID: sid, NID: 1, Name: "第1集", URL: "http://example.com/1.mp4"}).Error; err != nil {
		t.Fatalf("seed down url for vod %d: %v", vodID, err)
	}
}

func req(t *testing.T, body string) batch.Request {
	t.Helper()
	var r batch.Request
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("unmarshal %q: %v", body, err)
	}
	return r
}

func loadVod(t *testing.T, db *gorm.DB, id uint32) entity.Vod {
	t.Helper()
	var v entity.Vod
	if err := db.Where("id = ?", id).First(&v).Error; err != nil {
		t.Fatalf("load vod %d: %v", id, err)
	}
	return v
}

func countPlaySource(t *testing.T, db *gorm.DB, vodID uint32) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&entity.VodPlaySource{}).Where("vod_id = ?", vodID).Count(&n).Error; err != nil {
		t.Fatalf("count play source for vod %d: %v", vodID, err)
	}
	return n
}

func countPlayURL(t *testing.T, db *gorm.DB, vodID uint32) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&entity.VodPlayURL{}).Where("vod_id = ?", vodID).Count(&n).Error; err != nil {
		t.Fatalf("count play url for vod %d: %v", vodID, err)
	}
	return n
}

func playFlag(t *testing.T, db *gorm.DB, vodID uint32) string {
	t.Helper()
	var s entity.VodPlaySource
	if err := db.Where("vod_id = ?", vodID).First(&s).Error; err != nil {
		t.Fatalf("load play source for vod %d: %v", vodID, err)
	}
	return s.Flag
}

// TestD02 is the domain-02 entry for this slice, grouping the V12646 (recycle),
// V12687 (restore) and V12772 (batch) acceptances under stable sub-test names.
func TestD02(t *testing.T) {
	t.Run("V12646", testRecycleIdempotent)
	t.Run("V12687", testRestoreIdempotent)
	t.Run("V12772", testBatch)
}

// testRecycleIdempotent is V12646: POST /admin/vods/recycle is a conditional
// update — recycle returns the number of rows actually flipped to the recycle
// bin, and a second recycle over the same ids returns 0 (idempotent count).
func testRecycleIdempotent(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	seedVod(t, db, 1, nil)
	seedVod(t, db, 2, recycledTs())
	seedVod(t, db, 3, nil)

	// First pass: 1 and 3 flip; 2 is already recycled and not counted.
	n, err := svc.Recycle(ctx, []int64{1, 2, 3})
	if err != nil {
		t.Fatalf("Recycle([1,2,3]) = %v, want nil", err)
	}
	if n != 2 {
		t.Fatalf("Recycle([1,2,3]) = %d, want 2", n)
	}
	if loadVod(t, db, 1).RecycledAt == nil || loadVod(t, db, 3).RecycledAt == nil {
		t.Fatalf("vod 1/3 should now be recycled")
	}

	// Second pass is a no-op.
	n, err = svc.Recycle(ctx, []int64{1, 2, 3})
	if err != nil {
		t.Fatalf("Recycle second pass = %v, want nil", err)
	}
	if n != 0 {
		t.Fatalf("Recycle second pass = %d, want 0 (idempotent)", n)
	}

	// Unknown ids are ignored (WHERE id IN (...) returns only existing rows).
	n, err = svc.Recycle(ctx, []int64{999})
	if err != nil {
		t.Fatalf("Recycle([999]) = %v, want nil", err)
	}
	if n != 0 {
		t.Fatalf("Recycle([999]) = %d, want 0", n)
	}
}

// testRestoreIdempotent is V12687: restore clears recycled_at on recycled rows
// only, returning the count actually restored, idempotently.
func testRestoreIdempotent(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	ctx := context.Background()

	seedVod(t, db, 1, recycledTs())
	seedVod(t, db, 2, nil)
	seedVod(t, db, 3, recycledTs())

	n, err := svc.Restore(ctx, []int64{1, 2, 3})
	if err != nil {
		t.Fatalf("Restore([1,2,3]) = %v, want nil", err)
	}
	if n != 2 {
		t.Fatalf("Restore([1,2,3]) = %d, want 2", n)
	}
	if loadVod(t, db, 1).RecycledAt != nil || loadVod(t, db, 3).RecycledAt != nil {
		t.Fatalf("vod 1/3 should be restored (recycled_at IS NULL)")
	}
	if loadVod(t, db, 2).RecycledAt != nil {
		t.Fatalf("vod 2 should remain not recycled")
	}

	n, err = svc.Restore(ctx, []int64{1, 2, 3})
	if err != nil {
		t.Fatalf("Restore second pass = %v, want nil", err)
	}
	if n != 0 {
		t.Fatalf("Restore second pass = %d, want 0 (idempotent)", n)
	}
}

// testBatch is V12772: POST /admin/vods/batch — recycle+set is rejected with
// vod_batch_op_conflict before any row is touched (positive); and a delete
// batch that mixes in a non-recycled row is rejected wholesale with
// vod_not_in_recycle, deleting nothing (counter/negative).
func testBatch(t *testing.T) {
	t.Run("recycle_plus_set_conflict", func(t *testing.T) {
		db := newTestDB(t)
		svc := New(db)
		seedVod(t, db, 1, nil)

		_, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "recycle": true, "set": {"level": 1}}`))
		if got := Code(err); got != "vod_batch_op_conflict" {
			t.Fatalf("Apply(recycle+set) code = %q, want vod_batch_op_conflict (err=%v)", got, err)
		}
		// Nothing was touched: vod 1 is still not recycled.
		if loadVod(t, db, 1).RecycledAt != nil {
			t.Fatalf("recycle+set must not recycle any row")
		}
	})

	t.Run("delete_mixed_not_recycled_rejected_wholesale", func(t *testing.T) {
		db := newTestDB(t)
		svc := New(db)
		seedVod(t, db, 1, recycledTs())
		seedVod(t, db, 2, nil)
		seedPlayFlag(t, db, 1, 1, "m3u8")
		seedPlayFlag(t, db, 2, 1, "m3u8")

		r, err := svc.Apply(context.Background(), req(t, `{"ids": [1, 2], "delete": true}`))
		if got := Code(err); got != "vod_not_in_recycle" {
			t.Fatalf("Apply(delete [1,2]) code = %q, want vod_not_in_recycle (err=%v)", got, err)
		}
		if r.Updated != 0 {
			t.Fatalf("Apply(delete [1,2]) updated = %d, want 0", r.Updated)
		}
		// vod 1 is still in the recycle bin with its split-table rows; vod 2 is
		// untouched.
		if loadVod(t, db, 1).RecycledAt == nil {
			t.Fatalf("rejected batch: vod 1 must stay in the recycle bin")
		}
		if countPlaySource(t, db, 1) != 1 || countPlayURL(t, db, 1) != 1 {
			t.Fatalf("rejected batch: vod 1 split-table rows must survive")
		}
		if loadVod(t, db, 2).RecycledAt != nil {
			t.Fatalf("rejected batch: vod 2 must stay untouched")
		}
	})

	t.Run("delete_recycled_only_clears_split_tables", func(t *testing.T) {
		db := newTestDB(t)
		svc := New(db)
		seedVod(t, db, 1, recycledTs())
		seedPlayFlag(t, db, 1, 1, "m3u8")

		r, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "delete": true}`))
		if err != nil {
			t.Fatalf("Apply(delete [1]) = %v, want nil", err)
		}
		if r.Updated != 1 {
			t.Fatalf("Apply(delete [1]) updated = %d, want 1", r.Updated)
		}
		if countPlaySource(t, db, 1) != 0 || countPlayURL(t, db, 1) != 0 {
			t.Fatalf("vod 1 split-table rows must be cleared by the cascade")
		}
	})
}

func TestApplyRecycleReturnsUpdatedCount(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	seedVod(t, db, 1, nil)
	seedVod(t, db, 2, recycledTs())

	r, err := svc.Apply(context.Background(), req(t, `{"ids": [1, 2], "recycle": true}`))
	if err != nil {
		t.Fatalf("Apply(recycle) = %v, want nil", err)
	}
	if r.Matched != 2 || r.Updated != 1 || r.Skipped != 1 {
		t.Fatalf("Apply(recycle) = %+v, want matched=2 updated=1 skipped=1", r)
	}
}

func TestApplyRestoreReturnsUpdatedCount(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	seedVod(t, db, 1, recycledTs())
	seedVod(t, db, 2, nil)

	r, err := svc.Apply(context.Background(), req(t, `{"ids": [1, 2], "restore": true}`))
	if err != nil {
		t.Fatalf("Apply(restore) = %v, want nil", err)
	}
	if r.Updated != 1 {
		t.Fatalf("Apply(restore) updated = %d, want 1", r.Updated)
	}
}

func TestApplyFilterModeBlocked(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)

	_, err := svc.Apply(context.Background(), req(t, `{"filter": {"type_id": 1}, "recycle": true}`))
	if got := Code(err); got != CodeFilterAsync {
		t.Fatalf("Apply(filter) code = %q, want %q", got, CodeFilterAsync)
	}
}

func TestApplyReplaceBlocked(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)

	_, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "replace": {"field": "name", "search": "a", "replace": "b"}}`))
	if got := Code(err); got != CodeReplaceOp {
		t.Fatalf("Apply(replace) code = %q, want %q", got, CodeReplaceOp)
	}
}

func TestApplyRemovePlayFlag(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	seedVod(t, db, 1, nil)
	seedPlayFlag(t, db, 1, 1, "m3u8")
	seedPlayFlag(t, db, 1, 2, "mp4")

	r, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "remove_play_flag": "m3u8"}`))
	if err != nil {
		t.Fatalf("Apply(remove_play_flag) = %v, want nil", err)
	}
	if r.Updated != 1 {
		t.Fatalf("Apply(remove_play_flag) updated = %d, want 1", r.Updated)
	}
	if countPlaySource(t, db, 1) != 1 {
		t.Fatalf("one play source should remain after removing m3u8")
	}
	if countPlayURL(t, db, 1) != 1 {
		t.Fatalf("one play url should remain (the m3u8 url deleted with its source)")
	}
}

func TestApplyRemovePlayFlagMissingIsSkipped(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	seedVod(t, db, 1, nil)
	seedPlayFlag(t, db, 1, 1, "m3u8")

	r, err := svc.Apply(context.Background(), req(t, `{"ids": [1, 2], "remove_play_flag": "nope"}`))
	if err != nil {
		t.Fatalf("Apply(remove_play_flag missing) = %v, want nil", err)
	}
	if r.Updated != 0 {
		t.Fatalf("Apply(remove_play_flag missing) updated = %d, want 0", r.Updated)
	}
	if r.Skipped != 2 {
		t.Fatalf("Apply(remove_play_flag missing) skipped = %d, want 2", r.Skipped)
	}
}

func TestApplyRenamePlayFlag(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	seedVod(t, db, 1, nil)
	seedPlayFlag(t, db, 1, 1, "a")

	r, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "rename_play_flag": {"from": "a", "to": "b"}}`))
	if err != nil {
		t.Fatalf("Apply(rename_play_flag) = %v, want nil", err)
	}
	if r.Updated != 1 {
		t.Fatalf("Apply(rename_play_flag) updated = %d, want 1", r.Updated)
	}
	if got := playFlag(t, db, 1); got != "b" {
		t.Fatalf("play flag = %q, want %q", got, "b")
	}
}

func TestApplyRenamePlayFlagTargetExistsSkips(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	seedVod(t, db, 1, nil)
	seedPlayFlag(t, db, 1, 1, "a")
	seedPlayFlag(t, db, 1, 2, "b")

	r, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "rename_play_flag": {"from": "a", "to": "b"}}`))
	if err != nil {
		t.Fatalf("Apply(rename target exists) = %v, want nil", err)
	}
	if r.Updated != 0 {
		t.Fatalf("Apply(rename target exists) updated = %d, want 0 (skipped)", r.Updated)
	}
}

func TestApplySetColumns(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	seedVod(t, db, 1, nil)

	r, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"level": 5, "is_locked": 1}}`))
	if err != nil {
		t.Fatalf("Apply(set) = %v, want nil", err)
	}
	if r.Updated != 1 {
		t.Fatalf("Apply(set) updated = %d, want 1", r.Updated)
	}
	v := loadVod(t, db, 1)
	if v.Level != 5 || v.IsLocked != 1 {
		t.Fatalf("set columns: level=%d is_locked=%d, want 5/1", v.Level, v.IsLocked)
	}
}

func TestApplySetStatusMachine(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	seedVod(t, db, 1, nil)

	// reject without remark → vod_reject_remark_required, no row change.
	_, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"status": 2}}`))
	if got := Code(err); got != "vod_reject_remark_required" {
		t.Fatalf("Apply(set status=2 no remark) code = %q, want vod_reject_remark_required", got)
	}

	// reject with remark → status=2, audit_remark set, published_at cleared.
	r, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"status": 2, "audit_remark": "含违规内容"}}`))
	if err != nil {
		t.Fatalf("Apply(set status=2 remark) = %v, want nil", err)
	}
	if r.Updated != 1 {
		t.Fatalf("Apply(set status=2) updated = %d, want 1", r.Updated)
	}
	v := loadVod(t, db, 1)
	if v.Status != 2 || v.AuditRemark != "含违规内容" || v.PublishedAt != nil {
		t.Fatalf("set status=2: status=%d remark=%q published=%v", v.Status, v.AuditRemark, v.PublishedAt)
	}

	// scheduled without published_at → vod_publish_time_required.
	_, err = svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"status": 4}}`))
	if got := Code(err); got != "vod_publish_time_required" {
		t.Fatalf("Apply(set status=4 no time) code = %q, want vod_publish_time_required", got)
	}
}

func TestApplySetTypeID(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	seedVod(t, db, 1, nil)
	seedType(t, db, 10, 1, 3)

	r, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"type_id": 10}}`))
	if err != nil {
		t.Fatalf("Apply(set type_id) = %v, want nil", err)
	}
	if r.Updated != 1 {
		t.Fatalf("Apply(set type_id) updated = %d, want 1", r.Updated)
	}
	v := loadVod(t, db, 1)
	if v.TypeID != 10 || v.TypeID1 != 3 {
		t.Fatalf("set type_id: type_id=%d type_id_1=%d, want 10/3", v.TypeID, v.TypeID1)
	}

	// invalid type (mid != 1) → vod_type_invalid.
	seedType(t, db, 11, 2, 0)
	_, err = svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"type_id": 11}}`))
	if got := Code(err); got != CodeVodTypeInvalid {
		t.Fatalf("Apply(set type_id mid!=1) code = %q, want vod_type_invalid", got)
	}

	// missing type → vod_type_invalid.
	_, err = svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"type_id": 99}}`))
	if got := Code(err); got != CodeVodTypeInvalid {
		t.Fatalf("Apply(set type_id missing) code = %q, want vod_type_invalid", got)
	}
}

func TestApplySetHitsRandomFullRange(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	seedVod(t, db, 1, nil)

	// The full uint32 range (min=0, max=4294967295) must not overflow the
	// span arithmetic and must land within [min,max].
	r, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"hits_random": {"min": 0, "max": 4294967295}}}`))
	if err != nil {
		t.Fatalf("Apply(set hits_random full range) = %v, want nil", err)
	}
	if r.Updated != 1 {
		t.Fatalf("Apply(set hits_random) updated = %d, want 1", r.Updated)
	}
	if h := loadVod(t, db, 1).Hits; h < 0 || h > 4294967295 {
		t.Fatalf("hits = %d out of range", h)
	}
}

func TestApplySetTagsBlocked(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)

	_, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"tags": ["科幻"]}}`))
	if got := Code(err); got != CodeSetTags {
		t.Fatalf("Apply(set tags) code = %q, want %q", got, CodeSetTags)
	}
}

func TestApplySetValidation(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)

	// audit_remark without status → validation_failed.
	_, err := svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"audit_remark": "x"}}`))
	if got := Code(err); got != "validation_failed" {
		t.Fatalf("Apply(set remark without status) code = %q, want validation_failed", got)
	}

	// unknown set key → validation_failed.
	_, err = svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"bogus": 1}}`))
	if got := Code(err); got != "validation_failed" {
		t.Fatalf("Apply(set unknown key) code = %q, want validation_failed", got)
	}

	// level out of range → validation_failed.
	_, err = svc.Apply(context.Background(), req(t, `{"ids": [1], "set": {"level": 10}}`))
	if got := Code(err); got != "validation_failed" {
		t.Fatalf("Apply(set level=10) code = %q, want validation_failed", got)
	}
}

func TestCode(t *testing.T) {
	if got := Code(nil); got != "" {
		t.Fatalf("Code(nil) = %q, want empty", got)
	}
	if got := Code(&codeError{code: "x"}); got != "x" {
		t.Fatalf("Code(codeError) = %q, want x", got)
	}
	if got := Code(errValidation()); got != CodeValidationFailed {
		t.Fatalf("Code(errValidation()) = %q, want %q", got, CodeValidationFailed)
	}
}

func recycledTs() *time.Time {
	t := time.Now().Add(-time.Hour)
	return &t
}
