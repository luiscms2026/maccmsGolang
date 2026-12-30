package initialize

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/art_i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/card"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/comment"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_batch_task"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_relation"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/coupon"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/coupon_user"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/danmaku"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/domain"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/live_category"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/live_i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/live_url"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/mall_order"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/manga_chapter"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/manga_i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/topic_i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/type_clean_backup"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/type_i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/user_oauth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/user_record"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_audit_rule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_audit_rule_hit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_down_source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_down_url"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_play_fail"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_play_source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_play_url"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_plot"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_search"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/website"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/website_i18n"
)

func contentAdminMigrations() []versionledger.Migration {
	return []versionledger.Migration{
		adminMigration(20261224000001, contentrelation.Migrations()),
		adminMigration(20261224000002, arti18n.Migrations()),
		adminMigration(20261224000003, manga_i18n.Migrations()),
		adminMigration(20261224000004, manga_chapter.Migrations()),
		{Version: 20261224000005, Name: "create_topic_table", Up: []string{topicDDL}, Down: []string{"DROP TABLE IF EXISTS topic"}},
		adminMigration(20261224000006, topic_i18n.Migrations()),
		adminMigration(20261224000007, website.Migrations()),
		adminMigration(20261224000008, website_i18n.Migrations()),
		adminMigration(20261224000009, user_record.Migrations()),
		adminMigration(20261224000010, live_category.Migrations()),
		{Version: 20261224000011, Name: "create_live_table", Up: []string{liveDDL}, Down: []string{"DROP TABLE IF EXISTS live"}},
		adminMigration(20261224000012, live_url.Migrations()),
		adminMigration(20261224000013, live_i18n.Migrations()),
		adminMigration(20261224000014, coupon.Migrations()),
		adminMigration(20261224000015, coupon_user.Migrations()),
		adminMigration(20261224000016, card.Migrations()),
		{Version: 20261224000017, Name: "create_payment_order_table", Up: []string{paymentorderDDL}, Down: []string{"DROP TABLE IF EXISTS payment_order"}},
		{Version: 20261224000018, Name: "create_mall_goods_table", Up: []string{mallgoodsDDL}, Down: []string{"DROP TABLE IF EXISTS mall_goods"}},
		adminMigration(20261224000019, mall_order.Migrations()),
		adminMigration(20261224000020, vod_play_source.Migrations()),
		adminMigration(20261224000021, vod_play_url.Migrations()),
		adminMigration(20261224000022, vod_down_source.Migrations()),
		adminMigration(20261224000023, vod_down_url.Migrations()),
		adminMigration(20261224000024, vod_plot.Migrations()),
		adminMigration(20261224000025, vod_search.Migrations()),
		adminMigration(20261224000026, vod_play_fail.Migrations()),
		adminMigration(20261224000027, vod_audit_rule.Migrations()),
		adminMigration(20261224000028, vod_audit_rule_hit.Migrations()),
		{Version: 20261224000029, Name: "create_search_query_log", Up: []string{searchLogDDL}, Down: []string{"DROP TABLE IF EXISTS search_query_log"}},
		{Version: 20261224000030, Name: "create_notify", Up: []string{notifyDDL}, Down: []string{"DROP TABLE IF EXISTS notify"}},
		{Version: 20261224000031, Name: "create_notify_read", Up: []string{notifyReadDDL}, Down: []string{"DROP TABLE IF EXISTS notify_read"}},
		{Version: 20261224000032, Name: "create_push_queue", Up: []string{pushQueueDDL}, Down: []string{"DROP TABLE IF EXISTS push_queue"}},
		{Version: 20261224000033, Name: "create_share_log", Up: []string{shareLogDDL}, Down: []string{"DROP TABLE IF EXISTS share_log"}},
		adminMigration(20261225000001, comment.Migrations()),
		adminMigration(20261225000002, danmaku.Migrations()),
		adminMigration(20261225000003, type_i18n.Migrations()),
		adminMigration(20261225000004, type_clean_backup.Migrations()),
		adminMigration(20261225000005, user_oauth.Migrations()),
		adminMigration(20261225000006, content_batch_task.Migrations()),
		adminMigration(20261225000007, domain.Migrations()),
		{Version: 20261225000008, Name: "create_points_log", Up: []string{pointsLogDDL}, Down: []string{"DROP TABLE IF EXISTS points_log"}},
		{Version: 20261225000009, Name: "create_site", Up: []string{siteDDL}, Down: []string{"DROP TABLE IF EXISTS site"}},
	}
}

func adminMigration(version int, steps []versionledger.Migration) versionledger.Migration {
	if len(steps) != 1 {
		panic("content admin: expected one schema step")
	}
	step := steps[0]
	step.Version = version
	return step
}
