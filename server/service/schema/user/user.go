// Package user implements the D08 member schema slice for the user table: an
// explicit, versioned DDL migration (NOT GORM AutoMigrate) consumed by the
// shared server/service/schema/versionledger service.
//
// user is the 「前台会员」 main table written and read by the D08 member
// services (v11 UserAuthService / UserProfileService / AdminUserService /
// app/common/service/User*.php) and read by every member-facing endpoint. The
// member service's Store binds against this table but deliberately does not
// create it: the F00 version ledger owns the table lifecycle.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, sign and
// actor — the F00 version ledger owns the full business-table lifecycle (apply
// in ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape.
//
// The DDL mirrors the `user` block of v11
// database/migrations/20260910000008_create_user_tables.php structurally
// (columns, types, widths, defaults, PK id, UNIQUE KEY uk_name, KEY
// idx_invite_code / idx_email / idx_phone / idx_created / idx_pid / idx_vip_end,
// InnoDB / utf8mb4_0900_ai_ci), with the later stage-9E and mail-pref ALTERs
// merged into the create statement so the CREATE TABLE produces the final table
// shape (domains/08-member.md §B: user 行「需核增量」即此两处增量):
//
//   - 20260917000003_add_stage9e_social_columns.php adds `follow_count` /
//     `fans_count` (int unsigned, default 0, 异步缓冲落库) and
//     `pm_allow_stranger` (tinyint unsigned, default 1, 陌生人私信开关);
//   - 20260917000005_add_mail_notify_pref_to_user.php adds `mail_notify_pref`
//     (json null, 按通知类型的邮件接收偏好，缺失键/整列 NULL 视为默认接收).
//
// v11 事实（不改变本 DDL）：
//   - status 三态 0=待激活 / 1=正常 / 2=封禁（登录与 token 校验必须恰好等于 1）。
//   - password 是 bcrypt 或 v10 遗留 md5（首次登录后重写为 password_hash()）。
//   - points / points_froze 是积分（属 18 域但列在本表），非独立货币余额。
//   - name 是唯一键 uk_name（并发重名由 DB 兜成 user_name_duplicate）；
//     invite_code 无唯一约束（v10 存量大量为空，新账号由应用层保证唯一）。
//   - 无软删除，后台删除为物理删除（不设 deleted_at）。
//   - 不加外键（与全仓库既有风格一致）。
//
// 版本唯一性：本迁移文件（20260910000008）还创建 user_group /
// user_group_map / user_profile / user_record / user_access_log / user_follow /
// user_pm / visit。本包只供应 user 单表；这些同源表各为独立切片，整合人接线时
// 不得复用 20260910000008，须各自使用不同版本号。
//
// Reentrancy: MySQL DDL is not transactional. The single Up statement is
// therefore reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package user

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the user table, mirroring the v11 migration
// 20260910000008_create_user_tables.php for cross-reference. user is the
// namesake/primary table of that file (the domain §B table list leads with
// `user`, and every sibling — user_group / user_profile / user_record /
// user_access_log / user_follow / user_pm — keys on user.id), so — like the
// actor slice claiming 20260910000007 from its namesake v11 file — this slice
// claims the file's own version.
//
// 版本唯一性：该 v11 文件还创建 user_group / user_group_map / user_profile /
// user_record / user_access_log / user_follow / user_pm / visit，各为独立切片。
// 它们不得复用 20260910000008，也不得机械地取 sibling+1（20260910000009 已
// 是 points/trade 迁移文件 20260910000009 的版本，会撞号）；应像
// service/schema/actor_i18n（20260925000106）那样使用 strictly-greater 的
// 纯排序版本。整合人拥有最终串行编号（编号保留给整合人）。
const Version = 20260910000008

// migrationName mirrors the v11 migration class name, narrowed to the single
// table this package owns.
const migrationName = "create_user_table"

