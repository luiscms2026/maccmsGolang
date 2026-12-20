// Package live_category implements the D13 schema slice for the single
// `live_category` table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared versionledger service
// (server/service/schema/versionledger).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/vod,
// service/schema/collect, service/schema/actor and service/schema/live_i18n —
// the F00 version ledger owns the full business-table lifecycle (apply in
// ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has
// no version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape. The live-domain GORM models (service/live/gorm,
// LiveCategory) only AutoMigrate in local SQLite contract tests; production
// has no DDL for them, which this slice supplies.
//
// v11 source: the CREATE lives in
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (the live_category block, line 244). There is NO later ALTER for
// live_category (the 20260912000001 recycled_at ALTER covers only actor/role,
// and the 20261010110001 content_i18n ALTER covers only the *_i18n tables), so
// the single CREATE TABLE already produces the final v11 table shape
// (domains/13-live.md §B).
//
// v11 facts preserved (domains/13-live.md §B):
//   - PRIMARY KEY id is INT UNSIGNED AUTO_INCREMENT (no composite key, no
//     bigint);
//   - name / en are VARCHAR(100) NOT NULL with empty-string default, pic is
//     VARCHAR(1024) NOT NULL with empty-string default (v11 IMAGE_URL_SCHEMES
//     applies at the service layer);
//   - sort is SMALLINT UNSIGNED (0–65535), status is TINYINT UNSIGNED
//     (0=禁用 / 1=启用), both NOT NULL;
//   - created_at / updated_at are DATETIME NULL;
//   - exactly one secondary index KEY idx_status_sort (status, sort) — the
//     admin/public list ordering (启用分类 sort ASC, id ASC);
//   - NO unique key, NO foreign key (cate_id on live is a weak reference, the
//     application layer moves channels to cate_id=0 on category delete), and
//     NO soft delete (13-live.md「无回收站，直接物理删除」, no recycled_at /
//     GORM deleted_at).
//
// Version uniqueness: the v11 CREATE migration 20260910000007 is shared by
// thirteen tables (actor / actor_i18n / role / role_i18n / topic / topic_i18n
// / website / website_i18n / live_category / live / live_url / live_i18n /
// link), each an independent F slice; the actor slice already claims
// 20260910000007. There is therefore no unique v11 timestamp for live_category
// alone, so — like service/schema/actor_i18n's and service/schema/live_i18n's
// continuing versions — this slice uses a strictly-greater ledger-ordering-only
// version. It does not change the v11 structural correspondence documented
// above, and the integrator owns the final serial numbering (编号保留给整合人).
//
// Reentrancy: MySQL DDL is not transactional, so the single Up statement is
// reentrant (CREATE TABLE IF NOT EXISTS) and Down is DROP TABLE IF EXISTS — a
// crash mid-apply self-heals on a later Up re-run, matching
// versionledger.GormStore's crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package live_category

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of this slice's single migration.
//
// The v11 CREATE migration is 20260910000007, which the sibling actor slice
// (server/service/schema/actor, task F01103) already claims — that v11 file
// creates thirteen tables, each an independent F slice. There is no unique v11
// timestamp for live_category alone, so this slice uses a strictly-greater
// ledger-ordering-only version (same convention as actor_i18n's 20260925000106
// and live_i18n's 20260925000113); the integrator owns the final serial
// numbering.
const Version = 20260925000114

const migrationName = "create_live_category"

// liveCategoryTableUp is the MySQL 8.4 DDL for `live_category`, the final v11
// shape. Auto-increment PK id; one ordinary secondary index idx_status_sort
// (status, sort); no unique key, no foreign key, no soft delete.
var liveCategoryTableUp = []string{
	`CREATE TABLE IF NOT EXISTS live_category (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '直播分类 ID',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '分类名称',
  en VARCHAR(100) NOT NULL DEFAULT '' COMMENT '英文名/URL 别名',
  pic VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '分类配图 URL',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=禁用 1=启用',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id),
  KEY idx_status_sort (status, sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='直播分类'`,
}

// liveCategoryTableDown undoes live_category (reversible).
var liveCategoryTableDown = []string{
	`DROP TABLE IF EXISTS live_category`,
}

// Migrations returns the D13 live_category schema migration as a
// single-element, ascending list. It is the single, actually-callable
// registration entry for this package: the integrator concatenates the result
// into its serial DDL ordering and applies it with versionledger.Service.Up.
// The table is created by explicit DDL, never by GORM AutoMigrate, and no
// business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      liveCategoryTableUp,
			Down:    liveCategoryTableDown,
		},
	}
}
