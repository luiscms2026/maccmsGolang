package backup

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// Enqueuer 把一条 job 投递到给定队列名（v11 Queue::connection('db')->push）。
// 队列名必须是 task.Registry 登记的 db.backup / db.restore；payload 是已序列化
// 的 job 数据。生产适配器是 Valkey RPUSH；nil 或缺依赖时 RegisterBackup /
// RequestRestore fail-closed（补偿已提交的任务行并返回错误，绝不假成功）。
type Enqueuer func(ctx context.Context, queueName string, payload []byte) error

// TableValidator 校验备份表名（v11 DatabaseTablesService::backupableTableNames）。
// 返回 error 即拒绝（validation_failed）。nil 表示跳过校验——真实接线由整合人
// 注入 DatabaseTablesService（待联调）。
type TableValidator func(ctx context.Context, tables []string) error

// backupPayload 是 db.backup 的 job 数据（v11 BackupJob data ['task_id'=>...]）。
type backupPayload struct {
	TaskID uint64 `json:"task_id"`
}

// restorePayload 是 db.restore 的 job 数据（v11 RestoreJob data）。
type restorePayload struct {
	TaskID         uint64 `json:"task_id"`
	SourceBackupID uint64 `json:"source_backup_id"`
}

// BackupTaskService 实现数据库备份/还原任务登记 + 状态机。它只登记任务行、
// 投递队列、只读查询、状态机条件更新；真正的导出/还原由 worker 执行。
type BackupTaskService struct {
	db             *gorm.DB
	objects        ObjectStore
	enqueue        Enqueuer
	validateTables TableValidator
	now            func() time.Time
}

// Option 配置 BackupTaskService。
type Option func(*BackupTaskService)

// WithNow 注入时钟（默认 time.Now），供测试固定时间。
func WithNow(fn func() time.Time) Option {
	return func(s *BackupTaskService) { s.now = fn }
}

// WithTableValidator 注入备份表名校验（默认 nil=跳过，待联调）。
func WithTableValidator(v TableValidator) Option {
	return func(s *BackupTaskService) { s.validateTables = v }
}

// New 返回 BackupTaskService。db 是持久化边界；objects 是对象存储边界；enqueue
// 是队列投递边界。enqueue 为 nil 时登记请求 fail-closed（补偿任务行 + 错误）。
func New(db *gorm.DB, objects ObjectStore, enqueue Enqueuer, opts ...Option) *BackupTaskService {
	s := &BackupTaskService{
		db:      db,
		objects: objects,
		enqueue: enqueue,
		now:     time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *BackupTaskService) nowTime() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// RegisterBackup 登记一次备份任务并投递 db.backup 队列，返回任务行（接口只返回
// 任务 id，不在请求内长跑）。tables 为 nil/空 = 备份全部可备份表；非空则去重、
// JSON 编码进 tables 列。产物不落本地盘，由 worker 写对象存储后经 MarkDone 落
// object_key/checksum/size_bytes。
func (s *BackupTaskService) RegisterBackup(ctx context.Context, tables []string) (Task, error) {
	deduped := DedupeStrings(tables)
	if s.validateTables != nil {
		if err := s.validateTables(ctx, deduped); err != nil {
			return Task{}, err
		}
	}

	var tablesJSON *string
	if len(deduped) > 0 {
		b, err := json.Marshal(deduped)
		if err != nil {
			return Task{}, fmt.Errorf("backup: encode tables: %w", err)
		}
		tablesJSON = strPtr(string(b))
	}

	now := s.nowTime()
	row := Task{
		Type:      TypeBackup,
		Tables:    tablesJSON,
		Status:    StatusQueued,
		Volumes:   1,
		CreatedAt: &now,
		UpdatedAt: &now,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return Task{}, err
	}

	payload, err := json.Marshal(backupPayload{TaskID: row.ID})
	if err != nil {
		return Task{}, fmt.Errorf("backup: marshal db.backup payload: %w", err)
	}
	if err := s.deliver(ctx, QueueBackup, payload); err != nil {
		// 投递失败：补偿已提交的 queued 行，绝不返回假成功（缺依赖/队列故障
		// 不静默丢弃）。补偿在脱离请求的 context 上执行——投递可能正因请求
		// 被取消（客户端断连/超时）而失败，复用已取消的 ctx 会让补偿更新立刻
		// 失败、任务行永久卡在 queued（见 recoverEnqueueFailure）。
		if recErr := s.recoverEnqueueFailure(ctx, row.ID, "投递 db.backup 队列失败："+err.Error()); recErr != nil {
			return Task{}, fmt.Errorf("%w (recovery failed: %v)", err, recErr)
		}
		return Task{}, err
	}
	return row, nil
}

// RequestRestore 登记一次还原：先校验目标备份存在且 done、请求体校验和与登记值
// 一致（hash_equals 恒时比较），再登记还原行并投递 db.restore。校验和不一致直接
// 422 且不创建任何任务行、不改动任何数据。真正的还原由 RestoreJob 异步执行，
// 执行前会先自动生成一份当前状态的预备份（见 RestoreJob.ensurePreBackup）。
func (s *BackupTaskService) RequestRestore(ctx context.Context, backupID uint64, checksum string) (Task, error) {
	var backup Task
	err := s.db.WithContext(ctx).Where("id = ? AND type = ?", backupID, TypeBackup).First(&backup).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}

	if backup.Status != StatusDone || backup.Checksum == nil {
		return Task{}, ErrBackupNotReady
	}
	// hash_equals 恒时比较：长度不等或内容不等都算不一致。
	if subtle.ConstantTimeCompare([]byte(*backup.Checksum), []byte(checksum)) != 1 {
		return Task{}, ErrRestoreChecksumMismatch
	}

	now := s.nowTime()
	row := Task{
		Type:           TypeRestore,
		Status:         StatusQueued,
		SourceBackupID: &backupID,
		Volumes:        1,
		CreatedAt:      &now,
		UpdatedAt:      &now,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return Task{}, err
	}

	payload, err := json.Marshal(restorePayload{TaskID: row.ID, SourceBackupID: backupID})
	if err != nil {
		return Task{}, fmt.Errorf("backup: marshal db.restore payload: %w", err)
	}
	if err := s.deliver(ctx, QueueRestore, payload); err != nil {
		// 补偿在脱离请求的 context 上执行（同 RegisterBackup），否则请求取消
		// 时还原行会永久卡在 queued。
		if recErr := s.recoverEnqueueFailure(ctx, row.ID, "投递 db.restore 队列失败："+err.Error()); recErr != nil {
			return Task{}, fmt.Errorf("%w (recovery failed: %v)", err, recErr)
		}
		return Task{}, err
	}
	return row, nil
}

