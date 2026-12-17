// Package backup implements the D16 数据库备份/还原任务 slice：db_backup_task
// 状态机（queued→running→done|failed）、备份/还原登记与投递、还原前的校验和
// 二次确认与预备份、以及"备份安全重跑 / 还原绝不自动重跑"的重投分型。
//
// 备份产物不落节点本地磁盘（无状态铁律）：`object_key`/`checksum`/`size_bytes`
// 描述对象存储（RustFS）里的文件位置，接口只登记任务并返回任务 id，真正的
// 导出/还原由 worker（BackupJob/RestoreJob）异步执行。对象存储与队列投递均经
// 注入接口（ObjectStore / Enqueuer），本包不直接连 RustFS 或 Valkey；真实
// RustFS 与真实导出/还原执行器留待整合人接线（待联调）。
//
// 权限边界：`database.backup` 与 `database.restore` 是两个独立权限点，还原
// 不与备份共用。权限校验在 HTTP 适配层（路由中间件）完成，本服务层不持有
// 管理员身份、不做 Casbin 判定——这是 v11 Database 控制器与 BackupTaskService
// 的分工（控制器校验权限、Service 只做业务）。因此本包不接 permission 点，
// 由整合人在路由挂载时施加 `database.restore`（还原）与
// `database.backup`（备份）两个独立权限。
//
// v11 参照：app/common/service/database/BackupTaskService.php、
// app/common/job/Db/BackupJob.php、app/common/job/Db/RestoreJob.php、
// database/migrations/20260918001201_create_db_backup_task_table.php 及
// 后续 ALTER（volumes / tables）。状态机与重投分型见 domains/16-jobs.md §C。
package backup

import (
	"encoding/json"
	"time"
)

// 队列名（v11 QueueRegistry：db.backup / db.restore 同属 queue-db 角色，
// retry_after=3600 的独立 db 连接）。task.Registry 已登记这两个名字（G06 正
// 向防线），本包是其 D16 消费者。
const (
	// QueueBackup 是备份任务的队列名（投递 BackupJob）。
	QueueBackup = "db.backup"
	// QueueRestore 是还原任务的队列名（投递 RestoreJob）。
	QueueRestore = "db.restore"
)

// TaskType 是任务类型：备份与还原共用同一张 db_backup_task 表，type 区分。
type TaskType int8

const (
	// TypeBackup 是备份任务（type=0）。
	TypeBackup TaskType = 0
	// TypeRestore 是还原任务（type=1，本身不产生新备份，但先触发预备份）。
	TypeRestore TaskType = 1
)

// String 返回任务类型的稳定名。
func (t TaskType) String() string {
	switch t {
	case TypeBackup:
		return "backup"
	case TypeRestore:
		return "restore"
	default:
		return "unknown"
	}
}

// Status 是任务生命周期状态，整数编码对齐 v11：0=queued 1=running 2=done
// 3=failed。
type Status int8

const (
	// StatusQueued 是 0：已登记，等待队列消费。
	StatusQueued Status = 0
	// StatusRunning 是 1：worker 正在处理。
	StatusRunning Status = 1
	// StatusDone 是 2：成功。
	StatusDone Status = 2
	// StatusFailed 是 3：失败（error_message 留痕）。
	StatusFailed Status = 3
)

// String 返回状态稳定名。
func (s Status) String() string {
	switch s {
	case StatusQueued:
		return "queued"
	case StatusRunning:
		return "running"
	case StatusDone:
		return "done"
	case StatusFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// ClaimOutcome 是 Claim 的三态裁决结果（v11 ClaimOutcome 枚举）。备份/还原
// 出队时任何 attempts 取值都必须先经过这道裁决，不能只在首次投递时检查状态。
type ClaimOutcome int8

const (
	// ClaimedFresh：任务原本是 queued，本次投递成功转成 running，正常执行。
	ClaimedFresh ClaimOutcome = iota
	// RecoveredFromCrash：任务已经是 running——上一次执行异常终止（worker
	// 被杀/重启，既没 delete 也没 release），本次是 retry_after 到期后的重投。
	// 备份安全重来一遍；还原绝不自动重跑（半途还原可能已改数据）。
	RecoveredFromCrash
	// AlreadyFinished：任务已经 done/failed，或行不存在，无需处理。
	AlreadyFinished
)

// RecoverPolicy 是 RecoveredFromCrash 后的处置策略，由任务类型决定
// （backup→Rerun，restore→Fail）。
type RecoverPolicy int8

const (
	// RecoverRerun：崩溃可安全重跑（备份覆盖写幂等）。
	RecoverRerun RecoverPolicy = iota
	// RecoverFail：半途执行可能已改数据，绝不自动重跑，直接判失败交人工。
	RecoverFail
)

// recoverPolicy 返回任务类型的重投策略：备份可安全重来，还原绝不自动重跑。
func (t TaskType) recoverPolicy() RecoverPolicy {
	if t == TypeBackup {
		return RecoverRerun
	}
	return RecoverFail
}

// Task 是 db_backup_task 的一行。备份与还原共用同一张状态机表。
type Task struct {
	ID             uint64     `gorm:"column:id;primaryKey;autoIncrement"`
	Type           TaskType   `gorm:"column:type;not null;default:0"`
	Tables         *string    `gorm:"column:tables;type:text"`
	Status         Status     `gorm:"column:status;not null;default:0"`
	SourceBackupID *uint64    `gorm:"column:source_backup_id"`
	PreBackupID    *uint64    `gorm:"column:pre_backup_id"`
	ObjectKey      *string    `gorm:"column:object_key;size:255"`
	Volumes        uint32     `gorm:"column:volumes;not null;default:1"`
	SizeBytes      *uint64    `gorm:"column:size_bytes"`
	Checksum       *string    `gorm:"column:checksum;size:64"`
	TableCount     *uint32    `gorm:"column:table_count"`
	RowCount       *uint64    `gorm:"column:row_count"`
	ErrorMessage   *string    `gorm:"column:error_message;type:text"`
	CreatedAt      *time.Time `gorm:"column:created_at"`
	UpdatedAt      *time.Time `gorm:"column:updated_at"`
	StartedAt      *time.Time `gorm:"column:started_at"`
	FinishedAt     *time.Time `gorm:"column:finished_at"`
}

// TableName 钉住 db_backup_task 表名。
func (Task) TableName() string { return "db_backup_task" }

// decodeTables 把 tables 列的 JSON 数组解成 []string；NULL 或空串返回 nil
// （NULL=全部可备份表，v11 issue #835 语义）。
func (t Task) decodeTables() []string {
	if t.Tables == nil || *t.Tables == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(*t.Tables), &out); err != nil {
		return nil
	}
	return out
}

// ObjectRef 描述对象存储里的一份备份产物（v11 object_key/size_bytes/checksum）。
type ObjectRef struct {
	ObjectKey string
	Checksum  string
	SizeBytes int64
}

// MarkDoneExtra 是 MarkDone 记录的备份产物元数据（v11 markDone 的 $extra）。
type MarkDoneExtra struct {
	ObjectKey  string
	Checksum   string
	SizeBytes  int64
	TableCount uint32
	RowCount   uint64
}

// DedupeStrings 去重并保序。它是 RegisterBackup 对 tables 参数的规整（v11
// array_values(array_unique(...))）。
func DedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func strPtr(s string) *string { return &s }
