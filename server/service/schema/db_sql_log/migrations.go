package db_sql_log

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

const Version = 20261221000009
const migrationName = "create_db_sql_log_table"

var dbSqlLogUp = []string{`CREATE TABLE IF NOT EXISTS db_sql_log (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  admin_id INT UNSIGNED NOT NULL DEFAULT 0,
  admin_username VARCHAR(60) NOT NULL DEFAULT '',
  statement MEDIUMTEXT NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'pending' COMMENT 'pending/ok/failed/rejected',
  affected_rows INT NULL DEFAULT NULL,
  error_code VARCHAR(60) NULL DEFAULT NULL,
  error_message VARCHAR(300) NULL DEFAULT NULL,
  ip_truncated VARCHAR(45) NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL,
  finished_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (id),
  KEY idx_created_at (created_at),
  KEY idx_admin_id (admin_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='后台执行 SQL 语句全文审计'`}

var dbSqlLogDown = []string{`DROP TABLE IF EXISTS db_sql_log`}

func Migrations() []versionledger.Migration {
	return []versionledger.Migration{{Version: Version, Name: migrationName, Up: dbSqlLogUp, Down: dbSqlLogDown}}
}
