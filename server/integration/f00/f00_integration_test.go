// Package f00 is the F00 「GVA 两条建表路径 + 示例/业务表隔离」 contract
// integration slice (docs/issues.md F00, inventory.json#F00.gaps[5],
// plans/20261215-go-rewrite.md M0 核验单「核 GVA RegisterTables 和 ensure_tables
// 两条路径、示例表与业务表隔离」).
//
// It verifies, over a real, isolated MySQL 8.4 instance, the namespace and
// convergence contract the two table-creation paths GVA exposes must satisfy on
// an EMPTY database:
//
//   - RegisterTables (server/initialize/gorm.go) — the startup / config-reload
//     path: one `db.AutoMigrate` over the sys_* + example.Exa* models, then the
//     versioned business migrations (open_app / admin_audit / username UK /
//     schedule / buffer_flush_log) recorded in schema_migrations.
//
//   - ensure_tables (server/initialize/ensure_tables.go) — the /init (InitDB)
//     path: the registered ensureTables initializer whose MigrateTable runs
//     `db.AutoMigrate` over sys_* + casbin_rule + example.Exa* + announcement,
//     plus the schema-migration gate and the controlled first-super-admin
//     bootstrap.
//
// The contract pinned here (the SPEC, not the current implementation):
//
//  1. both paths create the same example namespace (example.Exa* → exa_*);
//  2. both paths create the core business namespace (sys_*), the business
//     migration tables (open_app / admin_audit / schedule_* / buffer_flush_log)
//     and the schema_migrations ledger with the same versions, names and
//     applied timestamps;
//  3. the example namespace and the business namespace are disjoint — an
//     example table never appears in the business set and vice versa (示例表
//     不进入业务命名空间);
//  4. the Casbin table (casbin_rule) exists after EACH path (Casbin 表存在) —
//     RegisterTables must mint it just like the InitDB path does;
//  5. the two paths converge on the SAME full table set (两条路径建表结果一致);
//  6. the InitDB path mints exactly one enabled super-admin and one system
//     "admin:create" audit row (受控首管，不重复建号、不漏记审计);
//  7. an application restart never changes the business tables — neither the
//     production-safe disable-auto-migrate=true path nor the default
//     disable-auto-migrate=false path may drop the controlled first-admin's
//     uk_sys_users_username unique backstop (应用重启不改业务表).
//
// UNWIRED GAPS (integrator serial wiring — outside server/integration/f00's
// write scope; these subtests FAIL against the current baseline and are the
// honest, actionable definition-of-done for the public-code fix):
//
//   - RegisterTables does not migrate casbin_rule, SysAIWorkflowSession or
//     announcement (gva_announcements_info), while the full InitDB path does
//     (ensureTables MigrateTable + source/system initCasbin), so the two paths
//     do NOT converge: RegisterTables is missing exactly those three business
//     tables (violates 4 and 5). The fix is to add adapter.CasbinRule,
//     SysAIWorkflowSession and announcement model.Info to
//     server/initialize/gorm.go's RegisterTables AutoMigrate.
//
//   - With the default disable-auto-migrate=false, re-running RegisterTables
//     drops sys_users.uk_sys_users_username: SysUser.Username is tagged
//     gorm:"index" (non-unique) while the versioned adminbootstrap migration
//     adds a UNIQUE KEY whose name coincides with GORM's generated constraint
//     name, so MigrateColumnUnique removes it as "undeclared" (violates 7).
//     The fix is the SysUser model tag uniqueIndex or disabling AutoMigrate by
//     default — a public model/startup change.
//
// The gate is the established pattern: F00_TEST_MYSQL_DSN unset → skip (the
// unit run has no external service); set but unreachable/misparsed → fail
// (never silently pass). The DSN must be server-level (no database name,
// ending in '/'), so each scenario provisions a dedicated throwaway database
// and reclaims only its own.
package f00

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/initialize"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/bootstrap"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/update"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/adminbootstrap"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/openapp"
	signschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/sign"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/go-sql-driver/mysql"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const strongPassword = "StrongPass1" // v11 PasswordPolicy: 8-72 bytes, letter+digit

