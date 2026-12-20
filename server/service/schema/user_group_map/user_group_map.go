// Package user_group_map implements the D08 member schema slice for the
// user_group_map table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service.
//
// user_group_map is the 「用户-会员组」 join table that splits v10's
// user.group_id comma string into one row per (user_id, group_id). It is
// written and read by the D08 member services: v11 AdminUserService::updateGroups
// (full replace: DELETE all rows for the user then re-INSERT, in one transaction),
// v11 UserExpireVipService::run (prunes stale paid-group rows where group_id > 2),
// and v11 UserAccessService::effectiveGroupIds (reads group_id to decide the
// user's effective groups). The Go counterpart is server/service/member/admin
// (GormStore.MappedGroups / SetGroups / batchDelete via raw SQL against this
// table, and the user_group_in_use reference count check), which binds against
// this table but deliberately does not create it: the F00 version ledger owns
// the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/actor, sign and
// access_log — the F00 version ledger owns the full business-table lifecycle
// (apply in ascending version order, record each version in schema_migrations,
// reject duplicate/out-of-order versions, roll back the head). GORM AutoMigrate
// has no version ledger, cannot roll back, and would silently drift the table
// away from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors the `user_group_map` block of v11
// database/migrations/20260910000008_create_user_tables.php (line 80)
// structurally — columns, types, widths, defaults, the composite PRIMARY KEY
// (user_id, group_id), the single non-unique KEY idx_group (group_id), and
// InnoDB / utf8mb4 / utf8mb4_0900_ai_ci:
//
//   - user_id INT UNSIGNED NOT NULL — 会员 ID -> user.id (PK 前半).
//   - group_id SMALLINT UNSIGNED NOT NULL — 会员组 ID -> user_group.id (PK 后半).
//   - sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 — 0 视为主组，保留 v10 逗号串顺序.
//   - PRIMARY KEY (user_id, group_id) — 复合主键，天然拒绝同一用户重复映射同一组.
//   - KEY idx_group (group_id) — 唯一索引，非唯一（一个组可映射多个用户）.
//
// There is no later ALTER for user_group_map (the only v11 migration referencing
// it is the create above; no recycled_at, no soft-delete, no extra columns), so
// the single CREATE TABLE already produces the final v11 shape. table-owners.tsv
// marks user_group_map 「保持业务语义，需核增量」；该「增量」经 grep 全量
// database/migrations/ 核验为零（无后续 ALTER/seed 触碰本表）。
//
// v11 事实（不改变本 DDL）：
//   - 复合 PK (user_id, group_id) 而非代理键 id：v11 明确 ['id' => false]。
//   - sort 是 SMALLINT UNSIGNED（保留 v10 逗号串顺序，0 为主组），非排序权重。
//   - 无 UNIQUE KEY、无外键、无软删列（与全仓库既有风格一致）。
//
// # Out of scope (owned by other slices/domains, left to the integrator)
//
//   - the write paths (AdminUserService::updateGroups / SetGroups full-replace
//     transaction, user:expire-vip prune) that mutate rows;
//   - the read path (UserAccessService::effectiveGroupIds) that resolves the
//     user's effective groups;
//   - user_group / user / user_profile / user_record / user_access_log /
//     user_follow / user_pm / visit (other tables of the same v11 migration);
//   - registering this slice into initialize.businessMigrations (serial wiring).
package user_group_map

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// Version is the ledger version of the user_group_map table. It must be unique
// within the integrator's serial migration ordering and sort strictly after
// every version already wired into initialize.businessMigrations().
//
// 编号说明：v11 迁移号 20260910000008（user_group_map 是该共享文件第 3 张表，
// 首表 user_group、namesake user）远早于 businessMigrations 已应用的版本头
// （ai_response_feedback 20261016118102），直接镜像会构成向后回填
// （versionledger 拒绝乱序）。同文件的 namesake 表 user 已由独立切片
// （service/schema/user）认领 v11 文件号 20260910000008（沿用 actor 认领
// 20260910000007 的先例）；本表是次级表，不得复用 20260910000008，也不得机械取
// sibling+1（20260910000009 已是 points/trade 迁移文件 20260910000009 的版本，
// 会撞号）。故本切片取严格大于当前已接线头的独立占位值 20261016118104
// （user_block 切片已取 20261016118103，本表取下一个值），与 user_block /
// ai_response_feedback 的「独立 next value」先例一致。该编号只是账本顺序，
// 不改变上面的 v11 结构对应关系；最终串行编号保留给整合人（跨域如有冲突由
// 整合人重排，其余 7 张同文件兄弟表 user_group / user_profile / user_record /
// user_access_log / user_follow / user_pm / visit 亦须各自使用不同版本号）。
const Version = 20261016118104

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_user_group_map_table"

// userGroupMapUp is the MySQL 8.4 DDL for user_group_map, structurally
// identical to the user_group_map block of v11
// 20260910000008_create_user_tables.php:
//
//	PK (user_id, group_id) — composite, no surrogate id
//	user_id int unsigned not null (会员 ID -> user.id)
//	group_id smallint unsigned not null (会员组 ID -> user_group.id)
//	sort smallint unsigned not null default 0 (0 视为主组)
//	KEY idx_group (group_id) — non-unique
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the
// versionledger GormStore's MySQL crash-consistency strategy. The composite
// primary key is the only unique constraint (no separate UNIQUE KEY, no
// foreign keys, no soft-delete column).
var userGroupMapUp = []string{
	`CREATE TABLE IF NOT EXISTS user_group_map (
  user_id INT UNSIGNED NOT NULL COMMENT '会员 ID -> user.id',
  group_id SMALLINT UNSIGNED NOT NULL COMMENT '会员组 ID -> user_group.id',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0 视为主组，保留 v10 逗号串顺序',
  PRIMARY KEY (user_id, group_id),
  KEY idx_group (group_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='用户-会员组（v10 user.group_id 逗号串拆出）'`,
}

// userGroupMapDown undoes the user_group_map table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var userGroupMapDown = []string{
	`DROP TABLE IF EXISTS user_group_map`,
}

// Migrations returns the D08 user_group_map migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      userGroupMapUp,
			Down:    userGroupMapDown,
		},
	}
}
