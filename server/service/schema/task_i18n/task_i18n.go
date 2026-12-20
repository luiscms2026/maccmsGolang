// Package task_i18n implements the D18 schema slice for the single
// `task_i18n` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as the sibling
// service/schema/sign, service/schema/actor_i18n and
// service/schema/ai_response_feedback slices — the F00 version ledger owns the
// full business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back,
// and would silently drift the table away from the v11 shape.
//
// v11 source: the CREATE lives in
// database/migrations/20261001000301_add_missing_content_i18n_storage.php
// (the task_i18n block, lines 18-26). That migration also appends an `extend`
// JSON column to type_i18n, which is D03 catalog territory — this slice owns
// only the task_i18n table, the D18 half of that file. The table is the
// translation store for the D18 `task` table (任务定义, created by
// database/migrations/20260910000009_create_points_trade_tables.php:60); the
// two translatable task fields are name / description (v11
// TaskService::I18N_FIELDS = ['name', 'description'], issue #823), with
// name width 100 and description width 255 (v11 I18N_MAX_LENGTH_OVERRIDES).
//
// v11 facts preserved:
//   - composite PRIMARY KEY (task_id, lang): one translation row per task per
//     language (the GORM write path in service/points/taskadmin/admin_gorm.go
//     upserts on exactly this key);
//   - name VARCHAR(100) / description VARCHAR(255), both NOT NULL with an
//     empty-string default;
//   - status TINYINT UNSIGNED default 0 (0=机翻未校对 / 1=人工已校对),
//     source VARCHAR(10) default 'manual' (manual=人工 / mt=机器翻译);
//   - updated_at DATETIME NULL;
//   - no foreign key and no secondary index — the only key is the composite
//     primary key (v11 has no FK on task_i18n and no extra index).
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package task_i18n

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (the current head is ai_response_feedback 20261016118102).
//
// The v11 migration is 20261001000301, which sorts below the wired head, so —
// like service/schema/actor_i18n and service/schema/ai_response_feedback —
// this slice uses a strictly-greater ledger-ordering-only version. It does not
// change the v11 structural correspondence documented above, and the
// integrator owns the final serial numbering (编号保留给整合人).
const Version = 20261016118103

const migrationName = "create_task_i18n"

// taskI18nTableUp is the MySQL 8.4 DDL for `task_i18n`, the exact v11 shape
// from 20261001000301. Composite PK (task_id, lang); no foreign key and no
// secondary index.
var taskI18nTableUp = []string{
	`CREATE TABLE IF NOT EXISTS task_i18n (
  task_id INT UNSIGNED NOT NULL COMMENT '任务 ID -> task.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '该语言下的任务名称',
  description VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的任务说明',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '译文状态 0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  PRIMARY KEY (task_id, lang)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='任务译文'`,
}

// taskI18nTableDown undoes task_i18n (reversible).
var taskI18nTableDown = []string{
	`DROP TABLE IF EXISTS task_i18n`,
}

// Migrations returns the D18 task_i18n schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      taskI18nTableUp,
			Down:    taskI18nTableDown,
		},
	}
}
