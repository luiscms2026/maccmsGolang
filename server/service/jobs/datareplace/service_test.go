package datareplace

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/task"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newService opens a temp-file SQLite database, migrates the datareplace task
// tables, creates synthetic whitelist/player/arbitrary target tables and returns
// a Service with a recording no-op enqueuer. All data is synthetic; the file
// lives in t.TempDir(). `_txlock=immediate` + busy_timeout make the chunk
// transactions serialize the way MySQL row locks would, so the phase-1/phase-2
// recheck is exercised for real.
func newService(t *testing.T) *Service {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "datareplace.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&DataReplaceTask{}, &DataReplaceTaskRow{}); err != nil {
		t.Fatalf("migrate datareplace tables: %v", err)
	}
	// Synthetic target tables: vod (whitelisted generic), the two player source
	// tables, notes (nullable text, for the super-admin path and the NULL vs
	// empty-string recheck), and metrics (non-text + text columns, for target
	// validation).
	for _, ddl := range []string{
		"CREATE TABLE vod (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')",
		"CREATE TABLE vod_play_source (id INTEGER PRIMARY KEY, flag TEXT NOT NULL DEFAULT '', server TEXT NOT NULL DEFAULT '')",
		"CREATE TABLE vod_down_source (id INTEGER PRIMARY KEY, flag TEXT NOT NULL DEFAULT '', server TEXT NOT NULL DEFAULT '')",
		"CREATE TABLE notes (id INTEGER PRIMARY KEY, note TEXT)",
		"CREATE TABLE metrics (id INTEGER PRIMARY KEY, counter INTEGER NOT NULL DEFAULT 0, label TEXT NOT NULL DEFAULT '')",
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create synthetic table: %v", err)
		}
	}
	return New(db, func(_ context.Context, _ uint64) error { return nil })
}

func seedVod(t *testing.T, s *Service, rows map[uint64]string) {
	t.Helper()
	for id, name := range rows {
		if err := s.db.Exec("INSERT INTO vod (id, name) VALUES (?, ?)", id, name).Error; err != nil {
			t.Fatalf("seed vod %d: %v", id, err)
		}
	}
}

func vodName(t *testing.T, s *Service, id uint64) string {
	t.Helper()
	var name string
	if err := s.db.Raw("SELECT name FROM vod WHERE id = ?", id).Scan(&name).Error; err != nil {
		t.Fatalf("read vod %d: %v", id, err)
	}
	return name
}

func taskCount(t *testing.T, s *Service) int64 {
	t.Helper()
	var n int64
	if err := s.db.Model(&DataReplaceTask{}).Count(&n).Error; err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	return n
}

