// Package annex implements the D16 schema slice for the annex table: an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service. It is the wiring bridge
// between the F00 version ledger and the D16 attachment-ledger model
// (server/service/jobs/annex), whose GormStore reads and writes this table but
// deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay and the sibling annex_tool_task / annex_tool_task_row /
// annex_tool_execution slices — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape.
//
// The table mirrors v11's annex table, whose net shape is assembled from three
// migrations that are merged into this single CREATE TABLE so the statement
// produces the final table shape (16-jobs.md「H 节合并 ALTER」同款口径):
//
//   - database/migrations/20260910000002_create_admin_tables.php (the annex
//     block: disk/path/size/mime/ext/created_at + idx_path/idx_created);
//   - database/migrations/20260919000101_add_hash_and_reference_to_annex.php
//     (hash/original_name/mid/rid + uk_hash/idx_mid_rid/idx_mid_created);
//   - database/migrations/20261010070101_add_remote_url_to_annex.php
//     (remote_url, issue #701: 上传驱动推送成功后的远端地址).
//
// Column order, types, widths, nullability, defaults, primary key, indexes,
// engine, charset, collation and table comment mirror v11 exactly — including
// the three ALTER columns in their v11 AFTER positions (remote_url directly
// after path, added by a later migration than hash, so it sorts before hash;
// hash/original_name/mid/rid follow 20260919000101). The final order is:
// id, disk, path, remote_url, hash, size, mime, ext, original_name, mid, rid,
// created_at.
//
// Relative to v11 there is one deliberate difference kept only for the record:
// an earlier slice (server/service/jobs/annex/migrations.go) chose BIGINT
// UNSIGNED for id/size/rid to carry Go int64, but that slice is stale
// (20260922000103) and not wired into businessMigrations. This schema slice
// aligns with v11 exactly (id/size/rid are INT UNSIGNED), matching the
// sibling annex_tool_task_row slice whose annex_id is INT UNSIGNED and the
// repository-wide「结构对齐 v11」rule for the wave-13 table-DDL tasks. The
// uk_hash UNIQUE key allows multiple NULLs, so hash-less back-fill rows do not
// collide (v11 stores NULL for them; the jobs/annex GormStore maps empty hash
// to NULL).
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
package annex

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the annex table. It must be unique within
// the integrator's serial migration ordering and sort strictly after every
// version already wired into initialize.businessMigrations() (open_app
// 20260920000101, adminbootstrap 20260921000101/02, schedule 20260922000101,
// buffer_flush_log 20260922000102, sign 20260925000101/02/03, update
// 20260925000104) and after themedisplay (20260925000105). It does NOT mirror
// the v11 Phinx number 20260910000002 — that number predates the
// already-applied head and would be a backward gap-fill (the same convention
// as customschedule/themedisplay/annex_tool_execution). Cross-reference to v11
// is by table shape and migration name, not by ledger version number.
//
// The sibling annex tool slices reserve 20260925000110 (annex_tool_task),
// 20260925000111 (annex_tool_task_row) and 20260925000112
// (annex_tool_execution); annex sorts before them because the tool tables
// reference annex rows. If a sibling slice picks a colliding version, the
// integrator renumbers it to keep the strict ascending order without changing
// this DDL.
const Version = 20260925000105

// migrationName mirrors the v11 migration class name (CreateAdminTables),
// narrowed to this slice's single table.
const migrationName = "create_annex_table"

// annexUp is the MySQL 8.4 DDL for annex, structurally identical to the v11
// annex table after merging the base create with the hash/reference ALTER
// (20260919000101) and the remote_url ALTER (20261010070101):
//
//	PK id (unsigned int auto-increment)
//	disk varchar(20) not null default 'oss'
//	path varchar(512) not null default ''
//	remote_url varchar(1024) null (20261010070101, after path)
//	hash char(64) null, UNIQUE KEY uk_hash (20260919000101, after path)
//	size int unsigned not null default 0
//	mime varchar(64) not null default ''
//	ext varchar(8) not null default ''
//	original_name varchar(255) not null default '' (20260919000101, after ext)
//	mid tinyint unsigned null (20260919000101, NULL=未引用)
//	rid int unsigned null (20260919000101, NULL=未引用)
//	created_at datetime null
//	KEY idx_path (path(191)), KEY idx_created (created_at)
//	KEY idx_mid_rid (mid, rid), KEY idx_mid_created (mid, created_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching the versionledger
// GormStore's MySQL crash-consistency strategy.
var annexUp = []string{
	`CREATE TABLE IF NOT EXISTS annex (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '附件 ID',
  disk VARCHAR(20) NOT NULL DEFAULT 'oss' COMMENT '存储盘：oss/s3/local(仅开发)',
  path VARCHAR(512) NOT NULL DEFAULT '' COMMENT '对象键（v10 为本地 upload/ 相对路径）',
  remote_url VARCHAR(1024) NULL DEFAULT NULL COMMENT '上传驱动返回的远端地址（upload.mode 为驱动时），NULL=只在对象存储',
  hash CHAR(64) NULL DEFAULT NULL COMMENT '内容 sha256 十六进制（重编码/落盘后的最终字节），秒传去重键，历史数据允许 NULL',
  size INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '字节数',
  mime VARCHAR(64) NOT NULL DEFAULT '' COMMENT 'MIME 类型',
  ext VARCHAR(8) NOT NULL DEFAULT '' COMMENT '扩展名（不含点）',
  original_name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '原始文件名（净化后仅供台账展示，不参与存储路径生成）',
  mid TINYINT UNSIGNED NULL DEFAULT NULL COMMENT '引用来源模块 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga 30=adminloginbg 31=portrait 32..36=site/theme 37=legacy，NULL=未引用',
  rid INT UNSIGNED NULL DEFAULT NULL COMMENT '引用来源记录 ID（含义随 mid），NULL=未引用',
  created_at DATETIME NULL DEFAULT NULL COMMENT '上传时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_hash (hash),
  KEY idx_path (path(191)),
  KEY idx_created (created_at),
  KEY idx_mid_rid (mid, rid),
  KEY idx_mid_created (mid, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='附件（v11 落对象存储）'`,
}

// annexDown undoes the annex table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var annexDown = []string{
	`DROP TABLE IF EXISTS annex`,
}

// Migrations returns the D16 annex migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering (after
// themedisplay, before the annex_tool_* slices) and applies it with
// versionledger.Service.Up. The table is created by explicit DDL, never by
// GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      annexUp,
			Down:    annexDown,
		},
	}
}
