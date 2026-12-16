// Package schedule 的版本化迁移切片：schedule_lock / schedule_run 两张表及其
// 锁行播种。它们由 F00 版本账本（service/schema/versionledger）显式 DDL 管理，
// 不经 GORM AutoMigrate——与 service/schema/openapp、service/schema/adminbootstrap
// 同一套账本理由：AutoMigrate 无版本账本、不可回滚，且会漂移出 v11 结构。
//
// DDL 结构对齐 v11 database/migrations/20260918001301_create_schedule_tables.php
// （两张表 + 按 ScheduleRegistry::keys() 逐一播种 schedule_lock 初始行），并把
// 后续的 `enabled` ALTER（20261007039501_add_enabled_to_schedule_lock_table.php）
// 按 16-jobs.md「H 节合并 ALTER」直接并入建表 DDL。播种采用 INSERT IGNORE（
// schedule_key 是主键，重放幂等）。
//
// 版本号：v11 的 Phinx 版本 20260918001301 早于本账本已应用的 open_app
// （20260920000101）与 adminbootstrap（20260921xxxxxx），而 versionledger 要求
// 严格升序；因此 Go 侧使用延续版本 20260922000101（仅账本排序用途，不改变 v11
// 结构对照）。
//
// 整合人（initialize/schema_migration.go 的 businessMigrations）把 Migrations()
// 追加到 open_app / adminbootstrap 之后；本包只提供切片，不自行应用。
package schedule

import (
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// ScheduleTablesVersion 是 schedule_lock / schedule_run 的账本版本。它必须是
// businessMigrations 有序列表中的下一版（严格大于 open_app 20260920000101、
// admin_audit 20260921000101、username UK 20260921000102）。
const ScheduleTablesVersion = 20260922000101

const scheduleTablesName = "create_schedule_tables"

// scheduleRunUp 是 schedule_run 的 MySQL 8.4 DDL，结构对齐 v11
// 20260918001301_create_schedule_tables.php：id 自增主键、schedule_key、
// trigger_type（默认 manual）、status（默认 running，running/success/failed）、
// admin_id（可空）、started_at、finished_at（可空）、output（可空）、
// created_at/updated_at（可空），并带 (schedule_key, id) 复合索引 idx_key_id。
var scheduleRunUp = []string{
	`CREATE TABLE IF NOT EXISTS schedule_run (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '执行记录 ID',
  schedule_key VARCHAR(64) NOT NULL COMMENT '任务 key -> ScheduleRegistry 登记的 key',
  trigger_type VARCHAR(16) NOT NULL DEFAULT 'manual' COMMENT '触发方式 manual=后台手动触发 scheduled=scheduler 定时触发',
  status VARCHAR(16) NOT NULL DEFAULT 'running' COMMENT '执行状态 running/success/failed',
  admin_id INT UNSIGNED NULL DEFAULT NULL COMMENT '触发的管理员 -> sys_users.id',
  started_at DATETIME NOT NULL COMMENT '开始时间',
  finished_at DATETIME NULL DEFAULT NULL COMMENT '结束时间，running 状态下为 null',
  output TEXT NULL DEFAULT NULL COMMENT '命令输出摘要或错误信息',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',
  PRIMARY KEY (id),
  KEY idx_key_id (schedule_key, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='定时任务手动触发的执行历史'`,
}

// scheduleLockUp 是 schedule_lock 的 MySQL 8.4 DDL：schedule_key 主键、status
// （默认 idle）、current_run_id（可空，指向 running 的 schedule_run.id）、
// enabled（tinyint unsigned 默认 1，仅 toggleable 任务读写，已合并 v11
// 20261007039501 的 ALTER）、updated_at（可空）。
var scheduleLockUp = []string{
	`CREATE TABLE IF NOT EXISTS schedule_lock (
  schedule_key VARCHAR(64) NOT NULL COMMENT '任务 key -> ScheduleRegistry 登记的 key',
  status VARCHAR(16) NOT NULL DEFAULT 'idle' COMMENT '锁状态 idle/running',
  current_run_id BIGINT UNSIGNED NULL DEFAULT NULL COMMENT '当前 running 时对应的 schedule_run.id',
  enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '是否启用 1=启用 0=停用（仅 toggleable 任务读写）',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',
  PRIMARY KEY (schedule_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='定时任务并发触发锁（每个注册表 key 一行）'`,
}

// scheduleLockSeedUp 构建按注册表播种 schedule_lock 初始行的幂等语句：每个
// DefaultRegistry key 一行，status 恒 idle。v11 用 ScheduleRegistry::keys() 动态
// 播种（见 20260918001301 与 seed_dashboard_schedule_lock 的「存在性检查」教训），
// 这里同构：INSERT IGNORE 以 schedule_key 主键去重，重放不撞主键。key 全部来自
// 本包 defaultEntries 的编译期字面量（[a-z_]+），无用户输入，不需转义。
func scheduleLockSeedUp() []string {
	keys := DefaultRegistry().Keys()
	values := make([]string, 0, len(keys))
	for _, k := range keys {
		values = append(values, fmt.Sprintf("('%s', 'idle', NULL, 1, NOW())", k))
	}
	return []string{
		"INSERT IGNORE INTO schedule_lock (schedule_key, status, current_run_id, enabled, updated_at) VALUES " +
			strings.Join(values, ", "),
	}
}

// scheduleTablesUp 是整份迁移的 Up 语句：先建两张表，再播种锁行（单连接内串行
// 执行，见 initialize.runSchemaMigrations 的 db.Connection 固定单连接说明）。
func scheduleTablesUp() []string {
	up := make([]string, 0, 3)
	up = append(up, scheduleRunUp...)
	up = append(up, scheduleLockUp...)
	up = append(up, scheduleLockSeedUp()...)
	return up
}

// scheduleTablesDown 撤销整份迁移：DROP 两张表（可回滚）。
var scheduleTablesDown = []string{
	`DROP TABLE IF EXISTS schedule_lock`,
	`DROP TABLE IF EXISTS schedule_run`,
}

// Migrations 返回 D16 schedule 的版本化迁移（单一版本，建两张表 + 播种锁行），
// 升序排在 open_app / adminbootstrap 之后。整合人把结果追加进有序列表并用
// versionledger.Service.Up 应用；表由显式 DDL 创建，绝不 AutoMigrate。
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: ScheduleTablesVersion,
			Name:    scheduleTablesName,
			Up:      scheduleTablesUp(),
			Down:    scheduleTablesDown,
		},
	}
}
