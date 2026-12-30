package initialize

import (
	chatmessage "github.com/flipped-aurora/gin-vue-admin/server/service/schema/chat_message"
	contentunlock "github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_unlock"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/downloader"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/gbook"
	history "github.com/flipped-aurora/gin-vue-admin/server/service/schema/url_rule_history"
	userfollow "github.com/flipped-aurora/gin-vue-admin/server/service/schema/user_follow"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

func frontendMigrations() []versionledger.Migration {
	return []versionledger.Migration{
		adminMigration(20261226000001, gbook.Migrations()),
		adminMigration(20261226000002, history.Migrations()),
		{Version: 20261226000003, Name: "create_plugin_table", Up: []string{`CREATE TABLE IF NOT EXISTS plugin (
 id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
 slug VARCHAR(64) NOT NULL,
 name VARCHAR(100) NOT NULL DEFAULT '',
 version VARCHAR(20) NOT NULL DEFAULT '',
 author VARCHAR(100) NOT NULL DEFAULT '',
 status TINYINT UNSIGNED NOT NULL DEFAULT 0,
 hooks_snapshot TEXT NOT NULL,
 installed_at DATETIME NULL,
 updated_at DATETIME NULL,
 UNIQUE KEY uk_plugin_slug (slug)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`}, Down: []string{"DROP TABLE IF EXISTS plugin"}},
		adminMigration(20261226000004, downloader.Migrations()),
		{Version: 20261226000005, Name: "create_player_table", Up: []string{`CREATE TABLE IF NOT EXISTS player (
 id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,code VARCHAR(30) NOT NULL DEFAULT '',
 name VARCHAR(60) NOT NULL DEFAULT '',show_name VARCHAR(60) NOT NULL DEFAULT '',
 status TINYINT UNSIGNED NOT NULL DEFAULT 1,sort SMALLINT UNSIGNED NOT NULL DEFAULT 0,
 target TINYINT UNSIGNED NOT NULL DEFAULT 0,parse_url VARCHAR(255) NOT NULL DEFAULT '',
 is_parse TINYINT UNSIGNED NOT NULL DEFAULT 0,tip VARCHAR(255) NOT NULL DEFAULT '',
 options JSON NULL,created_at DATETIME NULL,updated_at DATETIME NULL,
 UNIQUE KEY uk_code(code),KEY idx_status_sort(status,sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`}, Down: []string{"DROP TABLE IF EXISTS player"}},
		{Version: 20261226000006, Name: "create_play_server_table", Up: []string{`CREATE TABLE IF NOT EXISTS play_server (
 id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,code VARCHAR(30) NOT NULL DEFAULT '',
 name VARCHAR(60) NOT NULL DEFAULT '',status TINYINT UNSIGNED NOT NULL DEFAULT 1,
 sort SMALLINT UNSIGNED NOT NULL DEFAULT 0,options JSON NULL,created_at DATETIME NULL,updated_at DATETIME NULL,
 UNIQUE KEY uk_code(code),KEY idx_status_sort(status,sort)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`}, Down: []string{"DROP TABLE IF EXISTS play_server"}},
		adminMigration(20261226000007, contentunlock.Migrations()),
		adminMigration(20261227000001, userfollow.Migrations()),
		adminMigration(20261227000002, chatmessage.Migrations()),
		{Version: 20261227000003, Name: "create_dynamic_table", Up: []string{`CREATE TABLE IF NOT EXISTS dynamic (
 id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
 user_id INT UNSIGNED NOT NULL DEFAULT 0, type VARCHAR(20) NOT NULL DEFAULT '',
 mid TINYINT UNSIGNED NOT NULL DEFAULT 0,rid INT UNSIGNED NOT NULL DEFAULT 0,
 pid BIGINT UNSIGNED NOT NULL DEFAULT 0,text VARCHAR(500) NOT NULL DEFAULT '',
 extra JSON NULL,created_at DATETIME NULL,
 KEY idx_user_time(user_id,created_at),KEY idx_obj(mid,rid),KEY idx_type_time(type,created_at)
 ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`}, Down: []string{"DROP TABLE IF EXISTS dynamic"}},
	}
}
