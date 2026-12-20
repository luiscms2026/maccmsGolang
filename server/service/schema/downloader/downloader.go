// Package downloader implements the D02 schema slice for the single `downloader`
// table (下载器配置 / downloader dictionary): an explicit, versioned DDL
// migration (NOT GORM AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod
// and actor — the F00 version ledger owns the full business-table lifecycle
// (apply in ascending version order, record each version in schema_migrations,
// reject duplicate/out-of-order versions, roll back the head). GORM AutoMigrate
// has no version ledger, cannot roll back, and would silently drift the table
// away from the v11 shape. The D02 player-config adapters
// (service/vod/playerconfigstore.GormStore, service/vod/playerconfig Service)
// bind against this table but deliberately do not create it: the F00 version
// ledger owns the table lifecycle.
//
// The DDL mirrors the v11 `downloader` block of
// database/migrations/20260910000001_create_config_tables.php (lines 56-68),
// structurally (columns, types, widths, defaults, PK id, UNIQUE KEY uk_code,
// KEY idx_status_sort, InnoDB / utf8mb4 / utf8mb4_0900_ai_ci). No subsequent
// ALTER touches downloader, so the CREATE statement already produces the final
// v11 table shape.
//
// v11 facts preserved (domains/02-vod.md §B):
//
//   - id is SMALLINT UNSIGNED (v11 smallinteger identity) — the dictionary
//     tables are intentionally small;
//   - code is VARCHAR(30) NOT NULL (empty-string default) with a UNIQUE KEY
//     uk_code; it is referenced by vod_down_source.flag (see vod_down_source DDL
//     in service/schema/vod and service/vod/playerconfig's referenceTables);
//   - name / show_name are VARCHAR(60) NOT NULL (empty-string default);
//   - status is TINYINT UNSIGNED NOT NULL DEFAULT 1 (0=禁用 1=正常);
//   - sort is SMALLINT UNSIGNED NOT NULL DEFAULT 0 (越小越靠前);
//   - options is JSON NULL (downloaders carry tip/target/is_parse/parse_url
//     inside options, unlike player where is_parse is a top-level column —
//     see service/vod/playerconfig/service.go and DownloaderService::batchIsParse);
//   - created_at / updated_at are DATETIME NULL;
//   - the only secondary index is idx_status_sort (status, sort) — non-unique.
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// 版本唯一性：v11 迁移 20260910000001 还创建 config / player / play_server
// （config 属 D01，player / play_server 与 downloader 同源）。本包只供应
// downloader 单表；player（F01198）与 play_server（F01197）各为独立切片，
// 整合人接线时不得复用本包的 Version，须各自使用不同版本号。旧域级切片
// server/service/schema/vod 曾把 player / play_server / downloader 三表并在
// 一个迁移（VersionConfigTables = 20260910000001）里；本单表切片是功能面
// （一张表 = 一个版本化 DDL）口径下的替代，整合人接线时对 downloader 只接其一，
// 不得同时接线两份 downloader DDL。
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package downloader

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the downloader table. The v11 Phinx version
// (20260910000001) predates the versions already applied in businessMigrations
// (open_app 20260920000101, adminbootstrap 202609210001xx, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 202609250001xx, update
// 20260925000104), and versionledger requires a strictly ascending list with no
// backward gap-fill. Following the same convention as service/schema/collect
// and the per-table slices (cj_node 20260925000116, cj_content 20260925000117,
// collect_run 20260925000118), the Go side therefore uses a continuing version
// strictly greater than the current head. It is ledger-ordering only and does
// not change the v11 structural correspondence documented above; the integrator
// must keep it unique among the per-table slices wired alongside this one.
const Version = 20260925000119

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_downloader_table"

// downloaderUp is the MySQL 8.4 DDL for downloader, structurally identical to
// the downloader block of v11
// database/migrations/20260910000001_create_config_tables.php:56-68:
//
//	PK id (smallint unsigned auto-increment)
//	code varchar(30) not null default ''
//	name varchar(60) not null default ''
//	show_name varchar(60) not null default ''
//	status tinyint unsigned not null default 1
//	sort smallint unsigned not null default 0
//	options json null
//	created_at / updated_at datetime null
//	UNIQUE KEY uk_code (code)
//	KEY idx_status_sort (status, sort)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var downloaderUp = []string{
	`CREATE TABLE IF NOT EXISTS downloader (
  id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '下载器 ID',
  code VARCHAR(30) NOT NULL DEFAULT '' COMMENT '下载器标识，对应 vod_down_source.flag',
  name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '下载器内部名称',
  show_name VARCHAR(60) NOT NULL DEFAULT '' COMMENT '前台显示名',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=禁用 1=正常',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  options JSON NULL DEFAULT NULL COMMENT '其余参数',
  created_at DATETIME NULL DEFAULT NULL COMMENT '添加时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_code (code),
  KEY idx_status_sort (status, sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='下载器配置（v10 extra/voddowner.php）'`,
}

// downloaderDown undoes the downloader table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var downloaderDown = []string{
	`DROP TABLE IF EXISTS downloader`,
}

// Migrations returns the D02 downloader migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      downloaderUp,
			Down:    downloaderDown,
		},
	}
}
