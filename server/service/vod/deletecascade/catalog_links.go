package deletecascade

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// midVod is the content-module id for vod carried by content_tag.mid /
// content_class.mid (v11 MeiliMid::VOD = 1). The D03 catalog packages
// (service/catalog/content, service/catalog/relations) own the same numbering;
// this package pins only the one value the cascade needs so it need not import
// an unowned D03 model.
const midVod int8 = 1

// Table names of the two D03 association tables the cascade clears. They are
// the authoritative strings for both the GORM models' TableName and the
// existence check the cascade performs before deleting.
const (
	contentTagTable   = "content_tag"
	contentClassTable = "content_class"
)

// contentTag is the minimal GORM model for the D03 `content_tag` association
// table (v11 database/migrations/20260910000003_create_taxonomy_tables.php):
// composite primary key (mid, rid, tag_id), sort numbered from 1. Only the
// columns the cascade deletes against are modelled; the table itself is owned
// by D03/catalog.
type contentTag struct {
	Mid   int8  `gorm:"column:mid;primaryKey"`
	RID   int32 `gorm:"column:rid;primaryKey"`
	TagID int32 `gorm:"column:tag_id;primaryKey"`
	Sort  int16 `gorm:"column:sort;not null;default:0"`
}

// TableName pins the `content_tag` table name.
func (contentTag) TableName() string { return contentTagTable }

// contentClass is the minimal GORM model for the D03 `content_class`
// association table (v11 20260910000003_create_taxonomy_tables.php): composite
// primary key (mid, rid, class_id), sort numbered from 1.
type contentClass struct {
	Mid     int8  `gorm:"column:mid;primaryKey"`
	RID     int32 `gorm:"column:rid;primaryKey"`
	ClassID int32 `gorm:"column:class_id;primaryKey"`
	Sort    int16 `gorm:"column:sort;not null;default:0"`
}

// TableName pins the `content_class` table name.
func (contentClass) TableName() string { return contentClassTable }

// TagClassTablesVersion is the version-ledger number of the content_tag /
// content_class association tables, mirroring v11
// database/migrations/20260910000003_create_taxonomy_tables.php (which also
// creates type/type_i18n/tag/class/content_relation). This slice creates only
// the two association tables the D02 vod physical-delete cascade must clear;
// the remaining taxonomy tables stay owned by D03/catalog and are not
// duplicated here. 20260910000003 slots naturally between the vod config tables
// (20260910000001) and the vod tables (20260910000004), matching v11's order.
const TagClassTablesVersion = 20260910000003

const tagClassTablesName = "create_content_tag_content_class_tables"

// tagClassTablesUp is the MySQL 8.4 DDL for content_tag / content_class, taken
// verbatim from v11 20260910000003_create_taxonomy_tables.php (the content_tag
// and content_class blocks). v11 declares no foreign keys on either table (only
// the idx_tag / idx_class indexes), so they can exist before tag/class land.
// Both statements are reentrant (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
var tagClassTablesUp = []string{
	`CREATE TABLE IF NOT EXISTS content_tag (
  mid TINYINT UNSIGNED NOT NULL COMMENT '1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga',
  rid INT UNSIGNED NOT NULL COMMENT '内容 ID',
  tag_id INT UNSIGNED NOT NULL COMMENT '标签 ID -> tag.id',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '保留原串中的顺序',
  PRIMARY KEY (mid, rid, tag_id),
  KEY idx_tag (tag_id, mid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='内容-标签关联'`,
	`CREATE TABLE IF NOT EXISTS content_class (
  mid TINYINT UNSIGNED NOT NULL COMMENT '模块 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga',
  rid INT UNSIGNED NOT NULL COMMENT '内容 ID（含义随 mid）',
  class_id INT UNSIGNED NOT NULL COMMENT '扩展分类 ID -> class.id',
  sort SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '保留原逗号串中的顺序',
  PRIMARY KEY (mid, rid, class_id),
  KEY idx_class (class_id, mid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='内容-扩展分类关联'`,
}

// tagClassTablesDown undoes content_tag / content_class (reversible).
var tagClassTablesDown = []string{
	`DROP TABLE IF EXISTS content_tag`,
	`DROP TABLE IF EXISTS content_class`,
}

// TagClassMigrations returns the versioned DDL for the two D03 association
// tables the vod physical-delete cascade clears (content_tag / content_class).
//
// It is supplied here because the Q1101PRE task scopes every write to this
// package; the tables themselves are D03/catalog-owned. This package only
// provides the slice and does not apply it, write business data, or register
// itself into initialize.businessMigrations — that serial wiring (and the
// reconciliation with the full D03 taxonomy migration type/type_i18n/tag/class/
// content_relation when it lands) belongs to the integrator.
func TagClassMigrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: TagClassTablesVersion,
			Name:    tagClassTablesName,
			Up:      tagClassTablesUp,
			Down:    tagClassTablesDown,
		},
	}
}
