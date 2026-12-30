// Package admin implements the D01 `admin` table schema slice (v11
// database/migrations/20260910000002_create_admin_tables.php, the admin block).
// Explicit versioned DDL, never GORM AutoMigrate. Final ledger version is the
// integrator's; this placeholder ordering-only version is unique within SCHEMA01.
package admin

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

const Version = 20261221000001
const migrationName = "create_admin_table"

var adminUp = []string{`CREATE TABLE IF NOT EXISTS admin (
  id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '管理员 ID',
  name VARCHAR(30) NOT NULL DEFAULT '' COMMENT '登录账号',
  password VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'password_hash()',
  random CHAR(32) NOT NULL DEFAULT '' COMMENT '口令盐值/会话随机串',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=禁用 1=正常',
  auth JSON NULL DEFAULT NULL COMMENT '权限节点数组（v10 admin_auth 逗号串）',
  lang VARCHAR(10) NOT NULL DEFAULT '' COMMENT '后台界面语言，空=站点默认',
  login_at DATETIME NULL DEFAULT NULL,
  login_ip VARCHAR(45) NOT NULL DEFAULT '',
  login_count INT UNSIGNED NOT NULL DEFAULT 0,
  last_login_at DATETIME NULL DEFAULT NULL,
  last_login_ip VARCHAR(45) NOT NULL DEFAULT '',
  created_at DATETIME NULL DEFAULT NULL,
  updated_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='后台管理员'`}

var adminDown = []string{`DROP TABLE IF EXISTS admin`}

func Migrations() []versionledger.Migration {
	return []versionledger.Migration{{Version: Version, Name: migrationName, Up: adminUp, Down: adminDown}}
}
