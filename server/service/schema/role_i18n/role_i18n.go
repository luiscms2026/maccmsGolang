// Package role_i18n implements the D03 catalog schema slice for the role_i18n
// table (角色译文): an explicit, versioned DDL migration consumed by the shared
// server/service/schema/versionledger service. It mirrors the `role_i18n` block
// of v11 database/migrations/20260910000007_create_actor_topic_website_live_tables.php.
package role_i18n

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the role_i18n table.
const Version = 20261221000002

const migrationName = "create_role_i18n"

var roleI18nTableUp = []string{
	`CREATE TABLE IF NOT EXISTS role_i18n (
  role_id INT UNSIGNED NOT NULL COMMENT '角色 ID -> role.id',
  lang VARCHAR(12) NOT NULL COMMENT '语言代码 zh-Hans/zh-Hant/en/ja/ko/de/es/fr/pt',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '该语言下的角色名',
  remarks VARCHAR(100) NOT NULL DEFAULT '' COMMENT '该语言下的备注',
  content TEXT NULL DEFAULT NULL COMMENT '该语言下的角色介绍',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '译文状态 0=机翻未校对 1=人工已校对',
  source VARCHAR(10) NOT NULL DEFAULT 'manual' COMMENT '译文来源 manual=人工 mt=机器翻译',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '译文更新时间',
  PRIMARY KEY (role_id, lang)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='角色译文'`,
}

var roleI18nTableDown = []string{`DROP TABLE IF EXISTS role_i18n`}

// Migrations returns the D03 role_i18n schema migration as a single-element list.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{Version: Version, Name: migrationName, Up: roleI18nTableUp, Down: roleI18nTableDown},
	}
}