// testG05FingerprintStaleAndAccurateReplace is the D16 G05 acceptance:
// 预览得指纹 → 他事务改字段 → 旧指纹提交 409 且不建行 → 新指纹提交 done 且
// replaced 数准确。
func testG05FingerprintStaleAndAccurateReplace(t *testing.T) {
	s := newService(t)
	ctx := context.Background()

	seedVod(t, s, map[uint64]string{1: "alpha-beta-1", 2: "beta-2", 3: "gamma"})

	// 预览得指纹
	preview, err := s.PreviewGeneric(ctx, "vod", "name", "contains", "beta", Filter{}, false)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview.MatchedCount != 2 {
		t.Fatalf("preview matched = %d, want 2", preview.MatchedCount)
	}
	f1 := preview.Fingerprint

	// 他事务改字段
	if err := s.db.WithContext(ctx).Exec("UPDATE vod SET name = ? WHERE id = ?", "rewritten-2", 2).Error; err != nil {
		t.Fatalf("external update: %v", err)
	}

	// 旧指纹提交 → 409 且不建行
	_, err = s.SubmitGeneric(ctx, "vod", "name", "contains", "beta", "stable", f1, nil, Filter{}, false)
	if !errors.Is(err, ErrFingerprintStale) {
		t.Fatalf("stale submit = %v, want ErrFingerprintStale", err)
	}
	if Code(err) != CodeFingerprintStale || HTTPStatus(err) != 409 {
		t.Fatalf("stale submit code=%q status=%d, want data_replace_fingerprint_stale/409", Code(err), HTTPStatus(err))
	}
	if n := taskCount(t, s); n != 0 {
		t.Fatalf("stale submit created %d task rows, want 0", n)
	}

	// 新指纹提交 → 建行 queued
	preview2, err := s.PreviewGeneric(ctx, "vod", "name", "contains", "beta", Filter{}, false)
	if err != nil {
		t.Fatalf("preview2: %v", err)
	}
	if preview2.MatchedCount != 1 {
		t.Fatalf("preview2 matched = %d, want 1", preview2.MatchedCount)
	}
	view, err := s.SubmitGeneric(ctx, "vod", "name", "contains", "beta", "stable", preview2.Fingerprint, nil, Filter{}, false)
	if err != nil {
		t.Fatalf("fresh submit: %v", err)
	}
	if view.Status != "queued" {
		t.Fatalf("fresh submit status = %s, want queued", view.Status)
	}
	if n := taskCount(t, s); n != 1 {
		t.Fatalf("fresh submit created %d task rows, want 1", n)
	}

	// 执行
	outcome, _, err := s.Claim(ctx, view.ID)
	if err != nil || outcome != task.ClaimedFresh {
		t.Fatalf("claim = %v, %v; want ClaimedFresh", outcome, err)
	}
	result, err := s.Execute(ctx, view.ID)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if result.Matched != 1 || result.Replaced != 1 || result.Skipped != 0 {
		t.Fatalf("execute result = %+v, want matched=1 replaced=1 skipped=0", result)
	}
	if err := s.MarkDone(ctx, view.ID, result); err != nil {
		t.Fatalf("markDone: %v", err)
	}

	// done 且 replaced 数准确
	detail, err := s.Detail(ctx, view.ID)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if detail.Status != "done" {
		t.Fatalf("detail status = %s, want done", detail.Status)
	}
	if detail.ReplacedCount == nil || *detail.ReplacedCount != 1 {
		t.Fatalf("detail replaced = %v, want 1", detail.ReplacedCount)
	}

	// 数据实际落地准确
	if got := vodName(t, s, 1); got != "alpha-stable-1" {
		t.Fatalf("row 1 = %q, want alpha-stable-1", got)
	}
	if got := vodName(t, s, 2); got != "rewritten-2" {
		t.Fatalf("row 2 = %q, want rewritten-2 (no longer matched)", got)
	}
	if got := vodName(t, s, 3); got != "gamma" {
		t.Fatalf("row 3 = %q, want gamma (never matched)", got)
	}
}

// testExecuteSkipsChangedRow reproduces the "phase 1 read → phase 2 recheck"
// race deterministically: a row changed between the unlocked scan and the FOR
// UPDATE recheck is skipped (not overwritten) and snapshotted with old/current.
func testExecuteSkipsChangedRow(t *testing.T) {
	s := newService(t)
	ctx := context.Background()

	seedVod(t, s, map[uint64]string{1: "one", 2: "two", 3: "three"})
	preview, err := s.PreviewGeneric(ctx, "vod", "name", "exact", "two", Filter{}, false)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	view, err := s.SubmitGeneric(ctx, "vod", "name", "exact", "two", "TWO", preview.Fingerprint, nil, Filter{}, false)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if outcome, _, err := s.Claim(ctx, view.ID); err != nil || outcome != task.ClaimedFresh {
		t.Fatalf("claim = %v, %v", outcome, err)
	}

	s.afterScanHook = func(chunkIndex int) {
		_ = s.db.Exec("UPDATE vod SET name = ? WHERE id = ?", "TWO-changed", 2).Error
	}
	result, err := s.Execute(ctx, view.ID)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if result.Matched != 1 || result.Replaced != 0 || result.Skipped != 1 {
		t.Fatalf("execute result = %+v, want matched=1 replaced=0 skipped=1", result)
	}
	if got := vodName(t, s, 2); got != "TWO-changed" {
		t.Fatalf("row 2 = %q, want TWO-changed (skipped, never overwritten)", got)
	}

	var rows []DataReplaceTaskRow
	if err := s.db.Where("task_id = ?", view.ID).Find(&rows).Error; err != nil {
		t.Fatalf("read snapshots: %v", err)
	}
	if len(rows) != 1 || rows[0].Status != RowSkipped || rows[0].OldValue != "two" ||
		rows[0].CurrentValue == nil || *rows[0].CurrentValue != "TWO-changed" {
		t.Fatalf("snapshot = %+v, want one skipped row old=two current=TWO-changed", rows)
	}
}

