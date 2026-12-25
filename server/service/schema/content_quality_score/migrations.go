package content_quality_score

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

const Version = 20261221000008
const migrationName = "create_content_quality_score_table"

var contentQualityScoreUp = []string{`CREATE TABLE IF NOT EXISTS content_quality_score (
  mid TINYINT UNSIGNED NOT NULL COMMENT '内容模块 1=vod 2=art 12=manga',
  rid INT UNSIGNED NOT NULL,
  score_completeness TINYINT UNSIGNED NOT NULL DEFAULT 0,
  score_blurb TINYINT UNSIGNED NOT NULL DEFAULT 0,
  score_cover TINYINT UNSIGNED NOT NULL DEFAULT 0,
  score_resource TINYINT UNSIGNED NOT NULL DEFAULT 0,
  score_duplicate TINYINT UNSIGNED NOT NULL DEFAULT 0,
  score_audit TINYINT UNSIGNED NOT NULL DEFAULT 0,
  total_score TINYINT UNSIGNED NOT NULL DEFAULT 0,
  ai_score TINYINT UNSIGNED NULL DEFAULT NULL,
  ai_score_updated_at DATETIME NULL DEFAULT NULL,
  computed_at DATETIME NULL DEFAULT NULL,
  created_at DATETIME NULL DEFAULT NULL,
  updated_at DATETIME NULL DEFAULT NULL,
  PRIMARY KEY (mid, rid),
  KEY idx_mid_score (mid, total_score),
  KEY idx_score (total_score)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='内容质量分'`}

var contentQualityScoreDown = []string{`DROP TABLE IF EXISTS content_quality_score`}

func Migrations() []versionledger.Migration {
	return []versionledger.Migration{{Version: Version, Name: migrationName, Up: contentQualityScoreUp, Down: contentQualityScoreDown}}
}
