package buffer_flush_log

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

const Version = 20261221000006
const migrationName = "create_buffer_flush_log_table"

var bufferFlushLogUp = []string{`CREATE TABLE IF NOT EXISTS buffer_flush_log (
  batch_id VARCHAR(40) NOT NULL,
  chunk_no INT UNSIGNED NOT NULL,
  name VARCHAR(40) NOT NULL,
  rows INT UNSIGNED NOT NULL DEFAULT 0,
  members JSON NULL DEFAULT NULL,
  cleaned_at DATETIME NULL DEFAULT NULL,
  created_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (batch_id, chunk_no),
  KEY idx_created (created_at),
  KEY idx_name_cleaned (name, cleaned_at),
  KEY idx_cleaned (cleaned_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='异步批量写入缓冲的刷写台账'`}

var bufferFlushLogDown = []string{`DROP TABLE IF EXISTS buffer_flush_log`}

func Migrations() []versionledger.Migration {
	return []versionledger.Migration{{Version: Version, Name: migrationName, Up: bufferFlushLogUp, Down: bufferFlushLogDown}}
}