// exampleTableNames is the example namespace (example.Exa* → exa_*). It is the
// expected result of BOTH table-creation paths and the canonical list the
// contract asserts stays out of the business namespace.
var exampleTableNames = []string{
	"exa_files",
	"exa_customers",
	"exa_file_chunks",
	"exa_file_upload_and_downloads",
	"exa_attachment_category",
}

// coreBusinessTables is the representative business namespace both paths must
// create (sys_* plus the prefixless GVA aux table jwt_blacklists).
// JoinTemplate/Condition migrate to sys_export_template_join /
// sys_export_template_condition (covered by the sys_* prefix rule).
var coreBusinessTables = []string{
	"sys_users",
	"sys_apis",
	"sys_authorities",
	"sys_base_menus",
	"sys_dictionaries",
	"sys_operation_records",
	"sys_params",
	"sys_versions",
	"jwt_blacklists",
}

// businessMigrationTables is the versioned business DDL owned by the F00
// version ledger (schema_migrations) — created by both paths (RegisterTables
// runs it directly; InitDB runs it via the schema-migration gate).
var businessMigrationTables = []string{
	"open_app",
	"admin_audit",
	"schedule_lock",
	"schedule_run",
	"buffer_flush_log",
	"schema_migrations",
	"sign_log", "sign_milestone", "sign_milestone_log",
	"update_site_state", "update_task", "update_audit",
	"actor", "alert_event", "access_log", "annex", "actor_i18n",
	"annex_tool_task", "annex_tool_task_row", "annex_tool_execution",
	"class", "config", "content_tag", "type", "tag", "content_class",
	"alert_rule", "ai_thread", "ai_response_feedback",
	"vod", "vod_i18n", "role", "role_i18n", "vod_person",
	"user_group", "user", "user_group_map", "image_sync_failure",
	"art", "manga", "theme_display_config", "seo_ai_result",
	"content_relation", "art_i18n", "manga_i18n", "manga_chapter", "topic", "topic_i18n",
	"website", "website_i18n", "user_record", "live_category", "live", "live_url",
	"live_i18n", "coupon", "coupon_user", "card", "payment_order", "mall_goods",
	"mall_order", "vod_play_source", "vod_play_url", "vod_down_source", "vod_down_url", "vod_plot",
	"vod_search", "vod_play_fail", "vod_audit_rule", "vod_audit_rule_hit",
	"search_query_log", "notify", "notify_read", "push_queue",
	"share_log",
	"comment", "danmaku", "type_i18n", "type_clean_backup", "user_oauth", "content_batch_task",
	"domain",
	"points_log",
	"site", "gbook", "url_rule_history", "plugin", "downloader", "player", "play_server", "content_unlock", "user_follow", "chat_message", "dynamic",
}

// ledgerRow is one schema_migrations row (version / name / applied_at).
type ledgerRow struct {
	Version   int64
	Name      string
	AppliedAt time.Time
}

