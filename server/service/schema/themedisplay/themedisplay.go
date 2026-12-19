// Package themedisplay implements the D06 schema slice for the
// theme_display_config table: an explicit, versioned DDL migration (NOT GORM
// AutoMigrate) consumed by the shared server/service/schema/versionledger
// service. It is the wiring bridge between the F00 version ledger and the D06
// builder themedisplay model (server/service/builder/themedisplay), whose GORM
// Store reads and writes this table but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect and
// vod — the F00 version ledger owns the full business-table lifecycle (apply in
// ascending version order, record each version in schema_migrations, reject
// duplicate/out-of-order versions, roll back the head). GORM AutoMigrate has no
// version ledger, cannot roll back, and would silently drift the table away
// from the v11 shape. The themedisplay Store therefore stays AutoMigrate-free
// and the table is created here by explicit DDL, structurally identical to v11.
//
// The table is the v11 single-row config table (database/migrations/
// 20260925000101_create_theme_display_config_table.php): id is the primary key
// and is always 1 (the singleton row, v11 ThemeDisplayConfigService.php:69);
// there is no soft-delete column. The two later v11 ALTERs are merged into this
// single CREATE so it produces the final table shape directly:
//
//   - 20261010178801_add_v10_keys_to_theme_display_config_table.php adds
//     cover_ratio_json / badge_json / ad_slots_json / homemenu_json (AFTER
//     ads_json);
//   - 20261010201101_add_live_to_theme_display_config_table.php adds live_json
//     (AFTER homemenu_json).
//
// The net shape is therefore: id PK; 25 whole-group JSON columns (logo_json …
// live_json); 9 scalar columns (lazy / head_text / foot_text / contact_url /
// vod_hnum / show_filter / playlink_btn / gbook_title / user_title);
// created_at / updated_at. No deleted_at.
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
package themedisplay

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the theme_display_config table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations()
// (open_app 20260920000101, adminbootstrap 20260921000101/02, schedule
// 20260922000101, buffer_flush_log 20260922000102, sign 20260925000101/02/03,
// update 20260925000104). It does NOT mirror the v11 migration number
// 20260925000101 — that number was already consumed by the D18 sign_log slice
// in the Go serial ordering (20260925000101/02/03). Cross-reference to v11 is
// by table shape and migration name, not by ledger version number.
const Version = 20260925000105

// migrationName mirrors the v11 migration class name.
const migrationName = "create_theme_display_config_table"

