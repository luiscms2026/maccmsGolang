package backup

import (
	"context"
)

// BackupProducer 生产一份整库备份并写入对象存储，返回产物元数据（v11
// BackupExecutionService::produce）。真实实现做 mysqldump→上传 RustFS→落
// object_key/checksum/size_bytes（待联调）；测试注入合成实现。
type BackupProducer interface {
	Produce(ctx context.Context, taskID uint64) (MarkDoneExtra, error)
}

// RestoreExecutor 下载目标备份、校验校验和并执行还原，返回表数/行数（v11
// DbRestoreExecutor::restore）。真实实现做下载→hash_equals→还原（待联调）；
// 测试注入合成实现。
type RestoreExecutor interface {
	Restore(ctx context.Context, source ObjectRef) (MarkDoneExtra, error)
}

// BackupJob 是 db.backup 队列的真实消费者（v11 BackupJob.fire 的 Go 等价）。
// 任何投递（含 retry_after 重投）都先 Claim 三态裁决：
//   - AlreadyFinished → 跳过；
//   - RecoveredFromCrash → 备份安全重来一遍（覆盖写幂等），先 ResumeAfterCrash
//     显式确认并刷新 started_at 留痕；
//   - ClaimedFresh → 正常执行。
//
// 备份是覆盖写幂等，所以崩溃重跑不产生重复数据变更。
type BackupJob struct {
	svc      *BackupTaskService
	producer BackupProducer
}

// NewBackupJob 返回 BackupJob。
func NewBackupJob(svc *BackupTaskService, producer BackupProducer) *BackupJob {
	return &BackupJob{svc: svc, producer: producer}
}

// Run 处理一条 db.backup 投递。taskID 来自队列 payload。
func (j *BackupJob) Run(ctx context.Context, taskID uint64) error {
	outcome, _, err := j.svc.Claim(ctx, taskID)
	if err != nil {
		return err
	}
	switch outcome {
	case AlreadyFinished:
		return nil
	case RecoveredFromCrash:
		resume, _, err := j.svc.ResumeAfterCrash(ctx, taskID)
		if err != nil {
			return err
		}
		if !resume {
			return nil // 备份恒 RecoverRerun，不应走到这里；防御性跳过。
		}
	case ClaimedFresh:
		// 正常首次执行。
	}

	extra, err := j.producer.Produce(ctx, taskID)
	if err != nil {
		return j.svc.MarkFailed(ctx, taskID, err.Error())
	}
	return j.svc.MarkDone(ctx, taskID, extra)
}

// RestoreJob 是 db.restore 队列的真实消费者（v11 RestoreJob.fire 的 Go 等价）。
// 还原是破坏性操作，出队后先确保有一份成功的预备份，再进入"下载目标备份→校验
// 和比对→执行还原"：
//   - AlreadyFinished → 跳过；
//   - RecoveredFromCrash → 还原绝不自动重跑，直接 MarkFailed 交人工；
//   - ClaimedFresh → ensurePreBackup（幂等）→ 执行还原 → MarkDone。
type RestoreJob struct {
	svc      *BackupTaskService
	producer BackupProducer
	executor RestoreExecutor
}

// NewRestoreJob 返回 RestoreJob。
func NewRestoreJob(svc *BackupTaskService, producer BackupProducer, executor RestoreExecutor) *RestoreJob {
	return &RestoreJob{svc: svc, producer: producer, executor: executor}
}

// Run 处理一条 db.restore 投递。taskID / sourceBackupID 来自队列 payload。
func (j *RestoreJob) Run(ctx context.Context, taskID, sourceBackupID uint64) error {
	outcome, _, err := j.svc.Claim(ctx, taskID)
	if err != nil {
		return err
	}
	switch outcome {
	case AlreadyFinished:
		return nil
	case RecoveredFromCrash:
		// 还原绝不自动重跑：ResumeAfterCrash 已 MarkFailed，直接结束。
		_, _, err := j.svc.ResumeAfterCrash(ctx, taskID)
		return err
	case ClaimedFresh:
		// 正常首次执行。
	}

	if !j.ensurePreBackup(ctx, taskID) {
		return nil // 预备份失败已把预备份行与还原任务行都置 failed。
	}

	backup, err := j.svc.FindRaw(ctx, sourceBackupID)
	if err != nil {
		return j.svc.MarkFailed(ctx, taskID, "读取目标备份失败："+err.Error())
	}
	if backup.ObjectKey == nil || backup.Checksum == nil || backup.SizeBytes == nil {
		return j.svc.MarkFailed(ctx, taskID, "目标备份缺对象存储元数据（object_key/checksum/size_bytes）")
	}

	extra, err := j.executor.Restore(ctx, ObjectRef{
		ObjectKey: *backup.ObjectKey,
		Checksum:  *backup.Checksum,
		SizeBytes: int64(*backup.SizeBytes),
	})
	if err != nil {
		return j.svc.MarkFailed(ctx, taskID, err.Error())
	}
	return j.svc.MarkDone(ctx, taskID, extra)
}

// ensurePreBackup 确保还原任务有一份成功的预备份，幂等（服务于"对象存储抖动自
// 我重试"，不会因为下载阶段一次抖动就重做已成功的预备份）：
//   - 已关联一份 status=done 的预备份：直接 true，不重做；
//   - 未关联或关联的那份 failed：重新做一份（同步执行，不经队列）。
//
// 预备份失败时把预备份行与还原任务行都置 failed 并写 error_message，调用方应
// 立即结束任务（不重试、不执行任何真正的还原）。
func (j *RestoreJob) ensurePreBackup(ctx context.Context, restoreTaskID uint64) bool {
	task, err := j.svc.FindRaw(ctx, restoreTaskID)
	if err != nil {
		return false
	}
	if task.PreBackupID != nil {
		existing, err := j.svc.FindRaw(ctx, *task.PreBackupID)
		if err == nil && existing.Status == StatusDone {
			return true
		}
	}

	preBackupID, err := j.svc.CreateBackupRow(ctx)
	if err != nil {
		_ = j.svc.MarkFailed(ctx, restoreTaskID, "预备份失败，还原已中止："+err.Error())
		return false
	}
	if err := j.svc.LinkPreBackup(ctx, restoreTaskID, preBackupID); err != nil {
		_ = j.svc.MarkFailed(ctx, restoreTaskID, "关联预备份失败，还原已中止："+err.Error())
		return false
	}
	if ok, err := j.svc.TryStart(ctx, preBackupID); err != nil || !ok {
		// 无论 err 还是抢占失败（ok=false，例如预备份行已被并发推进），还原
		// 都必须置 failed：正常路径新建的预备份行必为 queued，抢占失败意味着
		// 出现了意外并发或状态被篡改，不能把还原行静默留在 running。
		msg := "预备份启动失败，还原已中止"
		if err != nil {
			msg += "：" + err.Error()
		} else {
			msg += "：预备份任务未能抢占（queued→running 条件更新未命中）"
		}
		_ = j.svc.MarkFailed(ctx, restoreTaskID, msg)
		return false
	}

	extra, err := j.producer.Produce(ctx, preBackupID)
	if err != nil {
		_ = j.svc.MarkFailed(ctx, preBackupID, err.Error())
		_ = j.svc.MarkFailed(ctx, restoreTaskID, "预备份失败，还原已中止："+err.Error())
		return false
	}
	if err := j.svc.MarkDone(ctx, preBackupID, extra); err != nil {
		_ = j.svc.MarkFailed(ctx, restoreTaskID, "预备份完成但记录失败，还原已中止："+err.Error())
		return false
	}
	return true
}