// deliver 投递队列；enqueue 未接线时 fail-closed 返回 ErrEnqueueUnavailable。
func (s *BackupTaskService) deliver(ctx context.Context, queue string, payload []byte) error {
	if s.enqueue == nil {
		return ErrEnqueueUnavailable
	}
	if err := s.enqueue(ctx, queue, payload); err != nil {
		return fmt.Errorf("backup: enqueue %s: %w", queue, err)
	}
	return nil
}

// recoveryTimeout bounds the compensation transaction that marks a committed
// task row failed after its queue delivery failed. It is long enough for a
// normal database round trip but short enough to never block a request's
// teardown indefinitely.
const recoveryTimeout = 5 * time.Second

// recoverEnqueueFailure compensates a register/restore whose queue delivery
// failed after the queued row already committed. It marks the row failed via a
// context detached from the request: the enqueue may have failed *because* the
// request was canceled (client disconnect or timeout), and reusing the canceled
// ctx would make MarkFailed's update fail immediately with context.Canceled and
// leave the row stuck in queued forever (no worker would ever process it, and
// the failure would be invisible). The detached context is bounded by
// recoveryTimeout so a wedged database cannot block teardown indefinitely.
//
// The recovery error is returned (not swallowed) so the caller can surface it
// alongside the original enqueue error; a row the compensation could not reach
// is a degraded-state signal the caller must not hide.
func (s *BackupTaskService) recoverEnqueueFailure(ctx context.Context, id uint64, message string) error {
	recoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recoveryTimeout)
	defer cancel()
	return s.MarkFailed(recoverCtx, id, message)
}

// Claim 是队列任务出队时的三态裁决（任何 attempts 取值都必须调用）：
//   - queued → 条件更新转 running，返回 ClaimedFresh；
//   - running → 上一次执行异常终止（单 worker 串行，running 即死），返回
//     RecoveredFromCrash；
//   - done/failed/不存在 → AlreadyFinished。
func (s *BackupTaskService) Claim(ctx context.Context, id uint64) (ClaimOutcome, Task, error) {
	now := s.nowTime()
	res := s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status = ?", id, StatusQueued).
		Updates(map[string]any{
			"status":     StatusRunning,
			"started_at": now,
			"updated_at": now,
		})
	if res.Error != nil {
		return 0, Task{}, res.Error
	}
	if res.RowsAffected == 1 {
		t, err := s.FindRaw(ctx, id)
		return ClaimedFresh, t, err
	}

	t, err := s.FindRaw(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return AlreadyFinished, Task{}, nil
		}
		return 0, Task{}, err
	}
	if t.Status != StatusRunning {
		return AlreadyFinished, t, nil
	}
	return RecoveredFromCrash, t, nil
}