// themeDisplayUp is the MySQL 8.4 DDL for theme_display_config, structurally
// identical to the v11 create migration plus the two merged ALTERs. It is a
// single reentrant statement (CREATE TABLE IF NOT EXISTS), so a crash mid-apply
// can be self-healed by a later Up re-run. Column order follows the v11 net
// shape (create order, with the ALTER columns in their AFTER positions).
var themeDisplayUp = []string{
	`CREATE TABLE IF NOT EXISTS theme_display_config (
  id INT UNSIGNED NOT NULL COMMENT '恒为 1，全站单例行',
  logo_json JSON NULL DEFAULT NULL COMMENT '首页 Logo：黑/白 Lottie 动画、页脚 Logo、favicon、iOS 收藏图标（对应 v10 theme.logo）',
  lazy VARCHAR(255) NOT NULL DEFAULT '' COMMENT '图片懒加载占位图 URL（对应 v10 theme.lazy）',
  head_text TEXT NULL DEFAULT NULL COMMENT '页头自定义文本片段（对应 v10 theme.head.text）',
  foot_text TEXT NULL DEFAULT NULL COMMENT '页脚自定义文本片段（对应 v10 theme.foot.text）',
  contact_url VARCHAR(255) NOT NULL DEFAULT '' COMMENT '联系方式外链（对应 v10 theme.contact.url）',
  site_card_json JSON NULL DEFAULT NULL COMMENT 'App 下载卡片安卓/iOS 链接（对应 v10 theme.site_card）',
  app_dl_json JSON NULL DEFAULT NULL COMMENT 'App 下载引导条（对应 v10 theme.app_dl）',
  home_types_json JSON NULL DEFAULT NULL COMMENT '首页分类图标（对应 v10 theme.type.hom，字段改引用真实 type.id）',
  vod_hnum SMALLINT UNSIGNED NOT NULL DEFAULT 6 COMMENT '首页影片区块数量（对应 v10 theme.vod.hnum）',
  hotvod_json JSON NULL DEFAULT NULL COMMENT '热门推荐区块（对应 v10 theme.hotvod）',
  manga_json JSON NULL DEFAULT NULL COMMENT '首页漫画区块（对应 v10 theme.manga）',
  art_json JSON NULL DEFAULT NULL COMMENT '首页文章区块（对应 v10 theme.art）',
  topic_json JSON NULL DEFAULT NULL COMMENT '首页专题卡片（对应 v10 theme.topic，字段改引用真实 topic.id）',
  actor_json JSON NULL DEFAULT NULL COMMENT '首页明星区（对应 v10 theme.actor）',
  rank_json JSON NULL DEFAULT NULL COMMENT '排行榜模块（对应 v10 theme.rank）',
  links_json JSON NULL DEFAULT NULL COMMENT '友情链接展示（对应 v10 theme.links）',
  banner_json JSON NULL DEFAULT NULL COMMENT '首页 Banner 样式（对应 v10 theme.banner）',
  theme_play_json JSON NULL DEFAULT NULL COMMENT '播放页外观 height/notice（对应 v10 theme.play）',
  show_filter VARCHAR(50) NOT NULL DEFAULT 'a|b|c|d|e' COMMENT '分类筛选字母过滤规则（对应 v10 theme.show.filter）',
  playlink_btn TINYINT(1) NOT NULL DEFAULT 0 COMMENT '播放线路跳转开关（对应 v10 theme.playlink.btn）',
  nav_json JSON NULL DEFAULT NULL COMMENT '顶部导航（对应 v10 theme.nav）',
  allmenu_json JSON NULL DEFAULT NULL COMMENT '全部分类菜单（对应 v10 theme.allmenu）',
  bnav_json JSON NULL DEFAULT NULL COMMENT '底部导航（对应 v10 theme.bnav）',
  list_cover_json JSON NULL DEFAULT NULL COMMENT '列表页封面比例（对应 v10 theme.list_cover）',
  color_json JSON NULL DEFAULT NULL COMMENT '配色模式（对应 v10 theme.color）',
  gbook_title VARCHAR(100) NOT NULL DEFAULT '留言' COMMENT '留言板页面标题（对应 v10 theme.gbook.title）',
  user_title VARCHAR(100) NOT NULL DEFAULT '会员' COMMENT '会员中心页面标题（对应 v10 theme.user.title）',
  seos_json JSON NULL DEFAULT NULL COMMENT '各页面类型 SEO 标题/关键词/描述（对应 v10 theme.seos）',
  ads_json JSON NULL DEFAULT NULL COMMENT '广告位开关+内容（对应 v10 theme.ads）',
  cover_ratio_json JSON NULL DEFAULT NULL COMMENT '封面比例 h_w/h_h/v_w/v_h（对应 v10 theme.cover_ratio）',
  badge_json JSON NULL DEFAULT NULL COMMENT '连载角标/封面副标题开关（对应 v10 theme.badge）',
  ad_slots_json JSON NULL DEFAULT NULL COMMENT '结构化广告位 banner1/banner_swiper/icon1/bottom/sitejs（对应 v10 theme.ad_slots）',
  homemenu_json JSON NULL DEFAULT NULL COMMENT '移动端首页快捷入口（对应 v10 theme.homemenu）',
  live_json JSON NULL DEFAULT NULL COMMENT '首页直播区显隐/标题/条数（对应 v10 theme.live）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间',
  updated_at DATETIME NULL DEFAULT NULL COMMENT '最后更新时间',
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='主题呈现层配置（阶段 19 P1-8，v10 application/extra/mctheme.php 单例）'`,
}

// themeDisplayDown undoes the theme_display_config table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var themeDisplayDown = []string{
	`DROP TABLE IF EXISTS theme_display_config`,
}

// Migrations returns the D06 theme_display_config migration in ascending
// version order. It is the single, actually-callable registration entry for
// this package: the integrator concatenates the result into its serial DDL
// ordering and applies it with versionledger.Service.Up. The table is created
// by explicit DDL, never by GORM AutoMigrate. This slice does not wire itself
// into initialize.businessMigrations.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      themeDisplayUp,
			Down:    themeDisplayDown,
		},
	}
}
