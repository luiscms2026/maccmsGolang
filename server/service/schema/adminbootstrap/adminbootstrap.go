// Package adminbootstrap implements the F00 「受控首管初始化」 schema slice: two
// explicit, versioned DDL migrations consumed by the shared versionledger
// service (server/service/schema/versionledger). They close the schema
// prerequisites that the controlled first-super-admin boundary
// (server/service/cmsadmin/bootstrap) needs before it can run against the real
// GVA schema:
//
//   - admin_audit (20260921000101): the admin operation audit table, structurally
//     identical to v11 database/migrations/20260921000101_create_admin_audit_table.php.
//     bootstrap.Initialize writes the system "admin:create" audit row into this
//     table inside its transaction; without the table the transaction rolls back
//     and the controlled path cannot complete.
//   - sys_users.username UNIQUE KEY (20260921000102): the v11 admin.name UK
//     (uk_name) backstop that makes racing first-boot initializations converge to
//     at most one super-admin. GVA's SysUser AutoMigrate only creates a non-unique
//     index on username (server/model/system/sys_user.go tags it "index"), and the
//     model directory is outside the integrator's write scope, so the UNIQUE key is
//     added here by explicit, versioned DDL rather than by editing the model.
//
// Why explicit DDL, not AutoMigrate: same rationale as service/schema/openapp —
// the F00 version ledger owns the full business-table lifecycle (apply in ascending
// version order, record each version, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger and cannot roll back.
//
// Reentrancy: MySQL DDL is not transactional. Every Up statement is therefore
// reentrant so a crash after the ALTER but before the version record self-heals on
// a later Up re-run (matching versionledger.GormStore's crash-consistency
// strategy). MySQL 8.4 has no "ADD UNIQUE KEY IF NOT EXISTS" (that is MariaDB),
// so the username UNIQUE key is guarded by an information_schema.STATISTICS check
// driven through a prepared statement.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it.
package adminbootstrap

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the admin_audit table, matching the v11
// migration 20260921000101_create_admin_audit_table.php for cross-reference.
// VersionUsernameUK is the username UNIQUE KEY version (no direct v11 migration
// to mirror: v11 creates admin.name with uk_name inline in create_admin_tables,
// while GVA's sys_users is AutoMigrated, so the UK is applied here as a follow-up
// version). Both must be unique within the integrator's serial migration ordering.
const (
	Version           = 20260921000101
	VersionUsernameUK = 20260921000102
)

const (
	adminAuditName = "create_admin_audit_table"
	usernameUKName = "add_sys_users_username_unique"
)

// adminAuditUp is the MySQL 8.4 DDL for admin_audit, structurally identical to
// v11 20260921000101_create_admin_audit_table.php and to the schema the
// bootstrap Service's own MySQL integration test (server/integration/bootstrap)
// exercises against. The only divergence from the v11 Phinx "datetime" columns
// is DATETIME(3): bootstrap.insertBootstrapAudit writes time.Now() with
// sub-second precision, so DATETIME(3) preserves it instead of truncating. It
// is a single reentrant statement (CREATE TABLE IF NOT EXISTS).
var adminAuditUp = []string{
	`CREATE TABLE IF NOT EXISTS admin_audit (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '审计行 ID',
  admin_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '管理员 ID（快照时刻）',
  admin_username VARCHAR(60) NOT NULL DEFAULT '' COMMENT '管理员账号快照，账号改名/删除后仍可读',
  action VARCHAR(100) NOT NULL DEFAULT '' COMMENT '<Controller>/<action>，如 Vod/update',
  target_mid INT NULL DEFAULT NULL COMMENT '目标内容类型 id（与 target_rid 成对出现，二选一寻址方式之一）',
  target_rid INT NULL DEFAULT NULL COMMENT '目标行 id（配合 target_mid）',
  target_resource VARCHAR(60) NULL DEFAULT NULL COMMENT '目标资源名（控制器名派生，mid/rid 缺失时使用）',
  target_id INT NULL DEFAULT NULL COMMENT '目标资源 id（配合 target_resource，取路由 :id 参数）',
  request_summary JSON NULL DEFAULT NULL COMMENT '脱敏后的请求体（白名单策略）',
  success TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '0=失败 1=成功（HTTP 状态码 < 400）',
  error_code VARCHAR(60) NULL DEFAULT NULL COMMENT '失败时的 ErrorCode 取值，成功恒为 NULL',
  ip_truncated VARCHAR(45) NOT NULL DEFAULT '' COMMENT '截断后来源 IP，不是原始 IP',
  ua_category VARCHAR(20) NOT NULL DEFAULT 'unknown' COMMENT '归一化 UA 类别，不存原始 User-Agent',
  created_at DATETIME(3) NOT NULL COMMENT '操作时间',
  PRIMARY KEY (id),
  KEY idx_created_at (created_at),
  KEY idx_admin_id (admin_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='后台管理员操作审计（阶段17A，只追加）'`,
}

// adminAuditDown undoes the admin_audit table. It is reversible.
var adminAuditDown = []string{
	`DROP TABLE IF EXISTS admin_audit`,
}

// usernameUKUp adds the UNIQUE KEY uk_sys_users_username on sys_users.username
// when it is absent. It is guarded by an information_schema.STATISTICS lookup
// so a crash after the ALTER but before the version record self-heals on a
// later Up re-run (MySQL 8.4 has no idempotent ADD UNIQUE KEY syntax).
var usernameUKUp = []string{
	`SET @mgo_add_username_uk = (SELECT IF(COUNT(*) = 0, 1, 0) FROM information_schema.STATISTICS WHERE table_schema = DATABASE() AND table_name = 'sys_users' AND index_name = 'uk_sys_users_username')`,
	`SET @mgo_username_uk_sql = IF(@mgo_add_username_uk = 1, 'ALTER TABLE sys_users ADD UNIQUE KEY uk_sys_users_username (username)', 'SELECT 1')`,
	`PREPARE mgo_username_uk_stmt FROM @mgo_username_uk_sql`,
	`EXECUTE mgo_username_uk_stmt`,
	`DEALLOCATE PREPARE mgo_username_uk_stmt`,
}

// usernameUKDown removes the UNIQUE KEY uk_sys_users_username when it is
// present, restoring GVA's original non-unique username index. Also reentrant.
var usernameUKDown = []string{
	`SET @mgo_drop_username_uk = (SELECT IF(COUNT(*) > 0, 1, 0) FROM information_schema.STATISTICS WHERE table_schema = DATABASE() AND table_name = 'sys_users' AND index_name = 'uk_sys_users_username')`,
	`SET @mgo_drop_username_uk_sql = IF(@mgo_drop_username_uk = 1, 'ALTER TABLE sys_users DROP INDEX uk_sys_users_username', 'SELECT 1')`,
	`PREPARE mgo_drop_username_uk_stmt FROM @mgo_drop_username_uk_sql`,
	`EXECUTE mgo_drop_username_uk_stmt`,
	`DEALLOCATE PREPARE mgo_drop_username_uk_stmt`,
}

// Migrations returns the adminbootstrap migrations in ascending version order
// (admin_audit, then the username UNIQUE KEY). It is the single, actually-callable
// registration entry for this package; the integrator concatenates the result
// into its serial DDL ordering after service/schema/openapp.Migrations().
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    adminAuditName,
			Up:      adminAuditUp,
			Down:    adminAuditDown,
		},
		{
			Version: VersionUsernameUK,
			Name:    usernameUKName,
			Up:      usernameUKUp,
			Down:    usernameUKDown,
		},
	}
}
