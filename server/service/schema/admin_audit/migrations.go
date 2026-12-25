package admin_audit

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

const Version = 20261221000002
const migrationName = "create_admin_audit_table"

var adminAuditUp = []string{`CREATE TABLE IF NOT EXISTS admin_audit (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  admin_id INT UNSIGNED NOT NULL DEFAULT 0,
  admin_username VARCHAR(60) NOT NULL DEFAULT '',
  action VARCHAR(100) NOT NULL DEFAULT '',
  target_mid INT NULL DEFAULT NULL,
  target_rid INT NULL DEFAULT NULL,
  target_resource VARCHAR(60) NULL DEFAULT NULL,
  target_id INT NULL DEFAULT NULL,
  request_summary JSON NULL DEFAULT NULL,
  success TINYINT UNSIGNED NOT NULL DEFAULT 1,
  error_code VARCHAR(60) NULL DEFAULT NULL,
  ip_truncated VARCHAR(45) NOT NULL DEFAULT '',
  ua_category VARCHAR(20) NOT NULL DEFAULT 'unknown',
  created_at DATETIME NOT NULL,
  PRIMARY KEY (id),
  KEY idx_created_at (created_at),
  KEY idx_admin_id (admin_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='后台管理员操作审计'`}

var adminAuditDown = []string{`DROP TABLE IF EXISTS admin_audit`}

func Migrations() []versionledger.Migration {
	return []versionledger.Migration{{Version: Version, Name: migrationName, Up: adminAuditUp, Down: adminAuditDown}}
}
