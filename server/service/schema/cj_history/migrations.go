package cj_history

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

const Version = 20261221000007
const migrationName = "create_cj_history_table"

var cjHistoryUp = []string{`CREATE TABLE IF NOT EXISTS cj_history (
  md5 CHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '已采集 URL 指纹',
  created_at DATETIME NULL DEFAULT NULL COMMENT '采集时间，用于过期清理',
  PRIMARY KEY (md5)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='采集去重历史'`}

var cjHistoryDown = []string{`DROP TABLE IF EXISTS cj_history`}

func Migrations() []versionledger.Migration {
	return []versionledger.Migration{{Version: Version, Name: migrationName, Up: cjHistoryUp, Down: cjHistoryDown}}
}
