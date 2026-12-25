package ai_member_image

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

const Version = 20261221000003
const migrationName = "create_ai_member_image_table"

var aiMemberImageUp = []string{`CREATE TABLE IF NOT EXISTS ai_member_image (
  task_id BIGINT UNSIGNED NOT NULL COMMENT 'ai_task.id',
  user_id INT UNSIGNED NOT NULL COMMENT '会员 ID',
  ledger_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  thread_id VARCHAR(64) NULL DEFAULT NULL,
  created_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (task_id),
  KEY idx_user_task (user_id, task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='会员 AI 文生图任务归属'`}

var aiMemberImageDown = []string{`DROP TABLE IF EXISTS ai_member_image`}

func Migrations() []versionledger.Migration {
	return []versionledger.Migration{{Version: Version, Name: migrationName, Up: aiMemberImageUp, Down: aiMemberImageDown}}
}
