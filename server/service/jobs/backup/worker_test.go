package backup

import (
	"context"
	"errors"
	"testing"
)

// countingProducer 是合成 BackupProducer：每 Produce 一次就递增计数并返回固定产物。
type countingProducer struct {
	count int
}

func (p *countingProducer) Produce(_ context.Context, taskID uint64) (MarkDoneExtra, error) {
	p.count++
	return MarkDoneExtra{ObjectKey: "db-backups/obj.jsonl", Checksum: "abc", SizeBytes: 64, TableCount: 2, RowCount: 5}, nil
}

// countingExecutor 是合成 RestoreExecutor：每 Restore 一次就递增计数（代表"改动
// 一次数据"）。
type countingExecutor struct {
	count int
}

func (e *countingExecutor) Restore(_ context.Context, _ ObjectRef) (MarkDoneExtra, error) {
	e.count++
	return MarkDoneExtra{TableCount: 2, RowCount: 5}, nil
}

// TestBackupJobRecoveredFromCrashRerunsToDone 锁定 worker 层 G07 备份分支：第一次
// 投递正常执行，worker 崩溃后重投（Claim 返回 RecoveredFromCrash），备份安全重跑
// 并最终 done，producer 恰好跑两次。
func TestBackupJobRecoveredFromCrashRerunsToDone(t *testing.T) {
	svc, db, _ := newTestService(t)
	row, err := svc.RegisterBackup(ctx(), nil)
	if err != nil {
		t.Fatalf("register backup: %v", err)
	}

	producer := &countingProducer{}
	job := NewBackupJob(svc, producer)

	// 第一次投递：ClaimedFresh → produce → MarkDone（模拟 worker 在 MarkDone 前
	// 被杀死，所以这里只执行到 produce、不 MarkDone，让状态停在 running）。
	if outcome, _, err := svc.Claim(ctx(), row.ID); err != nil || outcome != ClaimedFresh {
		t.Fatalf("first claim = %v, %v; want ClaimedFresh", outcome, err)
	}
	if _, err := producer.Produce(ctx(), row.ID); err != nil {
		t.Fatalf("first produce: %v", err)
	}
	// worker 死：不 MarkDone，状态停在 running。

	// 重投：整条 Run 走 Claim→RecoveredFromCrash→安全重跑→MarkDone。
	if err := job.Run(ctx(), row.ID); err != nil {
		t.Fatalf("BackupJob.Run (redelivery) error = %v", err)
	}
	got := getTask(t, db, row.ID)
	if got.Status != StatusDone {
		t.Fatalf("backup status = %s, want done", got.Status)
	}
	if producer.count != 2 {
		t.Fatalf("producer ran %d times, want 2 (fresh + safe rerun)", producer.count)
	}
}

// TestRestoreJobRecoveredFromCrashNeverReruns 锁定 worker 层 G07 还原分支：第一次
// 投递执行（改一次数据）后崩溃，重投时还原绝不自动重跑，直接 failed，executor 只
// 跑一次。
func TestRestoreJobRecoveredFromCrashNeverReruns(t *testing.T) {
	svc, db, _ := newTestService(t)
	seedDoneBackup(t, svc, "X")
	row, err := svc.RequestRestore(ctx(), 1, "X")
	if err != nil {
		t.Fatalf("request restore: %v", err)
	}

	executor := &countingExecutor{}
	producer := &countingProducer{}
	job := NewRestoreJob(svc, producer, executor)

	// 第一次投递：ClaimedFresh →（跳过预备份已有 done）→ restore（改一次数据）。
	if outcome, _, err := svc.Claim(ctx(), row.ID); err != nil || outcome != ClaimedFresh {
		t.Fatalf("first claim = %v, %v; want ClaimedFresh", outcome, err)
	}
	if _, err := executor.Restore(ctx(), ObjectRef{ObjectKey: "k", Checksum: "X", SizeBytes: 1}); err != nil {
		t.Fatalf("first restore: %v", err)
	}
	// worker 死：不 MarkDone，状态停在 running。

	// 重投：整条 Run 走 Claim→RecoveredFromCrash→直接 failed，不再执行还原。
	if err := job.Run(ctx(), row.ID, 1); err != nil {
		t.Fatalf("RestoreJob.Run (redelivery) error = %v", err)
	}
	got := getTask(t, db, row.ID)
	if got.Status != StatusFailed {
		t.Fatalf("restore status = %s, want failed", got.Status)
	}
	if executor.count != 1 {
		t.Fatalf("executor ran %d times, want 1 (no duplicate data change)", executor.count)
	}
}

// TestRestoreJobCreatesPreBackup 锁定"先自动生成预备份"：还原首次执行时，若尚未
// 关联预备份，先同步生产一份 done 的预备份并 linkPreBackup 到还原行，再执行还原。
func TestRestoreJobCreatesPreBackup(t *testing.T) {
	svc, db, _ := newTestService(t)
	seedDoneBackup(t, svc, "X")
	row, err := svc.RequestRestore(ctx(), 1, "X")
	if err != nil {
		t.Fatalf("request restore: %v", err)
	}

	executor := &countingExecutor{}
	producer := &countingProducer{}
	job := NewRestoreJob(svc, producer, executor)

	if err := job.Run(ctx(), row.ID, 1); err != nil {
		t.Fatalf("RestoreJob.Run error = %v", err)
	}

	got := getTask(t, db, row.ID)
	if got.Status != StatusDone {
		t.Fatalf("restore status = %s, want done", got.Status)
	}
	if got.PreBackupID == nil {
		t.Fatal("restore row has no pre_backup_id")
	}
	pre := getTask(t, db, *got.PreBackupID)
	if pre.Type != TypeBackup || pre.Status != StatusDone {
		t.Fatalf("pre-backup = type %s status %s, want backup/done", pre.Type, pre.Status)
	}
	if producer.count != 1 {
		t.Fatalf("producer ran %d times, want 1 (pre-backup only)", producer.count)
	}
	if executor.count != 1 {
		t.Fatalf("executor ran %d times, want 1", executor.count)
	}
}

// TestRestoreJobPreBackupFailureAborts 锁定预备份失败即中止还原：预备份生产失败时，
// 预备份行与还原行都置 failed，且 executor 绝不被调用。
func TestRestoreJobPreBackupFailureAborts(t *testing.T) {
	svc, db, _ := newTestService(t)
	seedDoneBackup(t, svc, "X")
	row, err := svc.RequestRestore(ctx(), 1, "X")
	if err != nil {
		t.Fatalf("request restore: %v", err)
	}

	executor := &countingExecutor{}
	job := NewRestoreJob(svc, failingProducer{}, executor)

	if err := job.Run(ctx(), row.ID, 1); err != nil {
		t.Fatalf("RestoreJob.Run error = %v", err)
	}
	got := getTask(t, db, row.ID)
	if got.Status != StatusFailed {
		t.Fatalf("restore status = %s, want failed", got.Status)
	}
	if executor.count != 0 {
		t.Fatalf("executor ran %d times, want 0 (aborted before restore)", executor.count)
	}
	if got.PreBackupID != nil {
		pre := getTask(t, db, *got.PreBackupID)
		if pre.Status != StatusFailed {
			t.Fatalf("pre-backup status = %s, want failed", pre.Status)
		}
	}
}

// failingProducer 每次 Produce 都失败（合成故障注入）。
type failingProducer struct{}

func (failingProducer) Produce(_ context.Context, _ uint64) (MarkDoneExtra, error) {
	return MarkDoneExtra{}, errProduceFailed
}

var errProduceFailed = errors.New("synthetic produce failure")
