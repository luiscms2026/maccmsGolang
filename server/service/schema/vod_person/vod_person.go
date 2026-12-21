// Package vod_person implements the D03 catalog schema slice for the
// vod_person table (影片-人物关联): an explicit, versioned DDL migration
// consumed by the shared server/service/schema/versionledger service. It
// mirrors the `vod_person` block of v11
// database/migrations/20260910000004_create_vod_tables.php.
package vod_person

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the vod_person table.
const Version = 20261221000003

const migrationName = "create_vod_person"

var vodPersonTableUp = []string{
	`CREATE TABLE IF NOT EXISTS vod_person (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '关联 ID',
  vod_id INT UNSIGNED NOT NULL COMMENT '影片 ID -> vod.id',
  role TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '1=演员 2=导演 3=编剧 4=幕后',
  actor_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=未匹配到 actor 表实体',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '原始姓名，未匹配时唯一依据',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '保留原逗号串中的顺序',
  PRIMARY KEY (id),
  UNIQUE KEY uk_vod_role_name (vod_id, role, name),
  KEY idx_actor (actor_id, role),
  KEY idx_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影片-人物关联'`,
}

var vodPersonTableDown = []string{`DROP TABLE IF EXISTS vod_person`}

// Migrations returns the D03 vod_person schema migration as a single-element list.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{Version: Version, Name: migrationName, Up: vodPersonTableUp, Down: vodPersonTableDown},
	}
}
