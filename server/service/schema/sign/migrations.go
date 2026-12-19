// Package sign supplies the D18 daily sign-in schema slice (sign_log,
// sign_milestone, sign_milestone_log) as explicit, versioned DDL for the F00
// version ledger. The shapes mirror v11 database/migrations (sign_log from
// 20260910000009; sign_milestone / sign_milestone_log are the milestone-def and
// claim-log tables), and match the GORM models in service/points/sign/gorm_store.go
// (columns, types and the composite primary keys).
//
// The tables are business tables owned by the version ledger, not GORM
// AutoMigrate: explicit DDL, ascending versions, each version recorded, and
// reversible (Down drops the table).
package sign

import "github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"

// VersionSignLog / VersionSignMilestone / VersionSignMilestoneLog are the
// ledger versions. They sort after customschedule (20260924000101) — the
// 20260925 block is the next free date.
const (
	VersionSignLog          = 20260925000101
	VersionSignMilestone    = 20260925000102
	VersionSignMilestoneLog = 20260925000103
)

// Migrations returns the three D18 sign tables in ascending version order.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{Version: VersionSignLog, Name: "create_sign_log", Up: signLogUp, Down: signLogDown},
		{Version: VersionSignMilestone, Name: "create_sign_milestone", Up: signMilestoneUp, Down: signMilestoneDown},
		{Version: VersionSignMilestoneLog, Name: "create_sign_milestone_log", Up: signMilestoneLogUp, Down: signMilestoneLogDown},
	}
}

var signLogUp = []string{
	`CREATE TABLE IF NOT EXISTS sign_log (
  user_id BIGINT UNSIGNED NOT NULL COMMENT '会员 ID -> user.id',
  sign_date DATE NOT NULL COMMENT '签到日期',
  points INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '本次获得积分',
  serial_days INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '连续签到天数',
  created_at DATETIME NULL DEFAULT NULL COMMENT '签到时间',
  PRIMARY KEY (user_id, sign_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='每日签到记录'`,
}

var signLogDown = []string{`DROP TABLE IF EXISTS sign_log`}

var signMilestoneUp = []string{
	`CREATE TABLE IF NOT EXISTS sign_milestone (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '里程碑 ID',
  name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '里程碑名称',
  days INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '所需连续签到天数',
  points BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '奖励积分',
  icon VARCHAR(255) NOT NULL DEFAULT '' COMMENT '图标 URL',
  description VARCHAR(255) NOT NULL DEFAULT '' COMMENT '里程碑说明',
  sort INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '排序值，越小越靠前',
  status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '状态 0=禁用 1=启用',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='连签里程碑定义'`,
}

var signMilestoneDown = []string{`DROP TABLE IF EXISTS sign_milestone`}

var signMilestoneLogUp = []string{
	`CREATE TABLE IF NOT EXISTS sign_milestone_log (
  user_id BIGINT UNSIGNED NOT NULL COMMENT '会员 ID -> user.id',
  milestone_id BIGINT UNSIGNED NOT NULL COMMENT '里程碑 ID -> sign_milestone.id',
  days INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '领取时的里程碑天数快照',
  points BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '实际发放积分',
  created_at DATETIME NULL DEFAULT NULL COMMENT '领取时间',
  PRIMARY KEY (user_id, milestone_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='连签里程碑领取记录'`,
}

var signMilestoneLogDown = []string{`DROP TABLE IF EXISTS sign_milestone_log`}
