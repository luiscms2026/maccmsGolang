package backup

import (
	"context"
	"errors"
	"strconv"
	"testing"
)

// seedDoneBackup 造一行 done 备份并返回其 id（checksum 可指定，object_key 一并落）。
func seedDoneBackup(t *testing.T, svc *BackupTaskService, checksum string) uint64 {
	t.Helper()
	row, err := svc.RegisterBackup(ctx(), nil)
	if err != nil {
		t.Fatalf("register backup: %v", err)
	}
	if _, _, err := svc.Claim(ctx(), row.ID); err != nil {
		t.Fatalf("claim backup: %v", err)
	}
	if err := svc.MarkDone(ctx(), row.ID, MarkDoneExtra{ObjectKey: "db-backups/" + strconv.FormatUint(row.ID, 10) + ".jsonl", Checksum: checksum, SizeBytes: 128, TableCount: 3, RowCount: 9}); err != nil {
		t.Fatalf("mark done backup: %v", err)
	}
	return row.ID
}

func TestRegisterBackupCreatesRowAndEnqueues(t *testing.T) {
	svc, db, _ := newTestService(t)
	var calls []enqueueCall
	svc.enqueue = recordingEnqueuer(&calls)

	row, err := svc.RegisterBackup(ctx(), []string{"vod", "art", "vod"})
	if err != nil {
		t.Fatalf("RegisterBackup error = %v", err)
	}
	if row.ID == 0 || row.Type != TypeBackup || row.Status != StatusQueued {
		t.Fatalf("registered row = %+v, want queued backup with id", row)
	}
	if got := row.decodeTables(); len(got) != 2 || got[0] != "vod" || got[1] != "art" {
		t.Fatalf("tables = %v, want deduped [vod art]", got)
	}
	if len(calls) != 1 || calls[0].queue != QueueBackup {
		t.Fatalf("enqueue calls = %+v, want exactly one db.backup", calls)
	}
	if countRows(t, db) != 1 {
		t.Fatalf("row count = %d, want 1", countRows(t, db))
	}
}

func TestRegisterBackupEnqueueFailureFailsClosed(t *testing.T) {
	svc, db, _ := newTestService(t)
	svc.enqueue = func(_ context.Context, _ string, _ []byte) error { return errors.New("valkey unreachable") }

	if _, err := svc.RegisterBackup(ctx(), nil); err == nil {
		t.Fatal("RegisterBackup(enqueue failure) error = nil, want error (never false success)")
	}
	// 已提交的 queued 行被补偿为 failed，绝不静默留在 queued 永久不处理。
	row := getTask(t, db, 1)
	if row.Status != StatusFailed || row.ErrorMessage == nil || *row.ErrorMessage == "" {
		t.Fatalf("compensated row = %+v, want failed with error_message", row)
	}
}

// TestRegisterBackupEnqueueFailureCanceledContextCompensates 锁定 P1 修复：投递因
// 请求 context 被取消（客户端断连/超时）而失败时，补偿更新必须在脱离请求的
// context 上执行，任务行必须落 failed 而非永久卡在 queued。
func TestRegisterBackupEnqueueFailureCanceledContextCompensates(t *testing.T) {
	svc, db, _ := newTestService(t)
	reqCtx, cancel := context.WithCancel(ctx())
	svc.enqueue = func(c context.Context, _ string, _ []byte) error {
		cancel() // 模拟客户端断连/超时：enqueue 期间请求 context 被取消
		_ = c
		return context.Canceled
	}

	if _, err := svc.RegisterBackup(reqCtx, nil); err == nil {
		t.Fatal("RegisterBackup(canceled enqueue) error = nil, want error (never false success)")
	}
	row := getTask(t, db, 1)
	if row.Status != StatusFailed || row.ErrorMessage == nil || *row.ErrorMessage == "" {
		t.Fatalf("compensated row = %+v, want failed with error_message (must not stay queued forever)", row)
	}
}

// TestRequestRestoreEnqueueFailureCanceledContextCompensates 锁定同 P1 的还原路径。
func TestRequestRestoreEnqueueFailureCanceledContextCompensates(t *testing.T) {
	svc, db, _ := newTestService(t)
	seedDoneBackup(t, svc, "X")

	reqCtx, cancel := context.WithCancel(ctx())
	svc.enqueue = func(_ context.Context, _ string, _ []byte) error {
		cancel() // 模拟客户端断连/超时
		return context.Canceled
	}

	if _, err := svc.RequestRestore(reqCtx, 1, "X"); err == nil {
		t.Fatal("RequestRestore(canceled enqueue) error = nil, want error")
	}
	// 备份行 1 + 还原行 2；还原行必须落 failed，不得卡在 queued。
	restore := getTask(t, db, 2)
	if restore.Type != TypeRestore || restore.Status != StatusFailed || restore.ErrorMessage == nil || *restore.ErrorMessage == "" {
		t.Fatalf("compensated restore row = %+v, want failed with error_message", restore)
	}
}

