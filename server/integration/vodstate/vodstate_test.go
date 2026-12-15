package vodstate

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database with the minimal vod table shape
// this slice touches (id, status, audit_remark, published_at, recycled_at).
// All data is synthetic; the file lives in t.TempDir() and is removed
// automatically. The timestamp soft delete is recycled_at (v11), not GORM's
// deleted_at, so no deleted_at column exists here.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "vodstate.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := db.Exec(`
		CREATE TABLE vod (
			id INTEGER PRIMARY KEY,
			status INTEGER NOT NULL DEFAULT 0,
			audit_remark TEXT NOT NULL DEFAULT '',
			published_at DATETIME,
			recycled_at DATETIME
		)
	`).Error; err != nil {
		t.Fatalf("create table vod: %v", err)
	}
	return db
}

func newService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db := newTestDB(t)
	return New(db), db
}

// seedVod inserts one synthetic vod row with an explicit id.
func seedVod(t *testing.T, db *gorm.DB, id int64, status Status, remark string, publishedAt, recycledAt *time.Time) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO vod (id, status, audit_remark, published_at, recycled_at) VALUES (?, ?, ?, ?, ?)`,
		id, int(status), remark, publishedAt, recycledAt,
	).Error; err != nil {
		t.Fatalf("seed vod %d: %v", id, err)
	}
}

// loadVod reads one vod row by id, failing the test when the row is absent.
func loadVod(t *testing.T, db *gorm.DB, id int64) Vod {
	t.Helper()
	var v Vod
	if err := db.Where("id = ?", id).First(&v).Error; err != nil {
		t.Fatalf("load vod %d: %v", id, err)
	}
	return v
}

// countVod returns the number of vod rows with the given id.
func countVod(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&Vod{}).Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("count vod %d: %v", id, err)
	}
	return n
}

// publishState is the publish-dimension snapshot (everything except recycle).
type publishState struct {
	Status      Status
	AuditRemark string
	PublishedAt *time.Time
}

// snapshot reads the publish dimension of one row, or reports the row missing.
func snapshot(db *gorm.DB, id int64) (publishState, bool) {
	var v Vod
	if err := db.Where("id = ?", id).First(&v).Error; err != nil {
		return publishState{}, false
	}
	return publishState{Status: v.Status, AuditRemark: v.AuditRemark, PublishedAt: v.PublishedAt}, true
}

// timePtrEqual compares two optional timestamps by value (DB round-trips
// produce fresh time.Time values, so pointer identity is meaningless here).
func timePtrEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func (p publishState) equal(q publishState) bool {
	return p.Status == q.Status && p.AuditRemark == q.AuditRemark && timePtrEqual(p.PublishedAt, q.PublishedAt)
}

// TestD02 is the domain-02 entry for this slice. It groups the three v11 cross
// rules under stable sub-test names so `go test -run '^TestD02$'` selects every
// case below instead of silently matching zero tests (a bare -run that finds no
// test still exits 0, which the evidence rules reject).
func TestD02(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		t.Run("recycle_restore_preserve_publish_dimension", testRecycleRestorePreservePublishDimension)
	})
	t.Run("G02", func(t *testing.T) {
		t.Run("delete_rejects_whole_batch_when_any_row_not_recycled", testDeleteRejectsWholeBatchWhenAnyRowNotRecycled)
		t.Run("delete_recycled_rows_across_statuses", testDeleteRecycledRowsAcrossStatuses)
	})
	t.Run("G03", func(t *testing.T) {
		t.Run("publish_due_ignores_recycled_at", testPublishDueIgnoresRecycledAt)
		t.Run("scheduled_publish_survives_recycle_then_restore", testScheduledPublishSurvivesRecycleThenRestore)
	})
}

// ——— 交叉规则 1：回收/恢复只动 recycled_at，不碰发布维度 ———