// testExecuteSkipsNullVsEmpty pins the v11 返工项 3 rule: NULL and the empty
// string must be distinguished in the recheck, so a row that changed
// empty-string→NULL between phase 1 and phase 2 is skipped, not overwritten
// with the replace value.
func testExecuteSkipsNullVsEmpty(t *testing.T) {
	s := newService(t)
	ctx := context.Background()

	if err := s.db.Exec("INSERT INTO notes (id, note) VALUES (1, ''), (2, 'keep')").Error; err != nil {
		t.Fatalf("seed notes: %v", err)
	}
	preview, err := s.PreviewGeneric(ctx, "notes", "note", "exact", "", Filter{}, true)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview.MatchedCount != 1 {
		t.Fatalf("preview matched = %d, want 1", preview.MatchedCount)
	}
	view, err := s.SubmitGeneric(ctx, "notes", "note", "exact", "", "filled", preview.Fingerprint, nil, Filter{}, true)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, _, err := s.Claim(ctx, view.ID); err != nil {
		t.Fatalf("claim: %v", err)
	}

	s.afterScanHook = func(chunkIndex int) {
		_ = s.db.Exec("UPDATE notes SET note = NULL WHERE id = 1").Error
	}
	result, err := s.Execute(ctx, view.ID)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if result.Replaced != 0 || result.Skipped != 1 {
		t.Fatalf("execute result = %+v, want replaced=0 skipped=1", result)
	}

	var note sql.NullString
	if err := s.db.Raw("SELECT note FROM notes WHERE id = 1").Scan(&note).Error; err != nil {
		t.Fatalf("read note: %v", err)
	}
	if note.Valid {
		t.Fatalf("row 1 note = %q (valid), want still NULL (skipped, not overwritten)", note.String)
	}
}

// testSubmitPlayer covers the batch-player path: invalid field/target rejected,
// a valid preview→submit→execute→done updates the flag exactly.
func testSubmitPlayer(t *testing.T) {
	s := newService(t)
	ctx := context.Background()

	if err := s.db.Exec("INSERT INTO vod_play_source (id, flag, server) VALUES (1, 'player_a', 'srv_x'), (2, 'player_b', 'srv_y')").Error; err != nil {
		t.Fatalf("seed vod_play_source: %v", err)
	}

	// negative: field outside flag/server
	if _, err := s.SubmitPlayer(ctx, "url", "player_a", "player_c", "", nil, "play"); !errors.Is(err, ErrTargetInvalid) {
		t.Fatalf("invalid field = %v, want ErrTargetInvalid", err)
	}
	// negative: invalid target
	if _, err := s.PreviewPlayer(ctx, "flag", "player_a", "bogus"); !errors.Is(err, ErrTargetInvalid) {
		t.Fatalf("invalid target = %v, want ErrTargetInvalid", err)
	}

	preview, err := s.PreviewPlayer(ctx, "flag", "player_a", "play")
	if err != nil {
		t.Fatalf("preview player: %v", err)
	}
	if preview.MatchedCount != 1 {
		t.Fatalf("preview matched = %d, want 1", preview.MatchedCount)
	}

	view, err := s.SubmitPlayer(ctx, "flag", "player_a", "player_c", preview.Fingerprint, nil, "play")
	if err != nil {
		t.Fatalf("submit player: %v", err)
	}
	if view.Kind != "batch_player" {
		t.Fatalf("kind = %q, want batch_player", view.Kind)
	}
	if _, _, err := s.Claim(ctx, view.ID); err != nil {
		t.Fatalf("claim: %v", err)
	}
	result, err := s.Execute(ctx, view.ID)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if result.Replaced != 1 {
		t.Fatalf("replaced = %d, want 1", result.Replaced)
	}
	if err := s.MarkDone(ctx, view.ID, result); err != nil {
		t.Fatalf("markDone: %v", err)
	}

	var flag string
	if err := s.db.Raw("SELECT flag FROM vod_play_source WHERE id = 1").Scan(&flag).Error; err != nil {
		t.Fatalf("read flag: %v", err)
	}
	if flag != "player_c" {
		t.Fatalf("flag = %q, want player_c", flag)
	}
}