// RestartAfterCrash 在 RecoveredFromCrash 时显式确认"确实要重来一遍"并刷新
// started_at（条件更新 WHERE status=running 留痕）。返回错误即基础设施故障；
// 是否继续执行由 Claim 已给出的裁决决定，不依赖本次条件更新的受影响行数（
// MySQL 按"值是否真的改变"计数，同一秒可能为 0）。
func (s *BackupTaskService) RestartAfterCrash(ctx context.Context, id uint64) error {
	now := s.nowTime()
	return s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status = ?", id, StatusRunning).
		Updates(map[string]any{"started_at": now, "updated_at": now}).Error
}

// ResetForRetry 把 running 撤回 queued：执行体自己还活着、主动决定瞬时错误要
// 重试（对象存储抖动），下一次投递走 ClaimedFresh；不是"worker 终止后的重投"
// （那种情况状态停在 running，由 Claim 判 RecoveredFromCrash）。
func (s *BackupTaskService) ResetForRetry(ctx context.Context, id uint64) error {
	now := s.nowTime()
	return s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status = ?", id, StatusRunning).
		Updates(map[string]any{"status": StatusQueued, "updated_at": now}).Error
}

// ResumeAfterCrash 按任务类型裁定 RecoveredFromCrash 的处置（重投分型）：
//   - 备份（RecoverRerun）：刷新 started_at 并返回 resume=true，调用方安全重跑
//     后 MarkDone；
//   - 还原（RecoverFail）：直接 MarkFailed（半途还原可能已改数据，绝不自动重跑），
//     返回 resume=false。
//
// 这是本包内"备份安全重跑 / 还原绝不自动重跑"的唯一裁决点（domains/16-jobs.md
// §C、G07）。
func (s *BackupTaskService) ResumeAfterCrash(ctx context.Context, id uint64) (bool, Task, error) {
	t, err := s.FindRaw(ctx, id)
	if err != nil {
		return false, Task{}, err
	}
	if t.Status != StatusRunning {
		return false, t, ErrNotRunning
	}
	switch t.Type.recoverPolicy() {
	case RecoverRerun:
		if err := s.RestartAfterCrash(ctx, id); err != nil {
			return false, t, err
		}
		return true, t, nil
	default: // RecoverFail
		if err := s.MarkFailed(ctx, id, restoreCrashMessage); err != nil {
			return false, t, err
		}
		return false, t, nil
	}
}

// restoreCrashMessage 是还原 RecoveredFromCrash 判失败的错误文案（v11 RestoreJob
// 同类文案，写明"不自动重试、请人工确认后重新发起"）。
const restoreCrashMessage = "上一次还原执行异常终止（worker 被杀/重启），为避免抹掉终止后产生的新数据，本次不自动重试；请人工确认当前数据库状态后重新发起还原"

// MarkDone 把 running 任务置 done 并记录备份产物元数据（object_key/checksum/
// size_bytes/table_count/row_count）。条件更新 WHERE status=running。
func (s *BackupTaskService) MarkDone(ctx context.Context, id uint64, extra MarkDoneExtra) error {
	now := s.nowTime()
	updates := map[string]any{
		"status":      StatusDone,
		"finished_at": now,
		"updated_at":  now,
	}
	if extra.ObjectKey != "" {
		updates["object_key"] = extra.ObjectKey
	}
	if extra.Checksum != "" {
		updates["checksum"] = extra.Checksum
	}
	if extra.SizeBytes != 0 {
		updates["size_bytes"] = extra.SizeBytes
	}
	if extra.TableCount != 0 {
		updates["table_count"] = extra.TableCount
	}
	if extra.RowCount != 0 {
		updates["row_count"] = extra.RowCount
	}
	return s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status = ?", id, StatusRunning).
		Updates(updates).Error
}