// expectedLedger returns the ordered, strictly-ascending business migration
// list wired by initialize.businessMigrations(), with the exact ledger names.
func expectedLedger() []ledgerRow {
	return []ledgerRow{
		{Version: 20260910000007, Name: "create_actor_table"},
		{Version: int64(openapp.Version), Name: "create_open_app_table"},
		{Version: int64(adminbootstrap.Version), Name: "create_admin_audit_table"},
		{Version: int64(adminbootstrap.VersionUsernameUK), Name: "add_sys_users_username_unique"},
		{Version: 20260921000302, Name: "create_alert_event_table"},
		{Version: 20260921000501, Name: "create_access_log_table"},
		{Version: int64(schedule.ScheduleTablesVersion), Name: "create_schedule_tables"},
		{Version: int64(bufferflush.BufferFlushLogVersion), Name: "create_buffer_flush_log"},
		{Version: int64(signschema.VersionSignLog), Name: "create_sign_log"},
		{Version: int64(signschema.VersionSignMilestone), Name: "create_sign_milestone"},
		{Version: int64(signschema.VersionSignMilestoneLog), Name: "create_sign_milestone_log"},
		{Version: int64(update.UpdateTablesVersion), Name: "create_update_task_tables"},
		{Version: 20260925000105, Name: "create_annex_table"},
		{Version: 20260925000106, Name: "create_actor_i18n"},
		{Version: 20260925000110, Name: "create_annex_tool_task_table"},
		{Version: 20260925000111, Name: "create_annex_tool_task_row_table"},
		{Version: 20260925000112, Name: "create_annex_tool_execution_table"},
		{Version: 20260925000114, Name: "create_class_table"},
		{Version: 20260925000116, Name: "create_config_table"},
		{Version: 20260925000117, Name: "create_content_tag_table"},
		{Version: 20260925000118, Name: "create_type_table"},
		{Version: 20260925000120, Name: "create_tag_table"},
		{Version: 20260925000121, Name: "create_content_class_table"},
		{Version: 20261010074701, Name: "create_alert_rule_table"},
		{Version: 20261015117801, Name: "create_ai_thread_table"},
		{Version: 20261016118102, Name: "create_ai_response_feedback_table"},
		{Version: 20261016118103, Name: "create_user_group_table"},
		{Version: 20261016118104, Name: "seed_default_user_groups"},
		{Version: 20261220000003, Name: "create_vod_table"},
		{Version: 20261220000010, Name: "create_vod_i18n"},
		{Version: 20261221000001, Name: "create_role_table"},
		{Version: 20261221000002, Name: "create_role_i18n"},
		{Version: 20261221000003, Name: "create_vod_person"},
		{Version: 20261222000001, Name: "create_user_table"},
		{Version: 20261222000002, Name: "create_user_group_map_table"},
		{Version: 20261222000003, Name: "create_image_sync_failure_table"},
		{Version: 20261223000001, Name: "create_art_tables"},
		{Version: 20261223000002, Name: "create_manga_table"},
		{Version: 20261223000003, Name: "create_theme_display_config_table"},
		{Version: 20261223000004, Name: "add_seo_fields_to_content_tables"},
		{Version: 20261223000005, Name: "create_seo_ai_result_table"},
		{Version: 20261224000001, Name: "create_content_relation_table"},
		{Version: 20261224000002, Name: "create_art_i18n_table"},
		{Version: 20261224000003, Name: "create_manga_i18n_table"},
		{Version: 20261224000004, Name: "create_manga_chapter_table"},
		{Version: 20261224000005, Name: "create_topic_table"},
		{Version: 20261224000006, Name: "create_topic_i18n"},
		{Version: 20261224000007, Name: "create_website_table"},
		{Version: 20261224000008, Name: "create_website_i18n"},
		{Version: 20261224000009, Name: "create_user_record_table"},
		{Version: 20261224000010, Name: "create_live_category"},
		{Version: 20261224000011, Name: "create_live_table"},
		{Version: 20261224000012, Name: "create_live_url_table"},
		{Version: 20261224000013, Name: "create_live_i18n"},
		{Version: 20261224000014, Name: "create_coupon_table"},
		{Version: 20261224000015, Name: "create_coupon_user_table"},
		{Version: 20261224000016, Name: "create_card_table"},
		{Version: 20261224000017, Name: "create_payment_order_table"},
		{Version: 20261224000018, Name: "create_mall_goods_table"},
		{Version: 20261224000019, Name: "create_mall_order_table"},
		{Version: 20261224000020, Name: "create_vod_play_source"},
		{Version: 20261224000021, Name: "create_vod_play_url"},
		{Version: 20261224000022, Name: "create_vod_down_source"},
		{Version: 20261224000023, Name: "create_vod_down_url"},
		{Version: 20261224000024, Name: "create_vod_plot"},
		{Version: 20261224000025, Name: "create_vod_search"},
		{Version: 20261224000026, Name: "create_vod_play_fail"},
		{Version: 20261224000027, Name: "create_vod_audit_rule"},
		{Version: 20261224000028, Name: "create_vod_audit_rule_hit"},
		{Version: 20261224000029, Name: "create_search_query_log"},
		{Version: 20261224000030, Name: "create_notify"},
		{Version: 20261224000031, Name: "create_notify_read"},
		{Version: 20261224000032, Name: "create_push_queue"},
		{Version: 20261224000033, Name: "create_share_log"},
		{Version: 20261225000001, Name: "create_comment_table"},
		{Version: 20261225000002, Name: "create_danmaku_table"},
		{Version: 20261225000003, Name: "create_type_i18n_table"},
		{Version: 20261225000004, Name: "create_type_clean_backup_table"},
		{Version: 20261225000005, Name: "create_user_oauth_table"},
		{Version: 20261225000006, Name: "create_content_batch_task_table"},
		{Version: 20261225000007, Name: "create_domain_table"},
		{Version: 20261225000008, Name: "create_points_log"},
		{Version: 20261225000009, Name: "create_site"},
		{Version: 20261226000001, Name: "create_gbook_table"},
		{Version: 20261226000002, Name: "create_url_rule_history_table"},
		{Version: 20261226000003, Name: "create_plugin_table"},
		{Version: 20261226000004, Name: "create_downloader_table"},
		{Version: 20261226000005, Name: "create_player_table"},
		{Version: 20261226000006, Name: "create_play_server_table"},
		{Version: 20261226000007, Name: "create_content_unlock_table"},
		{Version: 20261227000001, Name: "create_user_follow_table"},
		{Version: 20261227000002, Name: "create_chat_message_table"},
		{Version: 20261227000003, Name: "create_dynamic_table"},
	}
}

