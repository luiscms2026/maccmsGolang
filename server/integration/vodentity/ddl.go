// Package vodentity is the D02 integration slice that drives the existing
// service/vod/entity write entry (the single transaction owner for every vod
// write, `VodService.Create/Update`) against a real MySQL 8.4 database built
// from the authoritative v11 vod DDL.
//
// It owns no business rule: the rules live in service/vod/entity and the pure
// slices it reuses (publish / sources / plot). The only code written here is
// the MySQL schema (mirroring the v11 migrations) and the test orchestration.
// Three behaviors are pinned end to end on a real InnoDB server:
//
//  1. 建片 (create): a full create with play/down/plot/person/i18n children
//     persists every split-table row, and the `pic_screenshot JSON NULL`
//     column accepts a NULL from the *string field (the wave9 R03 P1 fix) —
//     which an SQLite/schema-mismatched test could not prove.
//  2. 重放 (replay): a synthetic MySQL deadlock (1213) on the first persist
//     attempt is retried by the service's DeadlockRetry, and the post-commit
//     side effects (cache bump / index sync / after-save hook) fire exactly
//     once — never once per retry.
//  3. 拆表失败回滚 (split-table rollback): a failure injected on a split-table
//     insert rolls back the whole transaction, including the main-table row and
//     every child row already written before the failing statement.
//
// The MySQL schema here is the integration contract only: the authoritative
// column types, nulls, defaults, collations and index names live in the
// project migrations (PHP database/migrations/20260910000004_create_vod_tables.php
// plus the later ALTERs merged in domains/02-vod.md §B). The `type` category
// table is reduced to the id/mid/pid columns the vod write path reads; the
// full type DDL belongs to D03/catalog.
//
// Tests are env-gated: set MYSQL_DSN to an isolated, synthetic MySQL 8.4
// instance (a dedicated database is created and dropped per test) and they
// run; unset, they skip rather than fail. No Valkey, cache, Meili or HTTP
// adapter is involved — the post-commit side effects are captured by an
// injected recorder, exactly as the entity service's PostCommit contract
// describes.
package vodentity

