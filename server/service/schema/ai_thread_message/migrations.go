package ai_thread_message

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

const Version = 20261221000005
const migrationName = "create_ai_thread_message_table"

var aiThreadMessageUp = []string{`CREATE TABLE IF NOT EXISTS ai_thread_message (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  thread_id BIGINT UNSIGNED NOT NULL,
  response_id VARCHAR(40) NOT NULL DEFAULT '',
  role VARCHAR(16) NOT NULL COMMENT 'user / assistant',
  content MEDIUMTEXT NOT NULL,
  payload JSON NULL DEFAULT NULL,
  context JSON NULL DEFAULT NULL,
  created_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (id),
  KEY idx_thread (thread_id, id),
  KEY idx_response (response_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='AI 找片会话消息'`}

var aiThreadMessageDown = []string{`DROP TABLE IF EXISTS ai_thread_message`}

func Migrations() []versionledger.Migration {
	return []versionledger.Migration{{Version: Version, Name: migrationName, Up: aiThreadMessageUp, Down: aiThreadMessageDown}}
}
