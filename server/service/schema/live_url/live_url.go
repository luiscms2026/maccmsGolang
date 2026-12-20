// Package live_url implements the D13 live-domain schema slice for the single
// `live_url` table (直播播放地址，v10 live_url 的 "#$" 串拆出后的线路行): an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service.
//
// Why explicit DDL, not AutoMigrate: the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors the `live_url` block of v11
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (lines 282-291). There is no later ALTER for live_url:
// 20261009074101_seed_default_live.php only seeds factory data (it INSERTs into
// live_url but does not change the schema), so a single CREATE TABLE already
// produces the final v11 shape with no merge required:
//
//	PK id BIGINT UNSIGNED AUTO_INCREMENT
//	live_id INT UNSIGNED NOT NULL               (弱引用 -> live.id，无外键)
//	sort SMALLINT UNSIGNED NOT NULL DEFAULT 0    (保号列；DDL unsigned，业务层校验 1-255)
//	quality VARCHAR(60) NOT NULL DEFAULT ''      (v10 「清晰度$地址」 左半)
//	protocol VARCHAR(10) NOT NULL DEFAULT 'hls'  (v10 live_play_from)
//	url VARCHAR(1024) NOT NULL DEFAULT ''
//	UNIQUE KEY uk_live_sort (live_id, sort)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// v11 事实（不改变本 DDL）：
//   - id 是 BIGINT UNSIGNED（不是 INT），迁移显式 biginteger + signed=>false +
//     identity。live_url 无软删列、无外键；D13 明确「无回收站，直接物理删除」。
//   - sort 是 SMALLINT UNSIGNED（迁移显式 signed=>false，default 0），与
//     link.sort（有符号 SMALLINT）不同。域规格 13-live.md §B 写「1-255」指
//     业务层 LiveService 的保号校验，DDL 的 unsigned/default 0 是 v11 既有事实，
//     如实保留；线路空档不压缩、重复 (live_id, sort) 由唯一键行级拒绝。
//   - 唯一键 uk_live_sort 是 (live_id, sort)，它是保号语义的兜底（sort 保号，
//     重复被拒而非静默重排）；除主键外无其它唯一键。
//
// 版本唯一性：本迁移文件（20260910000007）还创建 actor / actor_i18n / role /
// role_i18n / topic / topic_i18n / website / website_i18n / live_category /
// live / live_i18n / link。actor 切片已占用 v11 镜像号 20260910000007；本包
// 因此使用「续编版本」（严格大于已接线头），跨照 v11 以表结构与迁移名为准，最终
// 编号保留给整合人串行装配。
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
package live_url

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the live_url table.
//
// The v11 CREATE lives in 20260910000007_create_actor_topic_website_live_tables.php
// (a single file that creates thirteen tables), whose mirror number the sibling
// actor slice (server/service/schema/actor) already claims. There is therefore
// no unique v11 timestamp for live_url alone, so — like service/schema/actor_i18n
// and the other wave-13 single-table DDL slices — this slice uses a
// strictly-greater ledger-ordering-only continuation version. It sorts after
// the already-wired businessMigrations head (update 20260925000104); the
// integrator owns the final unique, strictly-ascending serial numbering
// (编号保留给整合人). Cross-reference to v11 is by table shape and migration
// name, not by this ledger version number.
const Version = 20260925000107

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns (CreateActorTopicWebsiteLiveTables -> the live_url
// block).
const migrationName = "create_live_url_table"

// liveURLUp is the MySQL 8.4 DDL for `live_url`, structurally identical to the
// live_url block of v11
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (lines 282-291):
//
//	PK id (unsigned bigint auto-increment)
//	live_id int unsigned not null          (弱引用 -> live.id，无外键)
//	sort smallint unsigned not null default 0
//	quality varchar(60) not null default ''
//	protocol varchar(10) not null default 'hls'
//	url varchar(1024) not null default ''
//	UNIQUE KEY uk_live_sort (live_id, sort)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var liveURLUp = []string{
	`CREATE TABLE IF NOT EXISTS live_url (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '地址 ID',
  live_id INT UNSIGNED NOT NULL COMMENT '直播频道 ID -> live.id',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '线路顺序（下标 0 起）',
  quality VARCHAR(60) NOT NULL DEFAULT '' COMMENT '清晰度名（v10 「清晰度$地址」的左半）',
  protocol VARCHAR(10) NOT NULL DEFAULT 'hls' COMMENT 'v10 live_play_from',
  url VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '直播流地址',
  PRIMARY KEY (id),
  UNIQUE KEY uk_live_sort (live_id, sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='直播播放地址（v10 live_url 的 # $ 串拆出）'`,
}

// liveURLDown undoes the live_url table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var liveURLDown = []string{
	`DROP TABLE IF EXISTS live_url`,
}

// Migrations returns the D13 live_url migration in ascending version order. It
// is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      liveURLUp,
			Down:    liveURLDown,
		},
	}
}
