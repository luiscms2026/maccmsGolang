// Package manga_chapter implements the D03 schema slice for the single
// `manga_chapter` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect and the sibling service/schema/annex — the F00 version
// ledger owns the full business-table lifecycle (apply in ascending version
// order, record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// # v11 alignment
//
// The DDL mirrors the `manga_chapter` block of v11
// database/migrations/20260910000006_create_manga_tables.php (lines 92-101),
// structurally identical (columns, types, widths, defaults, PK id, the UNIQUE
// KEY uk_manga_sid_nid, InnoDB / utf8mb4_0900_ai_ci). There is no later ALTER
// to merge: columns.tsv / table-owners.tsv record no 「需核增量」 for this table.
//
// v11 事实（不改变本 DDL）：
//   - id 是 BIGINT UNSIGNED（biginteger identity），与 manga 主表（INT）不同，
//     章节行数远大于漫画行数，v11 用 64 位自增。
//   - manga_id 是 INT UNSIGNED NOT NULL 且无默认值（必须显式给定），软引用
//     manga.id（仅注释语义，v11 不加外键）。
//   - sid TINYINT UNSIGNED（来源线路序号，与阅读记录 ulog 的 sid 对齐）、
//     nid SMALLINT UNSIGNED（章节序号）。
//   - name VARCHAR(255) / url VARCHAR(1024) 均 NOT NULL，默认空串。
//   - pages JSON NULL（图片 URL 数组，采集或手工录入后填充）。
//   - created_at DATETIME NULL（入库时间）。
//   - 唯一键 UNIQUE KEY uk_manga_sid_nid (manga_id, sid, nid)：同一漫画同一
//     来源线路下章节序号唯一（domains/03-catalog.md §A3「漫画同一线路集号唯一」）。
//   - 无 updated_at / deleted_at / recycled_at：章节是硬删除台账，不进回收站。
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
package manga_chapter

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000006_create_manga_tables.php, which
// creates three tables — manga (line 15, sibling task F01182), manga_i18n
// (line 78, sibling task F01184) and manga_chapter (line 92, this slice). That
// v11 timestamp is shared by all three and also sorts far below the
// already-wired businessMigrations head (update 20260925000104), so mirroring
// it would be a backward gap-fill. Following the established wave-13
// convention (service/schema/annex, service/schema/themedisplay,
// service/schema/annex_tool_execution, service/schema/malware_scan), this
// slice uses a strictly-greater ledger-ordering-only continuation version and
// cross-references v11 by table shape and migration name, not by ledger version
// number.
//
// The v11 file order is manga → manga_i18n → manga_chapter; manga (F01182) is
// the sibling primary table. manga_chapter.manga_id soft-references manga.id
// without a foreign key, so the ordering is logical (not functional); the
// integrator owns the final serial numbering (编号保留给整合人) and must keep
// the list strictly ascending and unique when wiring this slice alongside the
// manga / manga_i18n siblings and the other wave-13 table slices.
const Version = 20260925000113

// migrationName mirrors the v11 migration class name (CreateMangaTables),
// narrowed to the single table this package owns.
const migrationName = "create_manga_chapter_table"

// mangaChapterUp is the MySQL 8.4 DDL for manga_chapter, structurally identical
// to the manga_chapter block of v11
// database/migrations/20260910000006_create_manga_tables.php:
//
//	PK id (unsigned bigint auto-increment)
//	manga_id int unsigned not null (软引用 manga.id，无外键)
//	sid tinyint unsigned not null default 0 (来源线路序号)
//	nid smallint unsigned not null default 0 (章节序号)
//	name varchar(255) not null default ''
//	url varchar(1024) not null default ''
//	pages json null (图片 URL 数组)
//	created_at datetime null
//	UNIQUE KEY uk_manga_sid_nid (manga_id, sid, nid)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply can be self-healed by a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy. manga_chapter is hard-deleted
// (no deleted_at / recycled_at), and the only uniqueness constraint is the
// (manga_id, sid, nid) triple, exactly as in v11.
var mangaChapterUp = []string{
	`CREATE TABLE IF NOT EXISTS manga_chapter (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '章节 ID',
  manga_id INT UNSIGNED NOT NULL COMMENT '漫画 ID -> manga.id',
  sid TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '来源线路序号（与阅读记录 ulog 的 sid 对齐）',
  nid SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '章节序号',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '章节名，如「第 12 话」',
  url VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '章节地址；图片清单在 pages',
  pages JSON NULL DEFAULT NULL COMMENT '图片 URL 数组，采集或手工录入后填充',
  created_at DATETIME NULL DEFAULT NULL COMMENT '入库时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_manga_sid_nid (manga_id, sid, nid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='漫画章节（v10 manga_chapter_url 长文本拆出）'`,
}

// mangaChapterDown undoes the manga_chapter table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var mangaChapterDown = []string{
	`DROP TABLE IF EXISTS manga_chapter`,
}

// Migrations returns the D03 manga_chapter schema migration as a single-element,
// ascending list. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      mangaChapterUp,
			Down:    mangaChapterDown,
		},
	}
}