// userUp is the MySQL 8.4 DDL for user, structurally identical to the user
// block of v11 20260910000008_create_user_tables.php with the 20260917000003
// (follow_count / fans_count / pm_allow_stranger) and 20260917000005
// (mail_notify_pref) ALTERs merged:
//
//	PK id (unsigned int auto-increment)
//	name varchar(30) not null, UNIQUE KEY uk_name
//	password varchar(255) not null default ''
//	nick_name varchar(30) / qq varchar(16) / email varchar(120) /
//	phone varchar(20) not null default ''
//	status tinyint unsigned not null default 0 (0=待激活 1=正常 2=封禁)
//	portrait / portrait_thumb varchar(255) not null default ''
//	openid_qq / openid_weixin varchar(64) not null default ''
//	question / answer varchar(255) not null default ''
//	lang varchar(12) not null default ''
//	points / points_froze / down_quota int unsigned not null default 0
//	extend smallint unsigned not null default 0
//	random varchar(32) not null default ''
//	vip_end_at datetime null
//	pid / pid_2 / pid_3 int unsigned not null default 0
//	invite_code varchar(20) not null default ''
//	invite_count / invite_reward_level int unsigned not null default 0
//	invite_reward_at datetime null
//	reg_ip / login_ip / last_login_ip varchar(45) not null default ''
//	login_count int unsigned not null default 0
//	login_at / last_login_at datetime null
//	created_at / updated_at datetime null
//	follow_count / fans_count int unsigned not null default 0 (20260917000003 合并)
//	pm_allow_stranger tinyint unsigned not null default 1 (20260917000003 合并)
//	mail_notify_pref json null (20260917000005 合并)
//	UNIQUE KEY uk_name (name)
//	KEY idx_invite_code (invite_code), KEY idx_email (email),
//	KEY idx_phone (phone), KEY idx_created (created_at),
//	KEY idx_pid (pid), KEY idx_vip_end (vip_end_at)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
var userUp = []string{
	`CREATE TABLE IF NOT EXISTS user (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '会员 ID',
  name VARCHAR(30) NOT NULL DEFAULT '' COMMENT '登录账号',
  password VARCHAR(255) NOT NULL DEFAULT '' COMMENT '口令散列；v10 md5 值原样迁入，首次登录后重写为 password_hash()',
  nick_name VARCHAR(30) NOT NULL DEFAULT '' COMMENT '昵称',
  qq VARCHAR(16) NOT NULL DEFAULT '' COMMENT 'QQ 号',
  email VARCHAR(120) NOT NULL DEFAULT '' COMMENT '邮箱',
  phone VARCHAR(20) NOT NULL DEFAULT '' COMMENT '手机号',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '状态 0=待激活 1=正常 2=封禁',
  portrait VARCHAR(255) NOT NULL DEFAULT '' COMMENT '头像 URL',
  portrait_thumb VARCHAR(255) NOT NULL DEFAULT '' COMMENT '头像缩略图 URL',
  openid_qq VARCHAR(64) NOT NULL DEFAULT '' COMMENT 'QQ 互联 openid',
  openid_weixin VARCHAR(64) NOT NULL DEFAULT '' COMMENT '微信开放平台 openid',
  question VARCHAR(255) NOT NULL DEFAULT '' COMMENT '找回密码问题',
  answer VARCHAR(255) NOT NULL DEFAULT '' COMMENT '找回密码答案',
  lang VARCHAR(12) NOT NULL DEFAULT '' COMMENT '显式选择的语言，仅用于无前缀入口的跳转决策',
  points INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '可用积分',
  points_froze INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '冻结积分（提现审核中等）',
  down_quota INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '剩余下载额度',
  extend SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '扩展位，v10 遗留字段',
  random VARCHAR(32) NOT NULL DEFAULT '' COMMENT '会话/口令随机串',
  vip_end_at DATETIME NULL DEFAULT NULL COMMENT 'v10 user_end_time',
  pid INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '一级推荐人',
  pid_2 INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '二级推荐人 ID',
  pid_3 INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '三级推荐人 ID',
  invite_code VARCHAR(20) NOT NULL DEFAULT '' COMMENT 'v10 存量大量为空，故不加唯一约束；新账号由应用层保证唯一',
  invite_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '累计邀请人数',
  invite_reward_at DATETIME NULL DEFAULT NULL COMMENT '最后一次发放邀请奖励时间',
  invite_reward_level INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已发放奖励档次，避免重复发放',
  reg_ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '注册 IP',
  login_ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '本次登录 IP',
  last_login_ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '上次登录 IP',
  login_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '累计登录次数',
  login_at DATETIME NULL DEFAULT NULL COMMENT '本次登录时间',
  last_login_at DATETIME NULL DEFAULT NULL COMMENT '上次登录时间',
  created_at DATETIME NULL DEFAULT NULL COMMENT 'v10 user_reg_time',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '资料更新时间',
  follow_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '关注数（异步缓冲落库，20260917000003 ALTER 合并）',
  fans_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '粉丝数（异步缓冲落库，20260917000003 ALTER 合并）',
  pm_allow_stranger TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '是否允许非关注关系的陌生人私信 0=否 1=是（20260917000003 ALTER 合并）',
  mail_notify_pref JSON NULL DEFAULT NULL COMMENT '按通知类型的邮件接收偏好 {type: bool}，缺失键/整列 NULL 视为默认接收（20260917000005 ALTER 合并）',
  PRIMARY KEY (id),
  UNIQUE KEY uk_name (name),
  KEY idx_invite_code (invite_code),
  KEY idx_email (email),
  KEY idx_phone (phone),
  KEY idx_created (created_at),
  KEY idx_pid (pid),
  KEY idx_vip_end (vip_end_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='前台会员'`,
}

// userDown undoes the user table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var userDown = []string{
	`DROP TABLE IF EXISTS user`,
}

// Migrations returns the D08 user migration in ascending version order. It is
// the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      userUp,
			Down:    userDown,
		},
	}
}