func testRecycleRestorePreservePublishDimension(t *testing.T) {
	svc, db := newService(t)
	ctx := context.Background()

	future := time.Now().Add(2 * time.Hour)
	// 五个发布状态各一条，附不同 remark/时间，用于证明回收/恢复不改变它们。
	seedVod(t, db, 1, StatusPending, "", nil, nil)
	seedVod(t, db, 2, StatusApproved, "", nil, nil)
	seedVod(t, db, 3, StatusRejected, "命中驳回规则", nil, nil)
	seedVod(t, db, 4, StatusDraft, "", nil, nil)
	seedVod(t, db, 5, StatusScheduled, "", &future, nil)

	before := map[int64]publishState{}
	for _, id := range []int64{1, 2, 3, 4, 5} {
		s, _ := snapshot(db, id)
		before[id] = s
	}

	// 回收：5 条全部入回收站，发布维度原样保留。
	if n, err := svc.Recycle(ctx, []int64{1, 2, 3, 4, 5}); err != nil || n != 5 {
		t.Fatalf("Recycle(all) = %d, %v; want 5, nil", n, err)
	}
	for _, id := range []int64{1, 2, 3, 4, 5} {
		v := loadVod(t, db, id)
		if v.RecycledAt == nil {
			t.Fatalf("vod %d 回收后 recycled_at 应为非空", id)
		}
		if s, _ := snapshot(db, id); !s.equal(before[id]) {
			t.Fatalf("vod %d 回收后发布维度变化: got %+v want %+v", id, s, before[id])
		}
	}

	// 重复回收幂等：已回收行不再计数。
	if n, err := svc.Recycle(ctx, []int64{1, 2, 3, 4, 5}); err != nil || n != 0 {
		t.Fatalf("Recycle(all again) = %d, %v; want 0, nil", n, err)
	}

	// 恢复：5 条全部出回收站，发布维度仍原样。
	if n, err := svc.Restore(ctx, []int64{1, 2, 3, 4, 5}); err != nil || n != 5 {
		t.Fatalf("Restore(all) = %d, %v; want 5, nil", n, err)
	}
	for _, id := range []int64{1, 2, 3, 4, 5} {
		v := loadVod(t, db, id)
		if v.RecycledAt != nil {
			t.Fatalf("vod %d 恢复后 recycled_at 应为空", id)
		}
		if s, _ := snapshot(db, id); !s.equal(before[id]) {
			t.Fatalf("vod %d 恢复后发布维度变化: got %+v want %+v", id, s, before[id])
		}
	}

	// 重复恢复幂等。
	if n, err := svc.Restore(ctx, []int64{1, 2, 3, 4, 5}); err != nil || n != 0 {
		t.Fatalf("Restore(all again) = %d, %v; want 0, nil", n, err)
	}
}

// ——— 交叉规则 2：物理删除只看 recycled_at，与发布状态无关 ———

func testDeleteRejectsWholeBatchWhenAnyRowNotRecycled(t *testing.T) {
	svc, db := newService(t)
	ctx := context.Background()

	// 定时(4)已回收、待审(0)未回收：混在同一批里必须整批拒绝。
	recycled := time.Now().Add(-time.Hour)
	seedVod(t, db, 1, StatusScheduled, "", &recycled, &recycled) // 已回收的定时片
	seedVod(t, db, 2, StatusPending, "", nil, nil)               // 未回收的待审片
	seedVod(t, db, 3, StatusDraft, "", nil, &recycled)           // 已回收的草稿

	n, err := svc.Delete(ctx, []int64{1, 2})
	if code := NotInRecycleCode(err); code != "vod_not_in_recycle" {
		t.Fatalf("Delete([recycled, live]) code = %q, err = %v; want vod_not_in_recycle", code, err)
	}
	if n != 0 {
		t.Fatalf("Delete([recycled, live]) 返回 %d, want 0", n)
	}
	// 整批回滚：三条全部还在。
	for _, id := range []int64{1, 2, 3} {
		if countVod(t, db, id) != 1 {
			t.Fatalf("整批拒绝后 vod %d 应仍存在", id)
		}
	}
}

func testDeleteRecycledRowsAcrossStatuses(t *testing.T) {
	svc, db := newService(t)
	ctx := context.Background()

	recycled := time.Now().Add(-time.Hour)
	// 已回收的各发布状态行，均应可物理删除（删除资格与 status 无关）。
	seedVod(t, db, 1, StatusPending, "", nil, &recycled)
	seedVod(t, db, 2, StatusApproved, "", nil, &recycled)
	seedVod(t, db, 3, StatusRejected, "驳回", nil, &recycled)
	seedVod(t, db, 4, StatusDraft, "", nil, &recycled)
	seedVod(t, db, 5, StatusScheduled, "", &recycled, &recycled)

	n, err := svc.Delete(ctx, []int64{1, 2, 3, 4, 5})
	if err != nil {
		t.Fatalf("Delete(all recycled) err = %v, want nil", err)
	}
	if n != 5 {
		t.Fatalf("Delete(all recycled) = %d, want 5", n)
	}
	for _, id := range []int64{1, 2, 3, 4, 5} {
		if countVod(t, db, id) != 0 {
			t.Fatalf("已回收的 vod %d 应被物理删除", id)
		}
	}
}

