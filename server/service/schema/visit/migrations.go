// Package visit implements the D15 ops schema slice for the `visit` table: an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service.
//
// visit is the 「来路访问记录」 table read and bulk-deleted by the D15 admin
// list (server/service/ops/… admin Visit list/destroy, routes GET /admin/visits
// and DELETE /admin/visits with visit.read / visit.delete permissions) and
// appended by the runtime referrer-visit write path (v11 VisitRecordService,
// issue #733 — the invite-visit and website-referrer counters share this table).
// The Go consumers bind against this table by its v11 column set but
// deliberately do not create it: the F00 version ledger owns the table
// lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/access_log, user_record,
// openapp and sign — the F00 version ledger owns the full business-table
// lifecycle (apply in ascending version order, record each version in
// schema_migrations, reject duplicate/out-of-order versions, roll back the
// head). GORM AutoMigrate has no version ledger, cannot roll back, and would
// silently drift the table away from the v11 shape.
//
// The DDL mirrors the `visit` block of v11
// database/migrations/20260910000008_create_user_tables.php:165 structurally
// (columns, types, widths, defaults, PK id, KEY idx_user / idx_created,
// InnoDB / utf8mb4_0900_ai_ci). There is NO later ALTER on `visit`
// (table-owners.tsv row 15 flags 「需核增量」; the increment check found no
// subsequent migration touching this table — the 202610* files that mention
// "visit" only touch stat_* / analytics_* visitor_id columns), so the single
// CREATE TABLE already produces the final v11 shape.
//
// # v11 facts reproduced
//
//   - id BIGINT UNSIGNED AUTO_INCREMENT primary key (v11 biginteger
//     identity => true, signed => false).
//   - user_id INT UNSIGNED NOT NULL DEFAULT 0 (会员 ID；0 = 游客).
//   - ip VARCHAR(45) NOT NULL DEFAULT 空串 (来源 IP，IPv4/IPv6；写路径按 45
//     截断，见 VisitRecordService::record)。
//   - referer VARCHAR(255) NOT NULL DEFAULT 空串 (v10 visit_ly 列重命名；
//     写路径先 htmlspecialchars 转义再按 255 截断，截断处不留半个实体).
//   - created_at DATETIME NULL DEFAULT NULL (到访时间).
//   - KEY idx_user (user_id), KEY idx_created (created_at) — both non-unique.
//   - No UNIQUE key (append-only history table: same (user_id, ip, day) can
//     legitimately record multiple rows within the daily cap), no deleted_at
//     (后台批量删除为物理 DELETE WHERE id IN), no foreign key.
//
// 版本唯一性：该 v11 文件还创建 user / user_group / user_group_map /
// user_profile / user_record / user_access_log / user_follow / user_pm /
// user_oauth。user 是主表并占用该文件版本号 20260910000008（namesake，同
// actor 切片认领 20260910000007 的口径）；本包只供应 visit 单表，不得复用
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
package visit

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the visit table. It does NOT mirror the v11
// migration number 20260910000008 — that number is claimed by the namesake
// `user` table (server/service/schema/user) and, being a backward gap-fill
// relative to the already-applied head, would be rejected by versionledger
// anyway. It is a continuation number strictly after every version already
// wired into initialize.businessMigrations() (actor 20260910000007 → open_app
// 20260920000101 → adminbootstrap 20260921000101/02 → alert_event
// 20260921000302 → access_log 20260921000501 → schedule 20260922000101 →
// buffer_flush_log 20260922000102 → sign 20260925000101/02/03 → update
// 20260925000104 → annex 20260925000105 → actor_i18n 20260925000106 →
// annex_tool_task 20260925000110 → annex_tool_task_row 20260925000111 →
// annex_tool_execution 20260925000112 → alert_rule 20261010074701 → ai_thread
// 20261015117801 → ai_response_feedback 20261016118102).
//
// Because the wave-13 table slices are developed in parallel, a sibling slice
// (user_group / user_group_map / user_profile / user_access_log / user_follow /
// user_pm / user_record / user_oauth) may pick a colliding version; the
// integrator renumbers to keep the strict ascending order without changing this
// DDL. Cross-reference to v11 is by table shape and migration name, not by
// ledger version number.
const Version = 20261016118108

// migrationName mirrors the v11 migration class name (CreateUserTables),
// narrowed to this slice's single table.
const migrationName = "create_visit_table"

// visitUp is the MySQL 8.4 DDL for visit, structurally identical to the visit
// block of v11 database/migrations/20260910000008_create_user_tables.php:165
// (no later ALTER exists):
//
//	PK id (unsigned bigint auto-increment)
//	user_id INT UNSIGNED not null default 0   (会员 ID，0=游客)
//	ip VARCHAR(45) not null default ''        (来源 IP，IPv4/IPv6)
//	referer VARCHAR(255) not null default ''  (v10 visit_ly)
//	created_at DATETIME null                  (到访时间)
//	KEY idx_user (user_id)
//	KEY idx_created (created_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. No unique key (append-only
// history), no deleted_at, no foreign keys.
var visitUp = []string{
	`CREATE TABLE IF NOT EXISTS visit (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '记录 ID',
  user_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '会员 ID，0=游客',
  ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '来源 IP（IPv4/IPv6）',
  referer VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'v10 visit_ly',
  created_at DATETIME NULL DEFAULT NULL COMMENT '到访时间',
  PRIMARY KEY (id),
  KEY idx_user (user_id),
  KEY idx_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='来访记录（历史表；新数据走 analytics_pageview）'`,
}

// visitDown undoes the visit table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var visitDown = []string{
	`DROP TABLE IF EXISTS visit`,
}

// Migrations returns the D15 visit migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      visitUp,
			Down:    visitDown,
		},
	}
}
