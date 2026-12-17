// Package annex 的版本化迁移切片：`annex` 附件台账表。它由 F00 版本账本
// （service/schema/versionledger）显式 DDL 管理，不经 GORM AutoMigrate——与
// service/schema/openapp、service/schema/adminbootstrap、本包族的 schedule/
// bufferflush 同一套账本理由：AutoMigrate 无版本账本、不可回滚，且会漂移出
// v11 结构。
//
// DDL 结构对齐 v11 database/migrations/20260910000002_create_admin_tables.php
// 的 annex 建表（disk/path/size/mime/ext/created_at）与
// 20260919000101_add_hash_and_reference_to_annex.php 的补列（hash/original_name/
// mid/rid + uk_hash/idx_mid_rid/idx_mid_created），把两张迁移合并成一次建表
// （16-jobs.md「H 节合并 ALTER」同款口径）。相对 v11 的刻意差异：
//
//  1. id/size/rid 用 BIGINT UNSIGNED 承接 Go 侧 int64（v11 为 integer
//     unsigned 32 位，文件超 4GB 会溢出），id 沿用本项目其它业务表（open_app/
//     schedule_run）的 BIGINT UNSIGNED 约定；
//  2. hash/mid/rid 保持 v11 的可空语义（NULL=未引用/无 hash 的历史或补登行），
//     Go 侧以 0/空串为哨兵（见 gorm_store.go 的映射），ListUnreferenced 用
//     `mid IS NULL`（v11 prune 的 whereNull('mid')）；uk_hash 唯一索引允许多个
//     NULL，故空 hash 的补登行不会互撞。
//
// 版本号：本账本已应用 open_app（20260920000101）、adminbootstrap（admin_audit
// 20260921000101、username UK 20260921000102）、schedule（20260922000101）、
// bufferflush（20260922000102），versionledger 要求严格升序，故 annex 取
// 延续版本 20260922000103（仅账本排序用途，不改变 v11 结构对照）。
//
// 整合人（initialize/schema_migration.go 的 businessMigrations）把 Migrations()
// 追加到 bufferflush 之后；本包只提供切片，不自行应用。
package annex

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// AnnexTableVersion is the ledger version of the `annex` table. It must be the
// next strictly-ascending version in businessMigrations after the D16 buffer
// flush ledger (bufferflush 20260922000102) without reusing any existing
// number.
const AnnexTableVersion = 20260922000103

const annexTableName = "create_annex_table"

// annexTableUp is the MySQL 8.4 DDL for the annex ledger, aligned with v11
// 20260910000002_create_admin_tables.php + 20260919000101_add_hash_and_reference_to_annex.php:
// PK id (unsigned bigint auto-increment), disk/path/size/mime/ext, hash
// (CHAR(64) NULL, UNIQUE uk_hash 秒传去重，NULL=无 hash 的补登行), original_name,
// mid/rid (NULL=未引用，Go 侧 0=未引用), created_at (nullable), plus idx_path /
// idx_created / idx_mid_rid / idx_mid_created. A single reentrant statement
// (CREATE TABLE IF NOT EXISTS) so a crash mid-apply is self-healed by a later
// Up re-run, matching the versionledger GormStore's MySQL crash-consistency
// strategy.
var annexTableUp = []string{
	`CREATE TABLE IF NOT EXISTS annex (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '附件 ID',
  disk VARCHAR(20) NOT NULL DEFAULT 'oss' COMMENT '存储盘：oss/s3/local(仅开发)',
  path VARCHAR(512) NOT NULL DEFAULT '' COMMENT '对象键（uploads/<Ymd>/<sha256>.<ext>，内容寻址）',
  hash CHAR(64) NULL DEFAULT NULL COMMENT '内容 sha256 十六进制，秒传去重键；NULL=补登/历史行无 hash',
  size BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '字节数',
  mime VARCHAR(64) NOT NULL DEFAULT '' COMMENT 'MIME 类型',
  ext VARCHAR(8) NOT NULL DEFAULT '' COMMENT '扩展名（不含点）',
  original_name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '原始文件名（净化后仅供台账展示，不参与存储路径）',
  mid TINYINT UNSIGNED NULL DEFAULT NULL COMMENT '引用来源模块 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga 30=adminloginbg 31=portrait 32..36=site/theme 37=legacy，NULL=未引用',
  rid BIGINT UNSIGNED NULL DEFAULT NULL COMMENT '引用来源记录 ID（含义随 mid），NULL=未引用',
  created_at DATETIME NULL DEFAULT NULL COMMENT '上传时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_hash (hash),
  KEY idx_path (path(191)),
  KEY idx_created (created_at),
  KEY idx_mid_rid (mid, rid),
  KEY idx_mid_created (mid, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='附件（v11 落对象存储）'`,
}

// annexTableDown undoes the annex table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var annexTableDown = []string{
	`DROP TABLE IF EXISTS annex`,
}

// Migrations returns the D16 annex migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into the serial DDL ordering (after
// bufferflush) and applies it with versionledger.Service.Up. The table is
// created by explicit DDL, never by GORM AutoMigrate.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: AnnexTableVersion,
			Name:    annexTableName,
			Up:      annexTableUp,
			Down:    annexTableDown,
		},
	}
}
