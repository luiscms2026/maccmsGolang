// Package update 的版本化迁移切片：update_site_state / update_task /
// update_audit 三张表。它们由 F00 版本账本显式 DDL 管理，不经 GORM
// AutoMigrate——与 schedule / bufferflush 同一套账本理由：AutoMigrate 无版本
// 账本、不可回滚，且会漂移出 v11 结构。
//
// DDL 结构对齐 v11 database/migrations/20261104173201_create_update_task_tables.php：
// update_site_state 每通道一行（PK channel）；update_task 的 task_id / nonce /
// (action,channel,version) 三组唯一键；update_audit 只记事件与摘要、不含密钥/正文。
// 站点安装授权 auto_install_security 按建表 DDL 默认 0；运行时由
// StateService.get 播种行为保证新行按 issue #1763 出厂值 1（与 v11 一致：迁移
// DDL 与 get() 的 INSERT 默认值不同是 v11 既有事实，此处如实保留）。
//
// 版本号：延续 businessMigrations 严格升序（open_app 20260920000101、
// adminbootstrap 20260921000101/02、schedule 20260922000101、buffer_flush_log
// 20260922000102、collect 202609230001xx、customschedule 20260924000101、sign
// 20260925000101/02/03），本包使用 20260925000104。整合人（initialize/schema_migration.go
// 的 businessMigrations）把 Migrations() 追加到 sign 之后；本包只提供
// 切片，不自行应用。
package update

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// UpdateTablesVersion is the ledger version of the update_* tables. It must be
// the next version in businessMigrations (strictly greater than the sign tables
// 20260925000103).
const UpdateTablesVersion = 20260925000104

const updateTablesName = "create_update_task_tables"

var updateTablesUp = []string{
	`CREATE TABLE IF NOT EXISTS update_site_state (
  channel VARCHAR(16) NOT NULL COMMENT 'stable/security',
  highest_sequence BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已接受清单的最高 sequence（防重放）',
  latest_version VARCHAR(64) NULL DEFAULT NULL COMMENT '最新可用版本',
  latest_severity VARCHAR(16) NULL DEFAULT NULL COMMENT 'security/normal',
  latest_published_at DATETIME NULL DEFAULT NULL,
  latest_expires_at DATETIME NULL DEFAULT NULL,
  manifest_sha256 VARCHAR(64) NULL DEFAULT NULL,
  trust_doc_sha256 VARCHAR(64) NULL DEFAULT NULL,
  trust_issued_at DATETIME NULL DEFAULT NULL,
  state VARCHAR(24) NOT NULL DEFAULT 'idle' COMMENT 'idle/available/up_to_date/check_failed/staged/install_queued/cancel_requested/cancelled',
  staged_version VARCHAR(64) NULL DEFAULT NULL,
  staged_sha256 VARCHAR(64) NULL DEFAULT NULL,
  staged_at DATETIME NULL DEFAULT NULL,
  install_task_id VARCHAR(26) NULL DEFAULT NULL,
  last_checked_at DATETIME NULL DEFAULT NULL,
  last_error VARCHAR(64) NULL DEFAULT NULL,
  auto_install_security TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '站点安装授权，默认 0',
  updated_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (channel)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='官方更新站点状态（每通道一行，issue #1732）'`,

	`CREATE TABLE IF NOT EXISTS update_task (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  task_id VARCHAR(26) NOT NULL COMMENT '任务标识',
  action VARCHAR(16) NOT NULL COMMENT 'install/cancel/rollback',
  channel VARCHAR(16) NOT NULL COMMENT 'stable/security',
  version VARCHAR(64) NOT NULL,
  sequence BIGINT UNSIGNED NOT NULL DEFAULT 0,
  artifact_sha256 VARCHAR(64) NOT NULL,
  manifest_sha256 VARCHAR(64) NOT NULL,
  manifest_envelope TEXT NOT NULL COMMENT '已验签清单信封（服务端存储，不接受请求传入）',
  requested_by INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '管理员 id；0=调度器/运维',
  deadline DATETIME NOT NULL,
  nonce VARCHAR(32) NOT NULL,
  status VARCHAR(24) NOT NULL DEFAULT 'queued',
  attempts INT UNSIGNED NOT NULL DEFAULT 0,
  claimed_by VARCHAR(64) NULL DEFAULT NULL COMMENT '宿主执行器标识（租约）',
  claimed_at DATETIME NULL DEFAULT NULL,
  heartbeat_at DATETIME NULL DEFAULT NULL COMMENT '租约心跳时间',
  error_code VARCHAR(64) NULL DEFAULT NULL,
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL,
  finished_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_task_id (task_id),
  UNIQUE KEY uk_nonce (nonce),
  UNIQUE KEY uk_action_channel_version (action, channel, version),
  KEY idx_status_id (status, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='官方更新受限任务行（宿主执行器消费，issue #1732）'`,

	`CREATE TABLE IF NOT EXISTS update_audit (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  event VARCHAR(48) NOT NULL,
  actor VARCHAR(64) NOT NULL,
  task_id VARCHAR(26) NULL DEFAULT NULL,
  version VARCHAR(64) NULL DEFAULT NULL,
  manifest_sha256 VARCHAR(64) NULL DEFAULT NULL,
  result VARCHAR(16) NOT NULL,
  error_code VARCHAR(64) NULL DEFAULT NULL,
  created_at DATETIME NOT NULL,
  PRIMARY KEY (id),
  KEY idx_created_at (created_at),
  KEY idx_task_id (task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='官方更新审计（协议 §12.3，不含密钥/正文）'`,
}

var updateTablesDown = []string{
	`DROP TABLE IF EXISTS update_audit`,
	`DROP TABLE IF EXISTS update_task`,
	`DROP TABLE IF EXISTS update_site_state`,
}

// Migrations returns the update_* versioned migration (single version, three
// tables), ascending after the buffer_flush_log table. The integrator appends
// it to businessMigrations().
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: UpdateTablesVersion,
			Name:    updateTablesName,
			Up:      updateTablesUp,
			Down:    updateTablesDown,
		},
	}
}
