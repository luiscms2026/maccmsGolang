// Package user_record implements the D08 member schema slice for the
// user_record table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service.
//
// user_record is the 「用户内容行为记录」 table written and read by the D08
// member record services (server/service/member/recordwrite 写路径,
// server/service/member/recordread / records 读路径, api/v1/member/records
// 前台端点, api/v1/cmsadmin/user-records 后台端点) and read by the D11 social
// dynamic feed and several content/plugin services. Every consumer binds
// against this table by its v11 column set but deliberately does not create it:
// the F00 version ledger owns the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, sign, actor,
// access_log and user_profile — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back,
// and would silently drift the table away from the v11 shape.
//
// The DDL mirrors the `user_record` block of v11
// database/migrations/20260910000008_create_user_tables.php:102 structurally
// (columns, types, widths, defaults, PK id, UNIQUE KEY uk_user_obj, KEY
// idx_user_list / idx_obj, InnoDB / utf8mb4_0900_ai_ci), with the later
// comment-only ALTER 20260913000001_fix_user_record_type_points_comments.php
// merged in — the single CREATE TABLE therefore produces the final v11 shape
// (the ALTER changes only the `type` / `points` column comments, no column
// definition, no index, no data):
//
//   - type 注释修正为权威口径「1浏览/付费解锁 2收藏 3想看 4播放(含章节阅读
//     进度) 5下载 6顶踩 7评分（1-5 沿用 v10 ulog_type，6/7 为 v11 新增）」。
//     原迁移注释「1收藏 2播放记录 3评分 4想看」是错的，与代码常量不一致。
//   - points 注释修正为「含义随 type：1=消耗/获得的积分 6=顶踩标记（当前
//     unsigned，暂只能 0/1 表示，未支持 -1 表示踩）7=评分分值」——points 语义
//     随 type 重载（作者裁定否决新增列方案）。
//
// v11 事实（不改变本 DDL）：
//   - id BIGINT UNSIGNED AUTO_INCREMENT 主键（记录 ID）。
//   - user_id INT UNSIGNED DEFAULT 0（会员 ID；0 仅在历史/风控行出现，前台
//     写路径恒有 user_id>0）。
//   - mid TINYINT UNSIGNED：模块 1=vod 2=art 3=topic 8=actor 9=role
//     11=website 12=manga（v11 MID_VOD..MID_MANGA）。
//   - type TINYINT UNSIGNED DEFAULT 1：1 浏览 / 2 收藏 / 3 想看 / 4 播放
//     (含章节阅读进度) / 5 下载 / 6 顶踩 / 7 评分（1-5 沿用 v10 ulog_type，
//     6/7 为 v11 新增）。
//   - sid TINYINT UNSIGNED（播放线路序号，下标 0 起）；nid SMALLINT UNSIGNED
//     （集/章序号，下标 0 起）。收藏/想看在写入时强制归零（v11 语义）。
//   - position/duration INT UNSIGNED（已观看秒数 / 内容总时长秒）；
//     position>duration 时写入前被服务层夹到 duration（recordwrite 的职责，
//     本 DDL 不承担）。
//   - touch BIGINT UNSIGNED（最近到访微秒序号，单调不减：服务层用
//     GREATEST(new, old+1) 保证同一微秒两次写入也前进）。
//   - UNIQUE KEY uk_user_obj(user_id, mid, type, rid, sid, nid) 是 G05「同一
//     对象键连续两次仅一行」的兜底约束：recordwrite 的 GORM 适配器用单条
//     INSERT ... ON DUPLICATE KEY UPDATE 原子 upsert，撞键即折叠为一行。
//   - 无软删除（v11 无 deleted_at，后台批量删除为物理 DELETE WHERE id IN）。
//   - 不加外键（与全仓库既有风格一致）。
//
// 版本唯一性：本迁移文件（20260910000008）还创建 user_group / user /
// user_group_map / user_profile / user_access_log / user_follow / user_pm /
// visit。user 是主表并占用该文件版本号 20260910000008（namesake，同 actor
// 切片认领 20260910000007 的口径）；本包只供应 user_record 单表，不得复用
// 20260910000008，也不得机械地取 sibling+1（20260910000009 已是 points/trade
// 迁移文件 20260910000009 的版本，会撞号）。本包使用 strictly-greater 的纯
// 排序续号（当前业务迁移头 20261016118102 之后）。因为 wave-13 表切片并行
// 开发，兄弟切片可能取到撞号版本，整合人在串行装配时重编号以保持严格升序，
// 不改本 DDL。整合人拥有最终串行编号。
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
package user_record

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the user_record table. It does NOT mirror
// the v11 migration number 20260910000008 — that number is claimed by the
// namesake `user` table (server/service/schema/user) and, being a backward
// gap-fill relative to the already-applied head, would be rejected by
// versionledger anyway. It is a continuation number strictly after every
// version already wired into initialize.businessMigrations() (actor
// 20260910000007 → open_app 20260920000101 → adminbootstrap 20260921000101/02
// → alert_event 20260921000302 → access_log 20260921000501 → schedule
// 20260922000101 → buffer_flush_log 20260922000102 → sign 20260925000101/02/03
// → update 20260925000104 → annex 20260925000105 → actor_i18n 20260925000106 →
// annex_tool_task 20260925000110 → annex_tool_task_row 20260925000111 →
// annex_tool_execution 20260925000112 → alert_rule 20261010074701 → ai_thread
// 20261015117801 → ai_response_feedback 20261016118102).
//
// Because the wave-13 table slices are developed in parallel, a sibling slice
// (user_group / user_group_map / user_profile / user_access_log / user_follow /
// user_pm / visit / user_oauth) may pick a colliding version; the integrator
// renumbers to keep the strict ascending order without changing this DDL.
// Cross-reference to v11 is by table shape and migration name, not by ledger
// version number.
const Version = 20261016118107