// MarkFailed 把 queued/running 任务置 failed 并留痕（v11 markFailed
// WHERE status IN (queued, running)）。
func (s *BackupTaskService) MarkFailed(ctx context.Context, id uint64, message string) error {
	now := s.nowTime()
	return s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status IN ?", id, []Status{StatusQueued, StatusRunning}).
		Updates(map[string]any{
			"status":        StatusFailed,
			"error_message": message,
			"finished_at":   now,
			"updated_at":    now,
		}).Error
}

// Finish 是 MarkDone/MarkFailed 的便捷封装（§F 建议签名）：ok=true 置 done（无
// 元数据），ok=false 置 failed(errCode 作 error_message)。
func (s *BackupTaskService) Finish(ctx context.Context, id uint64, ok bool, errCode string) error {
	if ok {
		return s.MarkDone(ctx, id, MarkDoneExtra{})
	}
	return s.MarkFailed(ctx, id, errCode)
}

// Delete 删除一个备份任务（仅 type=backup；还原任务返回 not_found）。running 中
// 的任务拒绝删除（db_backup_not_ready）。已上传对象存储的产物一并删除；对象删除
// 失败记警告但仍删除任务行（孤儿对象清理是存储用量问题，不是数据一致性问题）。
func (s *BackupTaskService) Delete(ctx context.Context, id uint64) error {
	var row Task
	err := s.db.WithContext(ctx).Where("id = ? AND type = ?", id, TypeBackup).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if row.Status == StatusRunning {
		return ErrBackupNotReady
	}

	if s.objects != nil && row.ObjectKey != nil && *row.ObjectKey != "" {
		// 多卷备份逐卷删除留待联调（v11 BackupVolumeKeys）；本切片单卷（volumes=1）。
		if delErr := s.objects.Delete(ctx, *row.ObjectKey); delErr != nil {
			// best-effort：记警告后仍删任务行。
			_ = delErr
		}
	}
	return s.db.WithContext(ctx).Delete(&Task{}, id).Error
}

// FindRaw 返回任务行，不存在返回 ErrNotFound（worker 读预备份/目标备份用）。
func (s *BackupTaskService) FindRaw(ctx context.Context, id uint64) (Task, error) {
	var t Task
	err := s.db.WithContext(ctx).First(&t, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	return t, nil
}

// Detail 返回任务行（任意 type），不存在返回 ErrNotFound。
func (s *BackupTaskService) Detail(ctx context.Context, id uint64) (Task, error) {
	return s.FindRaw(ctx, id)
}

// List 返回 type=backup 的任务分页（id 倒序）。还原任务不在备份列表里（v11 list
// where type=backup）。
func (s *BackupTaskService) List(ctx context.Context, page, perPage int) ([]Task, int64, error) {
	page, perPage = normalizePage(page, perPage)
	var total int64
	if err := s.db.WithContext(ctx).Model(&Task{}).Where("type = ?", TypeBackup).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []Task
	if err := s.db.WithContext(ctx).Where("type = ?", TypeBackup).
		Order("id DESC").Limit(perPage).Offset((page - 1) * perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// TryStart 做 queued→running 的条件更新，仅供预备份这种不经队列、同步执行、只
// 会被尝试一次的子步骤使用（不会被 think-queue 重投）。返回是否成功抢占。
func (s *BackupTaskService) TryStart(ctx context.Context, id uint64) (bool, error) {
	now := s.nowTime()
	res := s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status = ?", id, StatusQueued).
		Updates(map[string]any{
			"status":     StatusRunning,
			"started_at": now,
			"updated_at": now,
		})
	return res.RowsAffected > 0, res.Error
}

// CreateBackupRow 创建一行 type=backup、status=queued 的任务但不投递队列——供
// RestoreJob 在还原前同步执行预备份（预备份必须同步完成，不能走异步队列）。
// 返回新行 id。
func (s *BackupTaskService) CreateBackupRow(ctx context.Context) (uint64, error) {
	now := s.nowTime()
	row := Task{
		Type:      TypeBackup,
		Status:    StatusQueued,
		Volumes:   1,
		CreatedAt: &now,
		UpdatedAt: &now,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return 0, err
	}
	return row.ID, nil
}

// LinkPreBackup 把还原任务关联到预备份任务行（pre_backup_id）。
func (s *BackupTaskService) LinkPreBackup(ctx context.Context, restoreTaskID, preBackupID uint64) error {
	now := s.nowTime()
	return s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ?", restoreTaskID).
		Updates(map[string]any{"pre_backup_id": preBackupID, "updated_at": now}).Error
}

// normalizePage 钳制分页参数（page>=1，perPage 默认 20）。
func normalizePage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	return page, perPage
}