// classifyTable reports the namespace a table belongs to. unknown is true for a
// table that is neither an example table nor a known business table — the
// contract requires every table in the database to be classifiable, so an
// unknown table is a contract violation, never silently ignored.
func classifyTable(name string) (example, business, unknown bool) {
	switch {
	case strings.HasPrefix(name, "exa_"):
		return true, false, false
	case strings.HasPrefix(name, "sys_"), slices.Contains(businessMigrationTables, name):
		return false, true, false
	}
	switch name {
	case "casbin_rule", "gva_announcements_info", "jwt_blacklists":
		return false, true, false
	}
	return false, false, true
}

// mustServerDSN reads and validates F00_TEST_MYSQL_DSN: a server-level DSN with
// no database name (ending in '/'), e.g. root:pw@tcp(mysql:3306)/. Unset →
// skip (the unit run has no external service); set but misparsed/with a db name
// → fail, so an unprovisioned environment can never masquerade as a green run.
func mustServerDSN(t *testing.T) *mysql.Config {
	t.Helper()
	dsn := os.Getenv("F00_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("F00_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 实例（服务级 DSN，无库名，形如 root:pw@tcp(mysql:3306)/）")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse F00_TEST_MYSQL_DSN: %v", err)
	}
	if cfg.DBName != "" {
		t.Fatalf("F00_TEST_MYSQL_DSN 必须是服务级 DSN（无库名，以 / 结尾），got %q", cfg.DBName)
	}
	return cfg
}