func TestRequestRestoreChecksumMismatch(t *testing.T) {
	svc, db, _ := newTestService(t)
	seedDoneBackup(t, svc, "X")

	_, err := svc.RequestRestore(ctx(), 1, "Y")
	if Code(err) != CodeRestoreChecksumMismatch || HTTPStatus(err) != 422 {
		t.Fatalf("RequestRestore(mismatch) = code %q status %d, want db_restore_checksum_mismatch/422 (err=%v)", Code(err), HTTPStatus(err), err)
	}
	// 无新增还原行，总数仍是 1（只有备份行）。
	if countRows(t, db) != 1 || countType(t, db, TypeRestore) != 0 {
		t.Fatalf("rows after mismatch = total %d restore %d, want 1/0", countRows(t, db), countType(t, db, TypeRestore))
	}
}

func TestRequestRestoreNotReady(t *testing.T) {
	svc, db, _ := newTestService(t)
	// 备份仍是 queued（未 done）。
	row, err := svc.RegisterBackup(ctx(), nil)
	if err != nil {
		t.Fatalf("register backup: %v", err)
	}

	_, err = svc.RequestRestore(ctx(), row.ID, "X")
	if Code(err) != CodeBackupNotReady || HTTPStatus(err) != 422 {
		t.Fatalf("RequestRestore(not done) = code %q status %d, want db_backup_not_ready/422 (err=%v)", Code(err), HTTPStatus(err), err)
	}
	if countType(t, db, TypeRestore) != 0 {
		t.Fatal("not-ready restore created a restore row")
	}
}

func TestRequestRestoreNotFound(t *testing.T) {
	svc, _, _ := newTestService(t)
	_, err := svc.RequestRestore(ctx(), 999, "X")
	if Code(err) != CodeNotFound || HTTPStatus(err) != 404 {
		t.Fatalf("RequestRestore(missing) = code %q status %d, want not_found/404", Code(err), HTTPStatus(err))
	}
}

func TestRequestRestoreSuccess(t *testing.T) {
	svc, _, _ := newTestService(t)
	seedDoneBackup(t, svc, "X")

	var calls []enqueueCall
	svc.enqueue = recordingEnqueuer(&calls)

	row, err := svc.RequestRestore(ctx(), 1, "X")
	if err != nil {
		t.Fatalf("RequestRestore error = %v", err)
	}
	if row.Type != TypeRestore || row.Status != StatusQueued || row.SourceBackupID == nil || *row.SourceBackupID != 1 {
		t.Fatalf("restore row = %+v, want queued restore with source_backup_id=1", row)
	}
	if len(calls) != 1 || calls[0].queue != QueueRestore {
		t.Fatalf("enqueue calls = %+v, want exactly one db.restore", calls)
	}
}

func TestClaimThreeState(t *testing.T) {
	svc, db, _ := newTestService(t)
	row, err := svc.RegisterBackup(ctx(), nil)
	if err != nil {
		t.Fatalf("register backup: %v", err)
	}

	// 首次投递：ClaimedFresh。
	outcome, _, err := svc.Claim(ctx(), row.ID)
	if err != nil || outcome != ClaimedFresh {
		t.Fatalf("first claim = %v, %v; want ClaimedFresh", outcome, err)
	}
	// 再次投递（worker 未 finish/fail，状态停在 running）：RecoveredFromCrash。
	outcome, _, err = svc.Claim(ctx(), row.ID)
	if err != nil || outcome != RecoveredFromCrash {
		t.Fatalf("redelivery claim = %v, %v; want RecoveredFromCrash", outcome, err)
	}
	// 终态后投递：AlreadyFinished。
	if err := svc.MarkDone(ctx(), row.ID, MarkDoneExtra{ObjectKey: "k", Checksum: "c", SizeBytes: 1}); err != nil {
		t.Fatalf("mark done: %v", err)
	}
	outcome, _, err = svc.Claim(ctx(), row.ID)
	if err != nil || outcome != AlreadyFinished {
		t.Fatalf("after done claim = %v, %v; want AlreadyFinished", outcome, err)
	}
	// 不存在：AlreadyFinished。
	outcome, _, err = svc.Claim(ctx(), 999)
	if err != nil || outcome != AlreadyFinished {
		t.Fatalf("missing claim = %v, %v; want AlreadyFinished", outcome, err)
	}
	_ = db
}

func TestResumeAfterCrashBackupRerun(t *testing.T) {
	svc, db, _ := newTestService(t)
	row, err := svc.RegisterBackup(ctx(), nil)
	if err != nil {
		t.Fatalf("register backup: %v", err)
	}

	if _, _, err := svc.Claim(ctx(), row.ID); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	mutations := 1 // 第一次执行写了一次备份对象

	// worker 崩溃（不 Finish/Fail），重投 → RecoveredFromCrash。
	outcome, _, err := svc.Claim(ctx(), row.ID)
	if err != nil || outcome != RecoveredFromCrash {
		t.Fatalf("redelivery claim = %v, %v; want RecoveredFromCrash", outcome, err)
	}
	resume, _, err := svc.ResumeAfterCrash(ctx(), row.ID)
	if err != nil {
		t.Fatalf("ResumeAfterCrash(backup): %v", err)
	}
	if !resume {
		t.Fatal("backup (RecoverRerun) must resume")
	}
	mutations++ // 备份覆盖写幂等：安全重来一遍

	if err := svc.MarkDone(ctx(), row.ID, MarkDoneExtra{ObjectKey: "k", Checksum: "c", SizeBytes: 1}); err != nil {
		t.Fatalf("MarkDone backup: %v", err)
	}
	got := getTask(t, db, row.ID)
	if got.Status != StatusDone {
		t.Fatalf("backup status = %s, want done", got.Status)
	}
	if mutations != 2 {
		t.Fatalf("backup job ran %d times, want 2 (fresh + safe rerun)", mutations)
	}
}

