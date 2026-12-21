// Package role implements the D03 catalog schema slice for the role table
// (影视角色，非后台权限角色): an explicit, versioned DDL migration consumed by
// the shared server/service/schema/versionledger service.
//
// The DDL mirrors the `role` block of v11
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// structurally, with the 20260912000001 recycled_at ALTER merged (the same
// recycle-bin column contract as actor/art/vod/manga). The v11 migration file
// also creates actor / actor_i18n / role_i18n / topic / website / live; those
// are separate slices and must use distinct versions.
package role

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the role table. It is distinct from every
// other schema package version.
const Version = 20261221000001

const migrationName = "create_role_table"

var roleTableUp = []string{
	`CREATE TABLE IF NOT EXISTS role (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '角色 ID',
  vod_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '所属影片（v10 role_rid）',
  actor_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '扮演者，0=仅有姓名',
  actor_name VARCHAR(255) NOT NULL DEFAULT '' COMMENT 'v10 role_actor 原文',
  name VARCHAR(255) NOT NULL DEFAULT '' COMMENT '角色名',
  en VARCHAR(255) NOT NULL DEFAULT '' COMMENT '英文名/URL 别名',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '状态 0=待审 1=已审',
  is_locked TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '锁定 0=否 1=是',
  letter CHAR(1) NOT NULL DEFAULT '' COMMENT '名称首字母',
  color VARCHAR(6) NOT NULL DEFAULT '' COMMENT '标题颜色',
  remarks VARCHAR(100) NOT NULL DEFAULT '' COMMENT '角色备注',
  pic VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '角色剧照 URL',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '同一影片内的角色排序',
  level TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '推荐级别',
  hits INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '总点击量',
  hits_day INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '日点击量',
  hits_week INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '周点击量',
  hits_month INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '月点击量',
  score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0 COMMENT '平均评分 0.0-10.0',
  score_all MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '评分总和',
  score_num MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '评分人次',
  up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '顶数',
  down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '踩数',
  tpl VARCHAR(30) NOT NULL DEFAULT '' COMMENT '独立模板文件名',
  jump_url VARCHAR(150) NOT NULL DEFAULT '' COMMENT '跳转 URL',
  content TEXT NULL DEFAULT NULL COMMENT '角色介绍（HTML）',
  hits_at DATETIME NULL DEFAULT NULL COMMENT '最近点击时间',
  made_at DATETIME NULL DEFAULT NULL COMMENT '静态页生成时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT '入库时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '资料更新时间',
  recycled_at DATETIME NULL DEFAULT NULL COMMENT '进回收站时间，NULL=正常（20260912000001 合并）',
  PRIMARY KEY (id),
  KEY idx_vod (vod_id, sort),
  KEY idx_actor (actor_id),
  KEY idx_name (name(64)),
  KEY idx_letter (letter),
  KEY idx_level (level, status),
  KEY idx_recycle (recycled_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='影视角色（非后台权限角色）'`,
}

var roleTableDown = []string{`DROP TABLE IF EXISTS role`}

// Migrations returns the D03 role schema migration as a single-element list.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{Version: Version, Name: migrationName, Up: roleTableUp, Down: roleTableDown},
	}
}