// ——— 交叉规则 3：定时发布扫掠不筛 recycled_at ———

func testPublishDueIgnoresRecycledAt(t *testing.T) {
	svc, db := newService(t)
	ctx := context.Background()
	now := time.Now()
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	recycled := now.Add(-2 * time.Hour)

	// 到期的定时片（已回收）→ 仍要上架，且保留回收标记。
	seedVod(t, db, 1, StatusScheduled, "", &past, &recycled)
	// 到期的定时片（未回收）→ 正常上架。
	seedVod(t, db, 2, StatusScheduled, "", &past, nil)
	// 草稿且无 published_at → 不参与上架。
	seedVod(t, db, 3, StatusDraft, "", nil, &recycled)
	// 已审片 → 不参与上架，原样保留。
	seedVod(t, db, 4, StatusApproved, "", nil, &recycled)
	// 未到期的定时片 → 不上架。
	seedVod(t, db, 5, StatusScheduled, "", &future, nil)

	n, err := svc.PublishDue(ctx, now, 100)
	if err != nil {
		t.Fatalf("PublishDue err = %v, want nil", err)
	}
	if n != 2 {
		t.Fatalf("PublishDue = %d, want 2", n)
	}

	// 已回收的到期定时片：上架但仍在回收站。
	v1 := loadVod(t, db, 1)
	if v1.Status != StatusApproved || v1.AuditRemark != "" || v1.PublishedAt != nil {
		t.Fatalf("vod 1 上架后 = (status=%d, remark=%q, published=%v), want (1, \"\", nil)", v1.Status, v1.AuditRemark, v1.PublishedAt)
	}
	if v1.RecycledAt == nil {
		t.Fatalf("vod 1 上架后仍应在回收站（recycled_at 非空）")
	}

	// 未回收的到期定时片：上架且未回收。
	v2 := loadVod(t, db, 2)
	if v2.Status != StatusApproved || v2.AuditRemark != "" || v2.PublishedAt != nil || v2.RecycledAt != nil {
		t.Fatalf("vod 2 上架后 = %+v, want approved/空 remark/空时间/未回收", v2)
	}

	// 草稿/已审/未到期定时片均不被扫掠改变。
	if v := loadVod(t, db, 3); v.Status != StatusDraft {
		t.Fatalf("草稿 vod 3 状态 = %d, want 3（草稿不上架）", v.Status)
	}
	if v := loadVod(t, db, 4); v.Status != StatusApproved {
		t.Fatalf("已审 vod 4 状态 = %d, want 1（已审不被重扫）", v.Status)
	}
	v5 := loadVod(t, db, 5)
	if v5.Status != StatusScheduled || v5.PublishedAt == nil || !v5.PublishedAt.Equal(future) {
		t.Fatalf("未到期定时片 vod 5 = %+v, want status=4 且 published_at 不变", v5)
	}
}

// ——— 生命周期：定时→回收→到期上架→恢复 ———

func testScheduledPublishSurvivesRecycleThenRestore(t *testing.T) {
	svc, db := newService(t)
	ctx := context.Background()
	now := time.Now()
	past := now.Add(-time.Hour)

	// 一条已到期但尚未上架的定时片，先被回收。
	seedVod(t, db, 1, StatusScheduled, "", &past, nil)
	if n, err := svc.Recycle(ctx, []int64{1}); err != nil || n != 1 {
		t.Fatalf("Recycle = %d, %v; want 1, nil", n, err)
	}

	// 回收不取消定时发布：到期扫掠仍把它上架。
	if n, err := svc.PublishDue(ctx, now, 100); err != nil || n != 1 {
		t.Fatalf("PublishDue = %d, %v; want 1, nil", n, err)
	}
	v := loadVod(t, db, 1)
	if v.Status != StatusApproved || v.RecycledAt == nil {
		t.Fatalf("回收中的到期片应被上架且保持回收: %+v", v)
	}

	// 恢复后：已上架且不再回收（前台可见性 = status=1 AND recycled_at IS NULL）。
	if n, err := svc.Restore(ctx, []int64{1}); err != nil || n != 1 {
		t.Fatalf("Restore = %d, %v; want 1, nil", n, err)
	}
	v = loadVod(t, db, 1)
	if v.Status != StatusApproved || v.RecycledAt != nil || v.PublishedAt != nil {
		t.Fatalf("恢复后 = %+v, want 已审/未回收/无定时时间", v)
	}
}