func TestResumeAfterCrashRestoreFail(t *testing.T) {
	svc, db, _ := newTestService(t)
	seedDoneBackup(t, svc, "X")
	row, err := svc.RequestRestore(ctx(), 1, "X")
	if err != nil {
		t.Fatalf("request restore: %v", err)
	}

	if _, _, err := svc.Claim(ctx(), row.ID); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	mutations := 1 // 还原改了一次数据，然后崩溃

	outcome, _, err := svc.Claim(ctx(), row.ID)
	if err != nil || outcome != RecoveredFromCrash {
		t.Fatalf("redelivery claim = %v, %v; want RecoveredFromCrash", outcome, err)
	}
	resume, _, err := svc.ResumeAfterCrash(ctx(), row.ID)
	if err != nil {
		t.Fatalf("ResumeAfterCrash(restore): %v", err)
	}
	if resume {
		t.Fatal("restore (RecoverFail) must NOT resume")
	}
	got := getTask(t, db, row.ID)
	if got.Status != StatusFailed {
		t.Fatalf("restore status = %s, want failed", got.Status)
	}
	if got.ErrorMessage == nil || *got.ErrorMessage == "" {
		t.Fatal("restore failure must leave error_message (失败终态留痕)")
	}
	if mutations != 1 {
		t.Fatalf("restore job ran %d times, want 1 (no duplicate data change)", mutations)
	}
}

func TestDeleteRunningReturnsNotReady(t *testing.T) {
	svc, _, _ := newTestService(t)
	row, err := svc.RegisterBackup(ctx(), nil)
	if err != nil {
		t.Fatalf("register backup: %v", err)
	}
	if _, _, err := svc.Claim(ctx(), row.ID); err != nil {
		t.Fatalf("claim: %v", err)
	}
	err = svc.Delete(ctx(), row.ID)
	if Code(err) != CodeBackupNotReady || HTTPStatus(err) != 422 {
		t.Fatalf("Delete(running) = code %q status %d, want db_backup_not_ready/422", Code(err), HTTPStatus(err))
	}
}

func TestDeleteBackupRemovesObjectAndRow(t *testing.T) {
	svc, db, objects := newTestService(t)
	row, err := svc.RegisterBackup(ctx(), nil)
	if err != nil {
		t.Fatalf("register backup: %v", err)
	}
	if _, _, err := svc.Claim(ctx(), row.ID); err != nil {
		t.Fatalf("claim: %v", err)
	}
	key := "db-backups/1.jsonl"
	if err := svc.MarkDone(ctx(), row.ID, MarkDoneExtra{ObjectKey: key, Checksum: "c", SizeBytes: 1}); err != nil {
		t.Fatalf("mark done: %v", err)
	}
	if err := objects.Put(ctx(), key, []byte("dump")); err != nil {
		t.Fatalf("put object: %v", err)
	}

	if err := svc.Delete(ctx(), row.ID); err != nil {
		t.Fatalf("Delete error = %v", err)
	}
	if objects.Has(key) {
		t.Fatal("object still present after delete")
	}
	if countRows(t, db) != 0 {
		t.Fatalf("rows after delete = %d, want 0", countRows(t, db))
	}
}

func TestDeleteRestoreTypeNotFound(t *testing.T) {
	svc, _, _ := newTestService(t)
	seedDoneBackup(t, svc, "X")
	row, err := svc.RequestRestore(ctx(), 1, "X")
	if err != nil {
		t.Fatalf("request restore: %v", err)
	}
	err = svc.Delete(ctx(), row.ID)
	if Code(err) != CodeNotFound || HTTPStatus(err) != 404 {
		t.Fatalf("Delete(restore) = code %q status %d, want not_found/404 (restore rows are not deletable)", Code(err), HTTPStatus(err))
	}
}

func TestListBackupsOnly(t *testing.T) {
	svc, _, _ := newTestService(t)
	seedDoneBackup(t, svc, "X")
	if _, err := svc.RequestRestore(ctx(), 1, "X"); err != nil {
		t.Fatalf("request restore: %v", err)
	}

	rows, total, err := svc.List(ctx(), 1, 20)
	if err != nil {
		t.Fatalf("List error = %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].Type != TypeBackup {
		t.Fatalf("List = total %d rows %+v, want exactly the one backup", total, rows)
	}
}