// migrationName mirrors the v11 migration class name (CreateUserTables),
// narrowed to this slice's single table.
const migrationName = "create_user_record_table"

// userRecordUp is the MySQL 8.4 DDL for user_record, structurally identical to
// the user_record block of v11
// database/migrations/20260910000008_create_user_tables.php:102 with the
// 20260913000001 comment-only ALTER merged (type/points comments updated):
//
//	PK id (unsigned bigint auto-increment)
//	user_id INT UNSIGNED not null default 0
//	mid TINYINT UNSIGNED not null default 0   (1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga)
//	type TINYINT UNSIGNED not null default 1  (1浏览 2收藏 3想看 4播放 5下载 6顶踩 7评分)
//	rid INT UNSIGNED not null default 0       (内容 ID，含义随 mid)
//	sid TINYINT UNSIGNED not null default 0   (播放线路序号，下标 0 起)
//	nid SMALLINT UNSIGNED not null default 0  (集/章序号，下标 0 起)
//	points SMALLINT UNSIGNED not null default 0 (含义随 type 重载)
//	position INT UNSIGNED not null default 0  (已观看秒数)
//	duration INT UNSIGNED not null default 0  (内容总时长秒)
//	touch BIGINT UNSIGNED not null default 0  (最近到访微秒序号，单调不减)
//	created_at DATETIME null                  (最近一次发生时间)
//	UNIQUE KEY uk_user_obj (user_id, mid, type, rid, sid, nid)
//	KEY idx_user_list (user_id, mid, type, created_at)
//	KEY idx_obj (mid, rid, type)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. No deleted_at, no foreign keys.
var userRecordUp = []string{
	`CREATE TABLE IF NOT EXISTS user_record (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '记录 ID',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID',
  mid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '模块 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga',
  type TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '1浏览/付费解锁 2收藏 3想看 4播放(含章节阅读进度) 5下载 6顶踩 7评分（1-5 沿用 v10 ulog_type，6/7 为 v11 新增）',
  rid INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '内容 ID（含义随 mid）',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '播放线路序号，与 v10 vod_sid 一致（下标 0 起）',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '集/章序号，与 v10 vod_nid 一致（下标 0 起）',
  points SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '含义随 type：1=消耗/获得的积分 6=顶踩标记（当前 unsigned，暂只能 0/1 表示，未支持 -1 表示踩）7=评分分值',
  position INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已观看秒数（v10 ulog_point）',
  duration INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '内容总时长（秒）',
  touch BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最近到访微秒序号',
  created_at DATETIME NULL DEFAULT NULL COMMENT '最近一次发生时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_user_obj (user_id, mid, type, rid, sid, nid),
  KEY idx_user_list (user_id, mid, type, created_at),
  KEY idx_obj (mid, rid, type)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='用户内容行为记录：收藏/播放历史/评分（v10 mac_ulog）'`,
}

// userRecordDown undoes the user_record table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var userRecordDown = []string{
	`DROP TABLE IF EXISTS user_record`,
}

// Migrations returns the D08 user_record migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      userRecordUp,
			Down:    userRecordDown,
		},
	}
}
