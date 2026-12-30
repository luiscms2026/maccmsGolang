package domain

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

const Version = 20261221000010
const migrationName = "create_domain_table"

var domainUp = []string{`CREATE TABLE IF NOT EXISTS domain (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT,
  domain VARCHAR(255) NOT NULL COMMENT '归一化后的域名',
  bind_type VARCHAR(10) NOT NULL COMMENT 'site/type/topic/mobile',
  bind_id INT UNSIGNED NULL DEFAULT NULL,
  status TINYINT UNSIGNED NOT NULL DEFAULT 1,
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0,
  created_at DATETIME NULL DEFAULT NULL,
  updated_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_domain (domain),
  KEY idx_status_sort (status, sort),
  KEY idx_bind (bind_type, bind_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='域名绑定'`}

var domainDown = []string{`DROP TABLE IF EXISTS domain`}

func Migrations() []versionledger.Migration {
	return []versionledger.Migration{{Version: Version, Name: migrationName, Up: domainUp, Down: domainDown}}
}
