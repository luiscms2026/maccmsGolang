// Package contentcheckrun implements the D02 schema slice for the
// content_check_run table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the structural counterpart of v11
// database/migrations/20261025130001_create_content_check_run_table.php.
//
// The table is the content-check daily-probe cursor + reentrancy lease lock
// (v11 issue #1456, replacing v10 `data/content_check_log/.cursor.json` and
// `.run.lock` with a cluster-stateless single row): exactly one row (`id=1`)
// whose `cursor` JSON holds `{date, idx, last_id, done, stat}` and whose
// `locked_until` holds the lease expiry unix seconds (0 = unlocked). The
// ContentCheckRunService acquire/renew/release-lock path conditionally updates
// `locked_until`, so the column is NOT NULL with default 0 and the PK is the
// fixed id (NOT auto-increment, matching v11 `'id' => false`).
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/openapp —
// the F00 version ledger owns the full business-table lifecycle (apply in
// ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// Reentrancy: MySQL DDL is not transactional, and v11's up() both creates the
// table and seeds the id=1 row ("判 hasTable 再建、判行存在再插"). The Go side
// therefore carries two reentrant statements — CREATE TABLE IF NOT EXISTS and
// INSERT IGNORE on the id primary key — so a crash mid-apply self-heals on a
// later Up re-run and replay never duplicates the single row, matching
// versionledger.GormStore's crash-consistency strategy. No subsequent ALTER
// touches content_check_run (the final shape is the four columns below), so
// there is nothing to merge.
//
// Out of scope by design: content_check_log (v11
// 20261023142301_add_content_check_columns_and_log_table.php) is the sibling
// table owned by the separate schema slice server/service/schema/content_check_log
// (task F01139); the check_* columns that migration adds to vod/art/manga are
// D02/D03 data-column ALTERs, not this table.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations.
package contentcheckrun

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the content_check_run table, matching the
// v11 migration 20261025130001_create_content_check_run_table.php for
// cross-reference. It is strictly greater than the versions already applied in
// businessMigrations (head 20260925000104) and sorts after the sibling
// content_check_log slice (v11 20261023142301), so no backward gap-fill. It
// must be unique within the integrator's serial migration ordering.
const Version = 20261025130001

// migrationName mirrors the v11 migration class name.
const migrationName = "create_content_check_run_table"

// contentCheckRunUp is the MySQL 8.4 DDL for content_check_run, structurally
// identical to v11 database/migrations/20261025130001_create_content_check_run_table.php:
//
//	PK id (unsigned int, NOT auto-increment, fixed to 1)
//	cursor json null default null — {date, idx, last_id, done, stat}
//	locked_until int unsigned not null default 0 — lease expiry unix, 0 = unlocked
//	updated_at datetime null default null
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// `cursor` is a MySQL reserved word, so the column identifier is backtick-quoted
// exactly as v11's Phinx-generated DDL quotes it (the real column name stays
// `cursor`, matching ContentCheckRunService's raw SQL). A double-quoted Go
// string is used because a raw string literal cannot contain a backtick.
var contentCheckRunUp = []string{
	"CREATE TABLE IF NOT EXISTS content_check_run (\n" +
		"  id INT UNSIGNED NOT NULL COMMENT '固定为 1',\n" +
		"  `cursor` JSON NULL DEFAULT NULL COMMENT '{date, idx, last_id, done, stat}',\n" +
		"  locked_until INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '租约锁到期时间（unix），0 表示未加锁',\n" +
		"  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',\n" +
		"  PRIMARY KEY (id)\n" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='资源检测每日探测游标与租约锁（恒一行）'",
}

// contentCheckRunSeedUp is the reentrant seed of the single id=1 row, matching
// v11's "判行存在再插" and the ContentCheckRunService::ensureRow() fallback
// (both INSERT IGNORE on the id primary key). Replay skips the insert instead
// of failing or duplicating.
var contentCheckRunSeedUp = []string{
	"INSERT IGNORE INTO content_check_run (id, `cursor`, locked_until, updated_at) VALUES (1, NULL, 0, NOW())",
}

// contentCheckRunStatements is the full Up statement list: create the table,
// then seed the single id=1 row (same single connection, see
// initialize.runSchemaMigrations).
func contentCheckRunStatements() []string {
	up := make([]string, 0, len(contentCheckRunUp)+len(contentCheckRunSeedUp))
	up = append(up, contentCheckRunUp...)
	up = append(up, contentCheckRunSeedUp...)
	return up
}

// contentCheckRunDown undoes the table (and therefore the single row). It is
// reversible (versionledger RollbackLast can remove the head version).
var contentCheckRunDown = []string{
	`DROP TABLE IF EXISTS content_check_run`,
}

// Migrations returns the D02 content_check_run migration in ascending version
// order (a single version: create table + seed single row). It is the single,
// actually-callable registration entry for this package: the integrator
// concatenates the result into its serial DDL ordering and applies it with
// versionledger.Service.Up. The table is created by explicit DDL, never by
// GORM AutoMigrate.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      contentCheckRunStatements(),
			Down:    contentCheckRunDown,
		},
	}
}