// openDedicatedDB provisions a throwaway database (unique per run) and opens a
// production-faithful *gorm.DB onto it: DefaultStringSize 191 (matching
// initialize.initMysqlDatabase / InitDB's EnsureDB), ENGINE=InnoDB table
// options and DisableForeignKeyConstraintWhenMigrating. The cleanup drops only
// this run's database and closes its handle.
func openDedicatedDB(t *testing.T, cfg *mysql.Config, prefix string) *gorm.DB {
	t.Helper()

	adminCfg := *cfg
	admin, err := gorm.Open(gormmysql.Open(adminCfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql server: %v", err)
	}
	name := fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci").Error; err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	if s, err := admin.DB(); err == nil {
		_ = s.Close()
	}

	dbCfg := *cfg
	dbCfg.DBName = name
	dbCfg.ParseTime = true
	dbCfg.Loc = time.UTC
	if dbCfg.Params == nil {
		dbCfg.Params = map[string]string{}
	}
	dbCfg.Params["charset"] = "utf8mb4"

	db, err := gorm.Open(gormmysql.New(gormmysql.Config{
		DSN:                       dbCfg.FormatDSN(),
		DefaultStringSize:         191,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatalf("open mysql db %s: %v", name, err)
	}
	db.InstanceSet("gorm:table_options", "ENGINE=InnoDB")

	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
		adminCfg := *cfg
		admin, aerr := gorm.Open(gormmysql.Open(adminCfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if aerr == nil {
			_ = admin.Exec("DROP DATABASE IF EXISTS `" + name + "`")
			if s, err := admin.DB(); err == nil {
				_ = s.Close()
			}
		}
	})
	return db
}

// allTables returns the full set of physical tables in the database.
func allTables(t *testing.T, db *gorm.DB) map[string]bool {
	t.Helper()
	tables, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatalf("GetTables: %v", err)
	}
	out := make(map[string]bool, len(tables))
	for _, name := range tables {
		out[name] = true
	}
	return out
}

// namespaceSubsets partitions a table set into its example and business subsets
// and rejects any unclassifiable (unknown) table.
func namespaceSubsets(t *testing.T, tables map[string]bool, path string) (example, business map[string]bool) {
	t.Helper()
	example = map[string]bool{}
	business = map[string]bool{}
	for name := range tables {
		ex, biz, unknown := classifyTable(name)
		if unknown {
			t.Fatalf("[%s] 无法分类的表 %s（既非 exa_*/sys_* 也非已知业务表）", path, name)
		}
		if ex {
			example[name] = true
		}
		if biz {
			business[name] = true
		}
	}
	return example, business
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// setDiff returns the elements present in a but not in b.
func setDiff(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		if !b[k] {
			out[k] = true
		}
	}
	return out
}

// fingerprint computes the stable versionledger schema fingerprint for the
// restart idempotency assertion.
func fingerprint(t *testing.T, db *gorm.DB) string {
	t.Helper()
	fp, err := versionledger.New(versionledger.NewGormStore(db)).Fingerprint(context.Background())
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	return fp
}

// assertTableNamespaces verifies the example/business namespace contract for
// one path: the example tables all exist, the core business tables all exist,
// the business migration tables all exist, the two namespaces are disjoint, and
// no unclassifiable table exists.
func assertTableNamespaces(t *testing.T, db *gorm.DB, path string) {
	t.Helper()
	all := allTables(t, db)
	example, business := namespaceSubsets(t, all, path)

	for _, name := range exampleTableNames {
		if !example[name] {
			t.Fatalf("[%s] 示例表 %s 未创建（实际表：%v）", path, name, sortedKeys(all))
		}
	}
	for _, name := range coreBusinessTables {
		if !business[name] {
			t.Fatalf("[%s] 业务表 %s 未创建", path, name)
		}
	}
	for _, name := range businessMigrationTables {
		if !business[name] {
			t.Fatalf("[%s] 业务迁移表 %s 未创建", path, name)
		}
	}

	for name := range example {
		if business[name] {
			t.Fatalf("[%s] 示例表 %s 混入业务命名空间", path, name)
		}
	}
	for name := range business {
		if example[name] {
			t.Fatalf("[%s] 业务表 %s 混入示例命名空间", path, name)
		}
	}
}

// assertLedger verifies the version ledger is present and consistent: the
// schema_migrations table exists and records exactly the expected business
// versions, names and applied timestamps, in ascending order (账本记录一致).
func assertLedger(t *testing.T, db *gorm.DB) {
	t.Helper()
	if !db.Migrator().HasTable("schema_migrations") {
		t.Fatal("schema_migrations 账本表未创建")
	}
	var rows []ledgerRow
	if err := db.Raw(`SELECT version, name, applied_at FROM schema_migrations ORDER BY version`).Scan(&rows).Error; err != nil {
		t.Fatalf("read schema_migrations: %v", err)
	}
	want := expectedLedger()
	if len(rows) != len(want) {
		t.Fatalf("账本行数 = %d, want %d（%v）", len(rows), len(want), rows)
	}
	for i := range want {
		if rows[i].Version != want[i].Version {
			t.Fatalf("账本版本[%d] = %d, want %d", i, rows[i].Version, want[i].Version)
		}
		if rows[i].Name != want[i].Name {
			t.Fatalf("账本迁移名[%d] = %q, want %q", i, rows[i].Name, want[i].Name)
		}
		if rows[i].AppliedAt.IsZero() {
			t.Fatalf("账本迁移[%d]（%s）applied_at 为零值", i, want[i].Name)
		}
	}
}

// assertControlledFirstAdmin verifies the controlled first-super-admin boundary
// (H04 受控首管): exactly one enabled super-admin (authority_id=888, enable=1)
// and exactly one system "admin:create" audit row with the correct actor and
// target — never recreated on replay and never missing its audit.
func assertControlledFirstAdmin(t *testing.T, db *gorm.DB) {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT COUNT(*) FROM sys_users WHERE authority_id = ? AND enable = ? AND deleted_at IS NULL`,
		bootstrap.SuperAdminAuthorityID, bootstrap.EnableNormal).Scan(&n).Error; err != nil {
		t.Fatalf("count super-admin: %v", err)
	}
	if n != 1 {
		t.Fatalf("启用超管数 = %d, want 1（受控首管不得重复建号）", n)
	}

	var audit struct {
		Action         string
		AdminUsername  string
		AdminID        int64
		TargetResource string
		Success        int64
	}
	if err := db.Raw(`SELECT action, admin_username, admin_id, target_resource, success FROM admin_audit`).
		Scan(&audit).Error; err != nil {
		t.Fatalf("read admin_audit: %v", err)
	}
	var auditCount int64
	if err := db.Raw(`SELECT COUNT(*) FROM admin_audit`).Scan(&auditCount).Error; err != nil {
		t.Fatalf("count admin_audit: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("admin_audit 审计行数 = %d, want 1（首次建号只写一次审计，不得漏记）", auditCount)
	}
	if audit.Action != bootstrap.AuditActionBootstrap {
		t.Fatalf("admin_audit.action = %q, want %q", audit.Action, bootstrap.AuditActionBootstrap)
	}
	if audit.AdminUsername != bootstrap.AuditSystemAdminUsername {
		t.Fatalf("admin_audit.admin_username = %q, want %q", audit.AdminUsername, bootstrap.AuditSystemAdminUsername)
	}
	if audit.TargetResource != bootstrap.AuditTargetResourceAdmin {
		t.Fatalf("admin_audit.target_resource = %q, want %q", audit.TargetResource, bootstrap.AuditTargetResourceAdmin)
	}
	if audit.Success != 1 {
		t.Fatalf("admin_audit.success = %d, want 1", audit.Success)
	}
}

// setupRegisterGlobals points the production globals at the isolated database
// for the RegisterTables path and restores them afterwards.
func setupRegisterGlobals(t *testing.T, db *gorm.DB, disableAutoMigrate bool) {
	t.Helper()
	oldDB := global.GVA_DB
	oldLog := global.GVA_LOG
	oldCfg := global.GVA_CONFIG
	oldVP := global.GVA_VP
	oldActive := global.GVA_ACTIVE_DBNAME
	t.Cleanup(func() {
		global.GVA_DB = oldDB
		global.GVA_LOG = oldLog
		global.GVA_CONFIG = oldCfg
		global.GVA_VP = oldVP
		global.GVA_ACTIVE_DBNAME = oldActive
	})
	global.GVA_DB = db
	global.GVA_LOG = zap.NewNop()
	global.GVA_CONFIG.System.DbType = "mysql"
	global.GVA_CONFIG.System.DisableAutoMigrate = disableAutoMigrate
}

// setupInitGlobals points the production globals at the isolated stack for the
// InitDB path and restores them afterwards.
func setupInitGlobals(t *testing.T, dbName string) {
	t.Helper()
	oldDB := global.GVA_DB
	oldLog := global.GVA_LOG
	oldCfg := global.GVA_CONFIG
	oldVP := global.GVA_VP
	oldActive := global.GVA_ACTIVE_DBNAME
	t.Cleanup(func() {
		global.GVA_DB = oldDB
		global.GVA_LOG = oldLog
		global.GVA_CONFIG = oldCfg
		global.GVA_VP = oldVP
		global.GVA_ACTIVE_DBNAME = oldActive
	})

	v := viper.New()
	v.SetConfigFile(filepath.Join(t.TempDir(), "config.yaml"))
	v.SetConfigType("yaml")
	global.GVA_VP = v

	global.GVA_LOG = zap.NewNop()
	global.GVA_CONFIG.JWT.SigningKey = "f00-test-signing-key"
	global.GVA_CONFIG.JWT.ExpiresTime = "168h"
	global.GVA_CONFIG.JWT.BufferTime = "24h"
	global.GVA_CONFIG.JWT.Issuer = "f00-test"
	global.GVA_CONFIG.System.RouterPrefix = ""
	global.GVA_CONFIG.System.UseRedis = false
	global.GVA_CONFIG.System.DisableAutoMigrate = false
	global.GVA_CONFIG.Local.StorePath = filepath.Join(t.TempDir(), "assets")

	active := dbName
	global.GVA_ACTIVE_DBNAME = &active
}

// TestF00 is the F00 domain entry for the two table-creation paths, the
// example/business namespace isolation contract, the ledger consistency, the
// controlled first-admin boundary and the restart idempotency. It fails (not
// skips) when the independent MySQL precondition is present but unusable.
func TestF00(t *testing.T) {
	cfg := mustServerDSN(t)

	var registerFull, registerExample, registerBusiness map[string]bool
	var ensureFull, ensureExample, ensureBusiness map[string]bool

	t.Run("register_tables_path", func(t *testing.T) {
		db := openDedicatedDB(t, cfg, "f00_register")
		setupRegisterGlobals(t, db, false)

		// Path 1: the startup AutoMigrate + versioned-migrations path.
		initialize.RegisterTables()

		registerFull = allTables(t, db)
		registerExample, registerBusiness = namespaceSubsets(t, registerFull, "register_tables")

		assertTableNamespaces(t, db, "register_tables")
		assertLedger(t, db)

		// 契约 4/5：Casbin 表必须经两条路径都存在。当前实现 RegisterTables
		// 未迁移 casbin_rule —— 这里按 SPEC 断言存在，而非把缺失绿化为预期。
		if !registerFull["casbin_rule"] {
			t.Fatal("契约违反：RegisterTables 空库路径未创建 casbin_rule（Casbin 表存在是两条路径的共同要求）；需在 server/initialize/gorm.go 补迁移 adapter.CasbinRule")
		}
	})

	t.Run("ensure_tables_path", func(t *testing.T) {
		host, port, err := net.SplitHostPort(cfg.Addr)
		if err != nil {
			t.Fatalf("split addr %q: %v", cfg.Addr, err)
		}
		dbName := fmt.Sprintf("f00_initdb_%d", time.Now().UnixNano())

		// 在 InitDB 之前注册清理：即使 InitDB 中途失败（EnsureDB 已建库但
		// 后续失败），本次临时库仍会被回收，不在共享 MySQL 上遗留。
		t.Cleanup(func() {
			if db := global.GVA_DB; db != nil {
				if s, err := db.DB(); err == nil {
					_ = s.Close()
				}
			}
			adminCfg := *cfg
			admin, aerr := gorm.Open(gormmysql.Open(adminCfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			if aerr == nil {
				_ = admin.Exec("DROP DATABASE IF EXISTS `" + dbName + "`")
				if s, err := admin.DB(); err == nil {
					_ = s.Close()
				}
			}
		})
		setupInitGlobals(t, dbName)

		initConf := request.InitDB{
			AdminPassword: strongPassword,
			DBType:        "mysql",
			Host:          host,
			Port:          port,
			UserName:      cfg.User,
			Password:      cfg.Passwd,
			DBName:        dbName,
		}
		// Path 2: the /init (InitDB) path — createTables runs the ensureTables
		// initializer (AutoMigrate sys_* + casbin_rule + example.Exa* +
		// announcement), the schema-migration gate applies the versioned
		// migrations, and the controlled bootstrap mints the first super-admin.
		if err := (&system.InitDBService{}).InitDB(initConf); err != nil {
			t.Fatalf("InitDB: %v", err)
		}
		db := global.GVA_DB

		ensureFull = allTables(t, db)
		ensureExample, ensureBusiness = namespaceSubsets(t, ensureFull, "ensure_tables")

		assertTableNamespaces(t, db, "ensure_tables")
		assertLedger(t, db)
		if !ensureFull["casbin_rule"] {
			t.Fatal("casbin_rule 表不存在（Casbin 表必须经 InitDB 路径创建）")
		}
		assertControlledFirstAdmin(t, db)

		t.Run("restart_does_not_change_business_tables", func(t *testing.T) {
			fpBefore := fingerprint(t, db)
			businessBefore := map[string]bool{}
			for k := range ensureBusiness {
				businessBefore[k] = true
			}
			ledgerBefore := expectedLedger()

			// 应用重启：生产安全路径 disable-auto-migrate=true（关闭 GVA/biz
			// AutoMigrate，仅重放版本化迁移）。与 H04 的 startup_migration_idempotent
			// 同一口径。必须幂等：不漂移、不重复建号、不漏记审计。
			global.GVA_CONFIG.System.DisableAutoMigrate = true
			initialize.RegisterTables()

			if fpAfter := fingerprint(t, db); fpAfter != fpBefore {
				t.Fatalf("重启后 schema 指纹漂移：\nbefore=%s\nafter=%s", fpBefore, fpAfter)
			}
			all := allTables(t, db)
			_, businessAfter := namespaceSubsets(t, all, "restart")
			if !reflect.DeepEqual(businessAfter, businessBefore) {
				t.Fatalf("重启后业务表集合变化：\nbefore=%v\nafter=%v", sortedKeys(businessBefore), sortedKeys(businessAfter))
			}
			assertLedger(t, db)
			assertControlledFirstAdmin(t, db)
			_ = ledgerBefore
		})

		t.Run("default_restart_preserves_username_unique_index", func(t *testing.T) {
			// 契约 7：应用重启不改业务表。默认 disable-auto-migrate=false 下，
			// 启动路径 RegisterTables 会对 sys_users 重跑 GORM AutoMigrate。
			// SysUser.Username 模型是 gorm:"index"（非唯一），而版本化迁移
			// adminbootstrap 添加的 uk_sys_users_username 唯一索引恰好落在 GORM
			// 命名策略生成的约束名上，于是 MigrateColumnUnique 把它当作
			// "模型未声明的唯一约束"删除 —— 受控首管的并发唯一键 backstop 被
			// 静默移除。这里按 SPEC 断言索引必须保留；当前实现会违反（索引被删）。
			if !db.Migrator().HasIndex("sys_users", "uk_sys_users_username") {
				t.Fatal("InitDB 后 uk_sys_users_username 唯一索引应存在（迁移已应用）")
			}
			global.GVA_CONFIG.System.DisableAutoMigrate = false
			initialize.RegisterTables()
			if !db.Migrator().HasIndex("sys_users", "uk_sys_users_username") {
				t.Fatal("契约违反：默认 AutoMigrate 重启后 uk_sys_users_username 唯一索引被删除（受控首管唯一 backstop 丢失）；需把 SysUser.Username 改为 uniqueIndex 或默认禁用 AutoMigrate")
			}
			assertLedger(t, db)
			assertControlledFirstAdmin(t, db)
		})
	})

	t.Run("two_paths_converge", func(t *testing.T) {
		// 契约 5：两条路径建表结果一致。逐命名空间 + 全表集合比对；任何差异
		// 都是契约违反（不是绿化的固定差异）。
		if registerFull == nil || ensureFull == nil {
			t.Fatal("前置路径未产出表集合，无法比对")
		}
		if !reflect.DeepEqual(registerExample, ensureExample) {
			t.Errorf("示例表集合不一致：\n  仅 register_tables 有: %v\n  仅 ensure_tables 有: %v",
				sortedKeys(setDiff(registerExample, ensureExample)),
				sortedKeys(setDiff(ensureExample, registerExample)))
		}
		if !reflect.DeepEqual(registerBusiness, ensureBusiness) {
			t.Errorf("业务表集合不一致：\n  仅 register_tables 有: %v\n  仅 ensure_tables 有: %v",
				sortedKeys(setDiff(registerBusiness, ensureBusiness)),
				sortedKeys(setDiff(ensureBusiness, registerBusiness)))
		}
		if !reflect.DeepEqual(registerFull, ensureFull) {
			t.Errorf("全表集合不一致（两条路径建表结果不一致）：\n  仅 register_tables 有: %v\n  仅 ensure_tables 有: %v",
				sortedKeys(setDiff(registerFull, ensureFull)),
				sortedKeys(setDiff(ensureFull, registerFull)))
		}
	})
}
