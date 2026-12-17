// Package customschedule 的版本化迁移切片：custom_schedule_task 表及其
// 唯一索引/到期扫描索引。它由 F00 版本账本（service/schema/versionledger）显式
// DDL 管理，不经 GORM AutoMigrate——与 schedule / bufferflush / openapp /
// adminbootstrap 同一套账本理由：AutoMigrate 无版本账本、不可回滚，且会漂移出
// v11 结构。
//
// DDL 结构对齐 v11 database/migrations/20260924000801_create_custom_schedule_task_table.php
// 与 20261001018001_add_claim_seq_to_custom_schedule_task_table.php，并把 claim_seq
// 的 ALTER 按 16-jobs.md「H 节合并 ALTER」直接并入建表 DDL（claim_seq 认领版本号，
// 每次认领 +1，区分同一秒内的多次认领，issue #18）。
//
// 版本号：v11 的 Phinx 版本 20260924000801 / 20261001018001 晚于本账本已应用的
// buffer_flush_log（20260922000102）；Go 侧使用延续版本 20260924000101（仅账本
// 排序用途，不改变 v11 结构对照）。
//
// 整合人（initialize/schema_migration.go 的 businessMigrations）把 Migrations()
// 追加到 schedule / bufferflush 之后；本包只提供切片，不自行应用。
package customschedule

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// CustomScheduleTaskTablesVersion 是 custom_schedule_task 的账本版本。它必须是
// businessMigrations 有序列表中的下一版（严格大于 buffer_flush_log 20260922000102）。
const CustomScheduleTaskTablesVersion = 20260924000101

const customScheduleTaskTablesName = "create_custom_schedule_task_table"

// customScheduleTaskUp 是 custom_schedule_task 的 MySQL 8.4 DDL，结构对齐 v11
// 20260924000801 + 20261001018001（claim_seq 合并进建表）。唯一索引 uk_name 落实
// name 唯一（422 custom_schedule_task_name_duplicate）；idx_due(status,next_run_at)
// 供分发器按 status=1 AND next_run_at<=now() 扫描；idx_action_type 供列表过滤。
var customScheduleTaskUp = []string{
	`CREATE TABLE IF NOT EXISTS custom_schedule_task (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  name VARCHAR(64) NOT NULL COMMENT '站长自定义任务名（唯一）',
  description VARCHAR(255) NOT NULL DEFAULT '' COMMENT '备注',
  action_type VARCHAR(32) NOT NULL COMMENT '白名单动作类型 key，见 CustomScheduleActionRegistry',
  param JSON NOT NULL COMMENT '该 action_type 专属参数，经 assertParam 校验规范化后落库',
  schedule_type VARCHAR(16) NOT NULL COMMENT 'interval 或 weekly_hourly',
  interval_sec INT UNSIGNED NULL DEFAULT NULL COMMENT 'schedule_type=interval 时必填，1~2592000 秒',
  weeks VARCHAR(20) NULL DEFAULT NULL COMMENT 'schedule_type=weekly_hourly 时必填，CSV 元素 0-6（0=周日）',
  hours VARCHAR(100) NULL DEFAULT NULL COMMENT 'schedule_type=weekly_hourly 时必填，CSV 元素 00-23',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '0=停用 1=启用',
  last_run_at DATETIME NULL DEFAULT NULL COMMENT '最近一次被认领/派发的时间',
  last_status VARCHAR(16) NULL DEFAULT NULL COMMENT 'null=从未执行/success/failed',
  last_error VARCHAR(500) NULL DEFAULT NULL COMMENT '最近一次失败的错误信息',
  next_run_at DATETIME NOT NULL COMMENT '下一次到期时间，兼作乐观并发保护的版本字段',
  claim_seq BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '认领版本号，每次认领 +1',
  created_by INT UNSIGNED NOT NULL COMMENT '创建该任务的管理员 id',
  created_at DATETIME NOT NULL COMMENT '创建时间',
  updated_at DATETIME NOT NULL COMMENT '最后更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_name (name),
  KEY idx_due (status, next_run_at),
  KEY idx_action_type (action_type)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='站长自定义定时任务（阶段19）'`,
}

// customScheduleTaskDown 撤销整份迁移：DROP 表（可回滚）。
var customScheduleTaskDown = []string{
	`DROP TABLE IF EXISTS custom_schedule_task`,
}

// Migrations 返回 D16 custom-schedule-task 的版本化迁移（单一版本，建一张表），
// 升序排在 schedule / bufferflush 之后。整合人把结果追加进有序列表并用
// versionledger.Service.Up 应用；表由显式 DDL 创建，绝不 AutoMigrate。
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: CustomScheduleTaskTablesVersion,
			Name:    customScheduleTaskTablesName,
			Up:      customScheduleTaskUp,
			Down:    customScheduleTaskDown,
		},
	}
}
