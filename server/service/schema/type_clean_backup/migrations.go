// Package type_clean_backup implements the D03 schema slice for the
// type_clean_backup table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D03
// duplicate-category clean slice (server/service/catalog/typedupe), whose
// Cleaner writes one type_clean_backup row per clean run but deliberately does
// not create the table.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay, annex and ai_response_feedback — the F00 version ledger
// owns the full business-table lifecycle (apply in ascending version order,
// record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger,
// cannot roll back, and would silently drift the table away from the v11
// shape.
//
// The DDL mirrors v11 database/migrations/20261006000101_create_type_clean_backup_table.php
// (issue #266: v10 ResourceHub::cleanDuplicateTypes' runtime/log 备份文件改为
// 入库，无状态铁律). Each row stores the result of one duplicate-category
// clean: the deleted type rows, their deleted type_i18n rows, the submitted
// actions and the re-pointed counts. v11 column facts preserved
// (domains/03-catalog.md §B; table-owners.tsv row 41「保持业务语义，需核增量」—
// the increment check shows no later ALTER touches this table, migrations.tsv
// records 1 create / 0 dynamic / 1 explicit down):
//
//   - PK id INT UNSIGNED AUTO_INCREMENT (v11 `integer` + signed=>false +
//     identity=>true); no secondary index, no unique key (the table is
//     append-only, written once per clean and read by human audit).
//   - admin_id INT UNSIGNED NOT NULL DEFAULT 0 (软引用 the acting admin, no
//     foreign key).
//   - deleted_count INT UNSIGNED NOT NULL DEFAULT 0 (删除的分类数).
//   - payload JSON NOT NULL — the backup document
//     {types:[被删 type 行], i18n:[被删 type_i18n 行],
//     actions:[{keep_id,delete_ids}], repointed:{content,children,union_ids}}
//     (mirrors typedupe.BackupPayload exactly).
//   - created_at DATETIME NULL DEFAULT NULL (清理时间).
//   - No deleted_at (hard-delete style: the backup is a historical snapshot,
//     the type rows themselves are physically deleted — domains/03-catalog.md
//     §B「type 无软删列、直接物理删」).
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
package type_clean_backup

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the type_clean_backup table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (the current head is ai_response_feedback 20261016118102).
//
// The v11 Phinx number 20261006000101 predates the already-applied head and
// would be a backward gap-fill (rejected by versionledger as ErrOutOfOrder on
// any database already at the head), so — following the same continuing-version
// convention as service/schema/collect, annex, actor_i18n and the wave-13
// table-DDL siblings — this slice uses a ledger-ordering-only version strictly
// greater than the head. The v11 structural correspondence is by table shape
// and migration name, not by ledger version number; the integrator owns the
// final serial numbering (编号保留给整合人) and may renumber to keep the
// strict ascending order without changing this DDL.
const Version = 20261016118103

// migrationName mirrors the v11 migration class name
// (CreateTypeCleanBackupTable), narrowed to this slice's single table.
const migrationName = "create_type_clean_backup_table"

// typeCleanBackupUp is the MySQL 8.4 DDL for type_clean_backup, structurally
// identical to v11 database/migrations/20261006000101_create_type_clean_backup_table.php
// (the single create, no later ALTER). It is a single reentrant statement
// (CREATE TABLE IF NOT EXISTS) so a crash mid-apply can be self-healed by a
// later Up re-run.
var typeCleanBackupUp = []string{
	`CREATE TABLE IF NOT EXISTS type_clean_backup (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '备份 ID',
  admin_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '操作管理员 ID（软引用）',
  deleted_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '删除的分类数',
  payload JSON NOT NULL COMMENT '{types:[被删 type 行],i18n:[被删 type_i18n 行],actions:[{keep_id,delete_ids}],repointed:{content,children,union_ids}}',
  created_at DATETIME NULL DEFAULT NULL COMMENT '清理时间',
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='重复分类清理备份'`,
}

// typeCleanBackupDown undoes the type_clean_backup table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var typeCleanBackupDown = []string{
	`DROP TABLE IF EXISTS type_clean_backup`,
}

// Migrations returns the D03 type_clean_backup migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      typeCleanBackupUp,
			Down:    typeCleanBackupDown,
		},
	}
}