// schemaStatements is the MySQL DDL applied by createSchema: the `type`
// category view plus the eight vod tables the entity write path touches, and
// the two failure-injection helpers (a MyISAM counter that survives rollback,
// used to make the deadlock trigger fire only once).
var schemaStatements = []string{
	// `type` is reduced to the columns service/vod/entity reads under the
	// category shared lock (id/mid/pid). Full type DDL is D03/catalog scope.
	"CREATE TABLE `type` (" +
		"`id` INT UNSIGNED NOT NULL AUTO_INCREMENT," +
		"`mid` TINYINT UNSIGNED NOT NULL DEFAULT 1," +
		"`pid` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"PRIMARY KEY (`id`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci",

	"CREATE TABLE `vod` (" +
		"`id` INT UNSIGNED NOT NULL AUTO_INCREMENT," +
		"`type_id` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`type_id_1` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`group_id` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`name` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`sub` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`en` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`status` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`audit_remark` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`letter` CHAR(1) NOT NULL DEFAULT ''," +
		"`color` VARCHAR(6) NOT NULL DEFAULT ''," +
		"`pic` VARCHAR(1024) NOT NULL DEFAULT ''," +
		"`pic_thumb` VARCHAR(1024) NOT NULL DEFAULT ''," +
		"`pic_slide` VARCHAR(1024) NOT NULL DEFAULT ''," +
		"`pic_original` VARCHAR(1024) NOT NULL DEFAULT ''," +
		"`pic_screenshot` JSON NULL," +
		"`blurb` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`remarks` VARCHAR(100) NOT NULL DEFAULT ''," +
		"`pubdate` VARCHAR(100) NOT NULL DEFAULT ''," +
		"`published_at` DATETIME NULL DEFAULT NULL," +
		"`total` MEDIUMINT UNSIGNED NOT NULL DEFAULT 0," +
		"`serial` VARCHAR(20) NOT NULL DEFAULT '0'," +
		"`tv` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`weekday` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`area` VARCHAR(20) NOT NULL DEFAULT ''," +
		"`lang` VARCHAR(20) NOT NULL DEFAULT ''," +
		"`year` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`version` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`state` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`author` VARCHAR(60) NOT NULL DEFAULT ''," +
		"`jump_url` VARCHAR(150) NOT NULL DEFAULT ''," +
		"`tpl` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`tpl_play` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`tpl_down` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`is_end` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`is_locked` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`level` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`copyright` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`points` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`points_play` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`points_down` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`hits` INT UNSIGNED NOT NULL DEFAULT 0," +
		"`hits_day` INT UNSIGNED NOT NULL DEFAULT 0," +
		"`hits_week` INT UNSIGNED NOT NULL DEFAULT 0," +
		"`hits_month` INT UNSIGNED NOT NULL DEFAULT 0," +
		"`duration` VARCHAR(10) NOT NULL DEFAULT ''," +
		"`up` MEDIUMINT UNSIGNED NOT NULL DEFAULT 0," +
		"`down` MEDIUMINT UNSIGNED NOT NULL DEFAULT 0," +
		"`score` DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0," +
		"`score_all` MEDIUMINT UNSIGNED NOT NULL DEFAULT 0," +
		"`score_num` MEDIUMINT UNSIGNED NOT NULL DEFAULT 0," +
		"`try_see` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`douban_id` INT UNSIGNED NOT NULL DEFAULT 0," +
		"`douban_score` DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0," +
		"`reurl` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`pwd` VARCHAR(10) NOT NULL DEFAULT ''," +
		"`pwd_url` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`pwd_play` VARCHAR(10) NOT NULL DEFAULT ''," +
		"`pwd_play_url` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`pwd_down` VARCHAR(10) NOT NULL DEFAULT ''," +
		"`pwd_down_url` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`content` MEDIUMTEXT NULL," +
		"`has_plot` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`share_count` INT UNSIGNED NOT NULL DEFAULT 0," +
		"`hits_at` DATETIME NULL DEFAULT NULL," +
		"`made_at` DATETIME NULL DEFAULT NULL," +
		"`recycled_at` DATETIME NULL DEFAULT NULL," +
		"`created_at` DATETIME NULL DEFAULT NULL," +
		"`updated_at` DATETIME NULL DEFAULT NULL," +
		"PRIMARY KEY (`id`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci",

	"CREATE TABLE `vod_i18n` (" +
		"`vod_id` INT UNSIGNED NOT NULL," +
		"`lang` VARCHAR(12) NOT NULL," +
		"`name` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`sub` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`blurb` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`remarks` VARCHAR(100) NOT NULL DEFAULT ''," +
		"`content` MEDIUMTEXT NULL," +
		"`status` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`source` VARCHAR(10) NOT NULL DEFAULT 'manual'," +
		"`updated_at` DATETIME NULL DEFAULT NULL," +
		"PRIMARY KEY (`vod_id`, `lang`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci",

	"CREATE TABLE `vod_person` (" +
		"`id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT," +
		"`vod_id` INT UNSIGNED NOT NULL," +
		"`role` TINYINT UNSIGNED NOT NULL DEFAULT 1," +
		"`actor_id` INT UNSIGNED NOT NULL DEFAULT 0," +
		"`name` VARCHAR(100) NOT NULL DEFAULT ''," +
		"`sort` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"PRIMARY KEY (`id`)," +
		"UNIQUE KEY `uk_vod_role_name` (`vod_id`, `role`, `name`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci",

	"CREATE TABLE `vod_play_source` (" +
		"`id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT," +
		"`vod_id` INT UNSIGNED NOT NULL," +
		"`sid` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`flag` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`server` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`note` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`episode_num` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"PRIMARY KEY (`id`)," +
		"UNIQUE KEY `uk_vod_sid` (`vod_id`, `sid`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci",

	"CREATE TABLE `vod_play_url` (" +
		"`id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT," +
		"`vod_id` INT UNSIGNED NOT NULL," +
		"`source_id` BIGINT UNSIGNED NOT NULL," +
		"`sid` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`nid` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`name` VARCHAR(100) NOT NULL DEFAULT ''," +
		"`url` VARCHAR(1024) NOT NULL DEFAULT ''," +
		"PRIMARY KEY (`id`)," +
		"UNIQUE KEY `uk_vod_sid_nid` (`vod_id`, `sid`, `nid`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci",

	"CREATE TABLE `vod_down_source` (" +
		"`id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT," +
		"`vod_id` INT UNSIGNED NOT NULL," +
		"`sid` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`flag` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`server` VARCHAR(30) NOT NULL DEFAULT ''," +
		"`note` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`episode_num` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"PRIMARY KEY (`id`)," +
		"UNIQUE KEY `uk_vod_sid` (`vod_id`, `sid`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci",

	"CREATE TABLE `vod_down_url` (" +
		"`id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT," +
		"`vod_id` INT UNSIGNED NOT NULL," +
		"`source_id` BIGINT UNSIGNED NOT NULL," +
		"`sid` TINYINT UNSIGNED NOT NULL DEFAULT 0," +
		"`nid` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`name` VARCHAR(100) NOT NULL DEFAULT ''," +
		"`url` VARCHAR(1024) NOT NULL DEFAULT ''," +
		"PRIMARY KEY (`id`)," +
		"UNIQUE KEY `uk_vod_sid_nid` (`vod_id`, `sid`, `nid`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci",

	"CREATE TABLE `vod_plot` (" +
		"`id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT," +
		"`vod_id` INT UNSIGNED NOT NULL," +
		"`nid` SMALLINT UNSIGNED NOT NULL DEFAULT 0," +
		"`name` VARCHAR(255) NOT NULL DEFAULT ''," +
		"`detail` MEDIUMTEXT NULL," +
		"PRIMARY KEY (`id`)," +
		"UNIQUE KEY `uk_vod_nid` (`vod_id`, `nid`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci",

	// MyISAM counter: the deadlock trigger increments it before signalling, and
	// because MyISAM is non-transactional the increment survives the InnoDB
	// rollback — so the trigger fires exactly once across DeadlockRetry attempts.
	"CREATE TABLE `fi_deadlock_counter` (" +
		"`id` INT NOT NULL," +
		"`n` INT NOT NULL DEFAULT 0," +
		"PRIMARY KEY (`id`)" +
		") ENGINE=MyISAM DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci",
}
