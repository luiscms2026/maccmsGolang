// Package contentseo registers the prerequisites for theme SEO after the
// existing production ledger. Standalone schema versions are not changed.
package contentseo

import (
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/art"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/manga"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/themedisplay"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

func Migrations() []versionledger.Migration {
	a, m, d := art.Migrations()[0], manga.Migrations()[0], themedisplay.Migrations()[0]
	a.Version, m.Version, d.Version = 20261223000001, 20261223000002, 20261223000003
	fields := versionledger.Migration{Version: 20261223000004, Name: "add_seo_fields_to_content_tables"}
	for _, table := range []string{"vod", "art", "manga"} {
		fields.Up = append(fields.Up, column(table, "seo_title", "blurb")...)
		fields.Up = append(fields.Up, column(table, "seo_des", "seo_title")...)
		fields.Down = append(fields.Down, column(table, "seo_des", "")...)
		fields.Down = append(fields.Down, column(table, "seo_title", "")...)
	}
	return []versionledger.Migration{a, m, d, fields, {Version: 20261223000005, Name: "create_seo_ai_result_table", Up: []string{resultDDL}, Down: []string{"DROP TABLE IF EXISTS seo_ai_result"}}}
}

// MySQL implicitly commits DDL. Guard each column separately so a crash
// between ALTER and ledger insert is replayable on the pinned connection.
func column(table, name, after string) []string {
	op, exists := "DROP COLUMN "+name, "EXISTS"
	if after != "" {
		op = "ADD COLUMN " + name + " VARCHAR(255) NOT NULL DEFAULT '' AFTER " + after
		exists = "NOT EXISTS"
	}
	ddl := strings.ReplaceAll("ALTER TABLE "+table+" "+op, "'", "''")
	return []string{fmt.Sprintf(`SET @seo_ddl = IF(%s (SELECT 1 FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='%s' AND column_name='%s'), '%s', 'DO 0')`, exists, table, name, ddl), "PREPARE seo_stmt FROM @seo_ddl", "EXECUTE seo_stmt", "DEALLOCATE PREPARE seo_stmt"}
}

// v11 20260910000013_create_search_seo_ai_tables.php:27-46.
const resultDDL = `CREATE TABLE IF NOT EXISTS seo_ai_result (
 id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
 mid TINYINT UNSIGNED NOT NULL DEFAULT 0,
 rid INT UNSIGNED NOT NULL DEFAULT 0,
 obj_uuid CHAR(36) NOT NULL DEFAULT '',
 lang VARCHAR(12) NOT NULL DEFAULT '',
 title VARCHAR(255) NOT NULL DEFAULT '',
 keywords VARCHAR(500) NOT NULL DEFAULT '',
 description VARCHAR(500) NOT NULL DEFAULT '',
 provider VARCHAR(32) NOT NULL DEFAULT '',
 model VARCHAR(64) NOT NULL DEFAULT '',
 source_hash CHAR(40) NOT NULL DEFAULT '',
 error VARCHAR(255) NOT NULL DEFAULT '',
 status TINYINT UNSIGNED NOT NULL DEFAULT 1,
 created_at DATETIME NULL, updated_at DATETIME NULL,
 UNIQUE KEY uk_obj_lang(mid,rid,lang), KEY idx_uuid(mid,obj_uuid), KEY idx_updated(updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci`