// testTargetValidation covers assertTarget's negative and super-admin branches.
func testTargetValidation(t *testing.T) {
	s := newService(t)
	ctx := context.Background()

	// non-whitelisted target, non-super → forbidden
	if _, err := s.PreviewGeneric(ctx, "notes", "note", "exact", "x", Filter{}, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-super non-whitelist = %v, want ErrForbidden", err)
	}
	// super, non-text column → target invalid
	if _, err := s.PreviewGeneric(ctx, "metrics", "counter", "exact", "1", Filter{}, true); !errors.Is(err, ErrTargetInvalid) {
		t.Fatalf("super non-text column = %v, want ErrTargetInvalid", err)
	}
	// super, self table → target invalid
	if _, err := s.PreviewGeneric(ctx, "data_replace_task", "search_value", "exact", "x", Filter{}, true); !errors.Is(err, ErrTargetInvalid) {
		t.Fatalf("self table = %v, want ErrTargetInvalid", err)
	}
	// malformed field identifier → target invalid
	if _, err := s.PreviewGeneric(ctx, "vod", "name; DROP TABLE vod", "exact", "x", Filter{}, true); !errors.Is(err, ErrTargetInvalid) {
		t.Fatalf("malformed field = %v, want ErrTargetInvalid", err)
	}
	// super, text column on an arbitrary table → allowed
	if _, err := s.PreviewGeneric(ctx, "metrics", "label", "exact", "x", Filter{}, true); err != nil {
		t.Fatalf("super text column = %v, want success", err)
	}
}

// testClaimRecoveredFromCrash pins the worker-side claim verdict: a task left
// running (previous execution died) is RecoveredFromCrash — the worker must mark
// it failed, never auto-rerun (半途替换可能已改数据).
func testClaimRecoveredFromCrash(t *testing.T) {
	s := newService(t)
	ctx := context.Background()

	seedVod(t, s, map[uint64]string{1: "x"})
	preview, err := s.PreviewGeneric(ctx, "vod", "name", "exact", "x", Filter{}, false)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	view, err := s.SubmitGeneric(ctx, "vod", "name", "exact", "x", "y", preview.Fingerprint, nil, Filter{}, false)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}

	if outcome, _, err := s.Claim(ctx, view.ID); err != nil || outcome != task.ClaimedFresh {
		t.Fatalf("first claim = %v, %v; want ClaimedFresh", outcome, err)
	}
	// Worker dies without MarkDone/MarkFailed → redelivery.
	if outcome, _, err := s.Claim(ctx, view.ID); err != nil || outcome != task.RecoveredFromCrash {
		t.Fatalf("redelivery claim = %v, %v; want RecoveredFromCrash", outcome, err)
	}
	if err := s.MarkFailed(ctx, view.ID, "上一次执行异常终止，禁止自动重跑"); err != nil {
		t.Fatalf("markFailed: %v", err)
	}
	detail, err := s.Detail(ctx, view.ID)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if detail.Status != "failed" {
		t.Fatalf("status = %s, want failed", detail.Status)
	}
}
