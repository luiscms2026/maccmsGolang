// Package user_profile implements the D08 member schema slice for the
// user_profile table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service.
//
// user_profile is the 「用户画像」 table written by the D08 profile-calc job
// (server/service/jobs/user-profile-calc, v11
// app/common/service/UserProfileCalcService.php — `php think user:profile-calc`)
// and read by the D04 recommendation path
// (server/service/search/recommend's GormRepository reads
// user_profile.prefer_types for the logged-in profile-based Top-N). Both
// consumers bind against this table but deliberately do not create it: the F00
// version ledger owns the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, sign, actor
// and access_log — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the `user_profile` block of v11
// database/migrations/20260910000008_create_user_tables.php:87-99 structurally
// (columns, types, widths, defaults, PK user_id, KEY idx_activity, InnoDB /
// utf8mb4_0900_ai_ci). There are no subsequent ALTERs for this table — the
// single CREATE TABLE already produces the final v11 shape (domains/08-member.md
// §B: user_profile 行「保持业务语义，需核增量」，本表无增量).
//
// v11 事实（不改变本 DDL）：
//   - user_id 是 INT UNSIGNED 主键，无 AUTO_INCREMENT、无代理键（v10 代理键
//     取消，user_id 直接做主键），一对一到 user.id。
//   - prefer_types / prefer_tags 是 JSON NULL（Top-N 偏好列表，空/NULL 表示
//     无画像；recommend 读 prefer_types 时 NULL 或非数组回落热门榜）。
//   - avg_completion_rate DECIMAL(5,4) NOT NULL DEFAULT 0.0000（平均完播率
//     0-1，由 member/profile 的 AvgCompletionRate 计算，round 4 位）；
//     pay_amount_window DECIMAL(10,2) NOT NULL DEFAULT 0.00（窗口消费金额）。
//   - watch_cnt_window INT UNSIGNED NOT NULL DEFAULT 0（统计窗口播放次数）。
//   - activity_level TINYINT（有符号）NOT NULL DEFAULT 0（0沉睡 1低 2中 3高）。
//     注意：v11 该列是 `tinyinteger` 且未声明 `signed => false`，所以是
//     **有符号** TINYINT，与其它 unsigned 计数列不同（Phinx 会生成
//     tinyint(4)，但显示宽度在 MySQL 8.4 已弃用，签名/无符号才是结构语义）。
//   - last_active_at DATETIME NULL、calc_date DATE NULL（本行的计算日期）、
//     created_at / updated_at DATETIME NULL（首次生成/最近重算时间）。
//   - 无软删除、无唯一键（除主键 user_id）、不加外键（与全仓库既有风格一致）。
//
// 版本唯一性：本迁移文件（20260910000008）还创建 user_group / user /
// user_group_map / user_record / user_access_log / user_follow / user_pm /
// visit。user 是主表并占用该文件版本号 20260910000008；本包只供应 user_profile
// 单表，不得复用 20260910000008。像 service/schema/actor_i18n（20260925000106）
// 与 service/schema/user_access_log 那样，本包使用 strictly-greater 的纯排序
// 续号（当前业务迁移头 20261016118102 之后）。因为 wave-13 表切片并行开发，
// 兄弟切片可能取到撞号版本，整合人在串行装配时重编号以保持严格升序，不改本
// DDL。整合人拥有最终串行编号。
//
// Reentrancy: MySQL DDL is not transactional. The single Up statement is
// therefore reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package user_profile

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the user_profile table. It does NOT mirror
// the v11 migration number 20260910000008 — that number is claimed by the
// namesake `user` table (server/service/schema/user) and, being a backward
// gap-fill relative to the already-applied head, would be rejected by
// versionledger anyway. It is a continuation number (head + 1) strictly after
// every version already wired into initialize.businessMigrations() (actor
// 20260910000007 → open_app 20260920000101 → adminbootstrap 20260921000101/02
// → alert_event 20260921000302 → access_log 20260921000501 → schedule
// 20260922000101 → buffer_flush_log 20260922000102 → sign 20260925000101/02/03
// → update 20260925000104 → annex 20260925000105 → actor_i18n 20260925000106 →
// annex_tool_task 20260925000110 → annex_tool_task_row 20260925000111 →
// annex_tool_execution 20260925000112 → alert_rule 20261010074701 → ai_thread
// 20261015117801 → ai_response_feedback 20261016118102).
//
// Because the wave-13 table slices are developed in parallel, a sibling slice
// (user_group / user_group_map / user_record / user_access_log / user_follow /
// user_pm / visit / user_oauth) may pick a colliding version; the integrator
// renumbers to keep the strict ascending order without changing this DDL.
// Cross-reference to v11 is by table shape and migration name, not by ledger
// version number.
const Version = 20261016118103

// migrationName mirrors the v11 migration class name (CreateUserTables),
// narrowed to this slice's single table.
const migrationName = "create_user_profile_table"

// userProfileUp is the MySQL 8.4 DDL for user_profile, structurally identical
// to the user_profile block of v11
// database/migrations/20260910000008_create_user_tables.php:87-99:
//
//	PK user_id (unsigned int, NO auto-increment — surrogate key dropped)
//	prefer_types JSON null          ([{type_id,w}] Top-N)
//	prefer_tags JSON null           (偏好标签 Top-N)
//	avg_completion_rate DECIMAL(5,4) not null default 0.0000
//	watch_cnt_window INT UNSIGNED not null default 0
//	pay_amount_window DECIMAL(10,2) not null default 0.00
//	activity_level TINYINT not null default 0   (signed: 0沉睡 1低 2中 3高)
//	last_active_at DATETIME null
//	calc_date DATE null             (本行的计算日期)
//	created_at DATETIME null        (首次生成时间)
//	updated_at DATETIME null        (最近重算时间)
//	KEY idx_activity (activity_level)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. No deleted_at, no unique key
// (beyond the PK), no foreign keys.
var userProfileUp = []string{
	`CREATE TABLE IF NOT EXISTS user_profile (
  user_id INT UNSIGNED NOT NULL COMMENT '会员 ID -> user.id（本表主键）',
  prefer_types JSON NULL DEFAULT NULL COMMENT '[{type_id,w}] Top-N',
  prefer_tags JSON NULL DEFAULT NULL COMMENT '偏好标签 Top-N',
  avg_completion_rate DECIMAL(5,4) NOT NULL DEFAULT 0.0000 COMMENT '平均完播率 0-1',
  watch_cnt_window INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '统计窗口内播放次数',
  pay_amount_window DECIMAL(10,2) NOT NULL DEFAULT 0.00 COMMENT '统计窗口内消费金额',
  activity_level TINYINT NOT NULL DEFAULT 0 COMMENT '0沉睡 1低 2中 3高',
  last_active_at DATETIME NULL DEFAULT NULL COMMENT '最后活跃时间',
  calc_date DATE NULL DEFAULT NULL COMMENT '本行的计算日期',
  created_at DATETIME NULL DEFAULT NULL COMMENT '首次生成时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最近重算时间',
  PRIMARY KEY (user_id),
  KEY idx_activity (activity_level)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='用户画像（v10 代理键去掉，user_id 直接做主键）'`,
}

// userProfileDown undoes the user_profile table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var userProfileDown = []string{
	`DROP TABLE IF EXISTS user_profile`,
}

// Migrations returns the D08 user_profile migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      userProfileUp,
			Down:    userProfileDown,
		},
	}
}
