package ai_task

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

const Version = 20261221000004
const migrationName = "create_ai_task_table"

var aiTaskUp = []string{`CREATE TABLE IF NOT EXISTS ai_task (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=queued 1=processing 2=done 3=failed',
  driver VARCHAR(20) NOT NULL,
  model VARCHAR(100) NOT NULL,
  prompt MEDIUMTEXT NOT NULL,
  prompt_version VARCHAR(40) NOT NULL,
  max_output_tokens INT UNSIGNED NOT NULL,
  output MEDIUMTEXT NULL DEFAULT NULL,
  output_tokens INT UNSIGNED NULL DEFAULT NULL,
  cost_cents INT UNSIGNED NULL DEFAULT NULL,
  error TEXT NULL DEFAULT NULL,
  attempts INT UNSIGNED NOT NULL DEFAULT 0,
  context VARCHAR(500) NULL DEFAULT NULL,
  created_at DATETIME NULL DEFAULT NULL,
  updated_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (id),
  KEY idx_status (status),
  KEY idx_created_at (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='AI 调用任务'`}

var aiTaskDown = []string{`DROP TABLE IF EXISTS ai_task`}

func Migrations() []versionledger.Migration {
	return []versionledger.Migration{{Version: Version, Name: migrationName, Up: aiTaskUp, Down: aiTaskDown}}
}
