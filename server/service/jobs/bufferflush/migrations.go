package bufferflush

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// BufferFlushLogVersion is the ledger version of the buffer_flush_log table.
// It continues the strictly-ascending businessMigrations list after the D16
// schedule tables (20260922000101) without reusing any existing number.
const BufferFlushLogVersion = 20260922000102

const bufferFlushLogName = "create_buffer_flush_log"

// bufferFlushLogUp is the MySQL 8.4 DDL for buffer_flush_log, aligned with v11
// 20260911000003_create_buffer_flush_log.php: composite primary key
// (batch_id, chunk_no) is the idempotency backstop, members is the JSON member
// list used for crash-recovery HDEL, cleaned_at is NULL until the Valkey side
// is cleaned, and the three indexes cover recoverUncleaned / cleanupOldLog.
var bufferFlushLogUp = []string{
	`CREATE TABLE IF NOT EXISTS buffer_flush_log (
  batch_id VARCHAR(40) NOT NULL COMMENT '本次刷写批次号',
  chunk_no INT UNSIGNED NOT NULL COMMENT '批次内的分块序号，从 0 起',
  name VARCHAR(40) NOT NULL COMMENT '缓冲名（注册表里的 name）',
  ` + "`rows`" + ` INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该分块写入的行数',
  members JSON NULL DEFAULT NULL COMMENT '该 chunk 提交时的 member 列表（JSON 数组），崩溃恢复按此精确重放 HDEL',
  cleaned_at DATETIME NULL DEFAULT NULL COMMENT 'HDEL 完成后的标记时间；NULL 表示业务数据已提交但 Valkey 侧清理还未完成',
  created_at DATETIME NULL DEFAULT NULL COMMENT '写入时间',
  PRIMARY KEY (batch_id, chunk_no),
  KEY idx_created (created_at),
  KEY idx_name_cleaned (name, cleaned_at),
  KEY idx_cleaned (cleaned_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='异步批量写入缓冲的刷写台账（精确一次去重）'`,
}

var bufferFlushLogDown = []string{
	`DROP TABLE IF EXISTS buffer_flush_log`,
}

// Migrations returns the buffer_flush_log versioned migration, ascending after
// the schedule tables. The integrator appends it to businessMigrations().
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: BufferFlushLogVersion,
			Name:    bufferFlushLogName,
			Up:      bufferFlushLogUp,
			Down:    bufferFlushLogDown,
		},
	}
}
