// Package t09 is the wave-6 cross-package validation slice for the read-only
// module server/integration/vodstate (02 发布及回收状态交叉测试). It lives in
// its own package, so it can only reach vodstate's exported API — proving the
// surface is complete enough to be consumed from outside, and that the three
// cross rules are genuine delegations to the packages they claim to build on:
//
//   - the re-exported Status is the publish.Status machine (service/vod/publish);
//   - NotInRecycleCode / Delete delegate the eligibility gate to
//     service/vod/recycle;
//   - PublishDue consumes the states publish.Normalize/ApplyAudit derive.
//
// It does not re-run vodstate's own in-package tests; it re-checks the same
// cross rules through the public API composed with the real publish/recycle
// packages. Persistence is GORM over SQLite (glebarez/sqlite, existing
// dependency) with the minimal vod shape; all data is synthetic.
package t09

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/vodstate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/recycle"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database with the minimal vod table shape
// vodstate touches (id, status, audit_remark, published_at, recycled_at). The
// file lives in t.TempDir() and is removed automatically.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t09.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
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

func newService(t *testing.T) (*vodstate.Service, *gorm.DB) {
	t.Helper()
	db := newTestDB(t)
	return vodstate.New(db), db
}

// insertVod seeds one synthetic row with an explicit id. Raw SQL is used on
// purpose: GORM would treat the integer primaryKey as auto-increment and drop
// the supplied id.
func insertVod(t *testing.T, db *gorm.DB, id int64, status vodstate.Status, remark string, publishedAt, recycledAt *time.Time) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO vod (id, status, audit_remark, published_at, recycled_at) VALUES (?, ?, ?, ?, ?)`,
		id, int(status), remark, publishedAt, recycledAt,
	).Error; err != nil {
		t.Fatalf("insert vod %d: %v", id, err)
	}
}

// loadVod reads one row back through the exported vodstate.Vod model, so the
// cross-package GORM mapping (column tags + TableName) is exercised on read.
func loadVod(t *testing.T, db *gorm.DB, id int64) vodstate.Vod {
	t.Helper()
	var v vodstate.Vod
	if err := db.Where("id = ?", id).First(&v).Error; err != nil {
		t.Fatalf("load vod %d: %v", id, err)
	}
	return v
}

func countVod(t *testing.T, db *gorm.DB, id int64) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&vodstate.Vod{}).Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("count vod %d: %v", id, err)
	}
	return n
}

// TestD02 is the domain-02 cross-package entry, mirroring the other wave6
// verification packages so `go test -run '^TestD02$'` selects every case below
// instead of silently matching zero tests.
func TestD02(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		t.Run("status_reexport_composes_with_publish", testStatusReexportComposesWithPublish)
		t.Run("publish_due_consumes_normalize_derived_statuses", testPublishDueConsumesNormalizeDerivedStatuses)
		t.Run("audit_reject_remark_survives_recycle_restore", testAuditRejectRemarkSurvivesRecycleRestore)
	})
	t.Run("G02", func(t *testing.T) {
		t.Run("not_in_recycle_code_delegates_to_recycle", testNotInRecycleCodeDelegatesToRecycle)
		t.Run("delete_matches_recycle_eligibility", testDeleteMatchesRecycleEligibility)
	})
}

// TestStatusReexportComposesWithPublish pins the exported type boundary:
// vodstate.Status is publish.Status by alias, so the five constants, String()
// and Valid() must agree across the two packages.
func testStatusReexportComposesWithPublish(t *testing.T) {
	cases := []struct {
		got  vodstate.Status
		want publish.Status
		name string
	}{
		{vodstate.StatusPending, publish.StatusPending, "pending"},
		{vodstate.StatusApproved, publish.StatusApproved, "approved"},
		{vodstate.StatusRejected, publish.StatusRejected, "rejected"},
		{vodstate.StatusDraft, publish.StatusDraft, "draft"},
		{vodstate.StatusScheduled, publish.StatusScheduled, "scheduled"},
	}
	for _, c := range cases {
		if int(c.got) != int(c.want) {
			t.Errorf("vodstate status %s = %d, publish = %d", c.name, int(c.got), int(c.want))
		}
		if c.got.String() != c.name {
			t.Errorf("vodstate.Status(%s).String() = %q", c.name, c.got.String())
		}
		if !c.got.Valid() {
			t.Errorf("vodstate.Status(%s).Valid() = false, want true", c.name)
		}
	}
	if (vodstate.Status(99)).Valid() {
		t.Error("vodstate.Status(99).Valid() = true, want false")
	}
	if got := (vodstate.Status(99)).String(); got != "invalid" {
		t.Errorf("vodstate.Status(99).String() = %q, want invalid", got)
	}
}

// TestNotInRecycleCodeDelegatesToRecycle pins the error-code boundary:
// vodstate.NotInRecycleCode must be a thin wrapper over recycle's code, not a
// reimplementation, for the structured error and for every non-eligibility
// error.
func testNotInRecycleCodeDelegatesToRecycle(t *testing.T) {
	ne := &recycle.NotInRecycleError{}
	if got := recycle.NotInRecycleCode(ne); got != recycle.CodeNotInRecycle {
		t.Fatalf("recycle.NotInRecycleCode(NotInRecycleError) = %q, want %q", got, recycle.CodeNotInRecycle)
	}
	if got := vodstate.NotInRecycleCode(ne); got != recycle.CodeNotInRecycle {
		t.Fatalf("vodstate.NotInRecycleCode(NotInRecycleError) = %q, want %q", got, recycle.CodeNotInRecycle)
	}
	for _, err := range []error{nil, context.Canceled} {
		if got := vodstate.NotInRecycleCode(err); got != "" {
			t.Fatalf("vodstate.NotInRecycleCode(%v) = %q, want empty", err, got)
		}
	}
}

// TestDeleteMatchesRecycleEligibility checks the delete cross rule against the
// recycle package itself: for each batch it independently computes the
// expected outcome with recycle.AssertDeleteEligible/NotInRecycleCode and then
// asserts vodstate.Delete and vodstate.NotInRecycleCode agree with it — i.e.
// vodstate delegates the eligibility gate, it does not re-implement it.
func testDeleteMatchesRecycleEligibility(t *testing.T) {
	recycled := func() *time.Time { r := time.Now().Add(-time.Hour); return &r }

	predict := func(t *testing.T, db *gorm.DB, ids []int64) string {
		t.Helper()
		var rows []vodstate.Vod
		if err := db.Where("id IN ?", ids).Order("id").Find(&rows).Error; err != nil {
			t.Fatalf("select rows: %v", err)
		}
		rr := make([]recycle.Row, len(rows))
		for i, r := range rows {
			rr[i] = recycle.Row{ID: r.ID, RecycledAt: r.RecycledAt}
		}
		return recycle.NotInRecycleCode(recycle.AssertDeleteEligible(rr))
	}

	t.Run("mixed_batch_rejected", func(t *testing.T) {
		svc, db := newService(t)
		ctx := context.Background()
		insertVod(t, db, 1, vodstate.StatusScheduled, "", recycled(), nil) // live
		insertVod(t, db, 2, vodstate.StatusDraft, "", nil, recycled())     // recycled

		ids := []int64{1, 2}
		wantCode := predict(t, db, ids)
		if wantCode == "" {
			t.Fatal("predicted mixed batch eligible, want vod_not_in_recycle")
		}

		n, err := svc.Delete(ctx, ids)
		if got := vodstate.NotInRecycleCode(err); got != wantCode {
			t.Fatalf("vodstate.Delete code = %q, recycle predicted %q", got, wantCode)
		}
		if n != 0 {
			t.Fatalf("vodstate.Delete = %d, want 0", n)
		}
		for _, id := range ids {
			if countVod(t, db, id) != 1 {
				t.Fatalf("vod %d should survive the rejected batch", id)
			}
		}
	})

	t.Run("all_recycled_deleted", func(t *testing.T) {
		svc, db := newService(t)
		ctx := context.Background()
		insertVod(t, db, 3, vodstate.StatusPending, "", nil, recycled())
		insertVod(t, db, 4, vodstate.StatusApproved, "", nil, recycled())

		ids := []int64{3, 4}
		if wantCode := predict(t, db, ids); wantCode != "" {
			t.Fatalf("predicted all-recycled batch code %q, want empty", wantCode)
		}

		n, err := svc.Delete(ctx, ids)
		if err != nil {
			t.Fatalf("vodstate.Delete(all recycled) = %v, want nil", err)
		}
		if n != len(ids) {
			t.Fatalf("vodstate.Delete(all recycled) = %d, want %d", n, len(ids))
		}
		for _, id := range ids {
			if countVod(t, db, id) != 0 {
				t.Fatalf("vod %d should be physically deleted", id)
			}
		}
	})
}

// TestPublishDueConsumesNormalizeDerivedStatuses composes the publish status
// machine with vodstate.PublishDue: states derived by publish.Normalize are
// what the scheduled-publish sweep must consume, and the sweep must not filter
// on recycled_at (cross rule 3 — a recycled scheduled row is still published).
func testPublishDueConsumesNormalizeDerivedStatuses(t *testing.T) {
	svc, db := newService(t)
	ctx := context.Background()
	now := time.Now()
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	recycled := now.Add(-2 * time.Hour)

	// Row 1: scheduled with elapsed time AND already recycled — due, and the
	// recycle flag must survive promotion.
	insertVod(t, db, 1, vodstate.StatusScheduled, "旧备注", &past, &recycled)

	// Row 2: publish.Normalize promotes pending + future time to scheduled;
	// the sweep must not promote it before its time.
	st2, pa2 := publish.Normalize(publish.StatusPending, &future, now)
	if st2 != publish.StatusScheduled || pa2 == nil || !pa2.After(now) {
		t.Fatalf("Normalize(pending, future) = (%v, %v), want scheduled with future time", st2, pa2)
	}
	insertVod(t, db, 2, st2, "", pa2, nil)

	// Row 3: publish.Normalize degrades scheduled + nil time to draft; the
	// sweep must not promote it (published_at IS NULL).
	st3, pa3 := publish.Normalize(publish.StatusScheduled, nil, now)
	if st3 != publish.StatusDraft || pa3 != nil {
		t.Fatalf("Normalize(scheduled, nil) = (%v, %v), want draft with nil time", st3, pa3)
	}
	insertVod(t, db, 3, st3, "", pa3, nil)

	n, err := svc.PublishDue(ctx, now, 100)
	if err != nil {
		t.Fatalf("PublishDue = %v, want nil", err)
	}
	if n != 1 {
		t.Fatalf("PublishDue = %d, want 1", n)
	}

	v1 := loadVod(t, db, 1)
	if v1.Status != publish.StatusApproved || v1.AuditRemark != "" || v1.PublishedAt != nil {
		t.Fatalf("row 1 after sweep = %+v, want approved/empty remark/nil published_at", v1)
	}
	if v1.RecycledAt == nil {
		t.Fatal("row 1 after sweep must remain in the recycle bin (recycled_at non-nil)")
	}
	if v2 := loadVod(t, db, 2); v2.Status != publish.StatusScheduled || v2.PublishedAt == nil {
		t.Fatalf("row 2 (future) after sweep = %+v, want still scheduled", v2)
	}
	if v3 := loadVod(t, db, 3); v3.Status != publish.StatusDraft {
		t.Fatalf("row 3 (draft) after sweep = %+v, want still draft", v3)
	}
}

// TestAuditRejectRemarkSurvivesRecycleRestore composes publish.ApplyAudit with
// vodstate.Recycle/Restore: a rejected status and its audit_remark are part of
// the publish dimension, so recycling and restoring must leave them untouched
// (cross rule 1).
func testAuditRejectRemarkSurvivesRecycleRestore(t *testing.T) {
	svc, db := newService(t)
	ctx := context.Background()

	rules := []publish.Rule{{
		ID:      1,
		Type:    publish.RuleTitleKeyword,
		Pattern: "违禁",
		Action:  publish.ActionReject,
	}}
	res := publish.ApplyAudit(publish.StatusPending, "", true, rules, "违禁内容测试片", "", "https://example.test/a.jpg", "")
	if res.Status != publish.StatusRejected || res.Remark == "" {
		t.Fatalf("ApplyAudit = (%v, %q), want rejected with non-empty remark", res.Status, res.Remark)
	}

	insertVod(t, db, 1, res.Status, res.Remark, nil, nil)

	if n, err := svc.Recycle(ctx, []int64{1}); err != nil || n != 1 {
		t.Fatalf("Recycle = %d, %v; want 1, nil", n, err)
	}
	v := loadVod(t, db, 1)
	if v.Status != publish.StatusRejected || v.AuditRemark != res.Remark || v.RecycledAt == nil {
		t.Fatalf("after recycle = %+v, want rejected/%q/recycled", v, res.Remark)
	}

	if n, err := svc.Restore(ctx, []int64{1}); err != nil || n != 1 {
		t.Fatalf("Restore = %d, %v; want 1, nil", n, err)
	}
	v = loadVod(t, db, 1)
	if v.Status != publish.StatusRejected || v.AuditRemark != res.Remark || v.RecycledAt != nil {
		t.Fatalf("after restore = %+v, want rejected/%q/not recycled", v, res.Remark)
	}
}
