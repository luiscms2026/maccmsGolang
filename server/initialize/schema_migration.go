// Package initialize 的版本化迁移接线。
//
// 业务表（open_app、admin_audit、sys_users.username 唯一约束等）不用 GORM
// AutoMigrate，而走 F00 版本账本（service/schema/versionledger）：显式 DDL 按
// 版本升序应用、每版记账、拒绝乱序/重复版本、可回退。各域只提供迁移切片（D17
// 的 service/schema/openapp.Migrations()、F00 受控首管的
// service/schema/adminbootstrap.Migrations()），由整合人在此串行装配成有序 DDL
// 列表并在启动时应用。
//
// 接线点（三条路径都覆盖，全部幂等）：
//   - 首次 /init 建库：schemaMigrationGate 初始化器（order=10，早于
//     source/system 用户 seed user=15）在 InitializeData 阶段先应用迁移，
//     admin_audit 表与 sys_users.username 唯一约束在 stock initUser 调用受控
//     首管 bootstrap.Initialize 之前就绪（缺表则 bootstrap 事务回滚）。
//   - 重启/配置重载：initialize.RegisterTables（gorm.go）在 AutoMigrate 之后
//     应用迁移（versionledger.Up 幂等，重放 0 增量）。
//   - 首次建库完成后：init() 订阅 DBReadyNotifier 再应用一次（幂等 0 增量），
//     保证 open_app 表先于 openapp 路由挂载。
//
// 生产数据库为 MySQL 8.4（B03），open_app/admin_audit 的 DDL 为 MySQL 方言；
// 迁移接线单测用 SQLite 兼容 DDL 验证 versionledger 应用/幂等/账本机制，真实
// DDL 已在 MySQL 8.4 上实测（openapp_mysql_test.go / adminbootstrap_mysql_test.go）。
package initialize

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/update"
	accesslog "github.com/flipped-aurora/gin-vue-admin/server/service/schema/access_log"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/actor"
	actori18n "github.com/flipped-aurora/gin-vue-admin/server/service/schema/actor_i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/adminbootstrap"
	airesponsefeedback "github.com/flipped-aurora/gin-vue-admin/server/service/schema/ai_response_feedback"
	aithread "github.com/flipped-aurora/gin-vue-admin/server/service/schema/ai_thread"
	alertevent "github.com/flipped-aurora/gin-vue-admin/server/service/schema/alert_event"
	alertrule "github.com/flipped-aurora/gin-vue-admin/server/service/schema/alert_rule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/annex"
	annextoolexecution "github.com/flipped-aurora/gin-vue-admin/server/service/schema/annex_tool_execution"
	annextooltask "github.com/flipped-aurora/gin-vue-admin/server/service/schema/annex_tool_task"
	annextooltaskrow "github.com/flipped-aurora/gin-vue-admin/server/service/schema/annex_tool_task_row"
	classschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/class"
	configschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/config"
	contentclass "github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_class"
	contenttag "github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_tag"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/contentseo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/openapp"
	roleschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/role"
	rolei18n "github.com/flipped-aurora/gin-vue-admin/server/service/schema/role_i18n"
	signschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/sign"
	tagschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/tag"
	typeschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/type"
	usergroupschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/user_group"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	vodschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod"
	vodi18n "github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_i18n"
	vodperson "github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_person"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// initOrderSchemaMigration 是版本化迁移初始化器的顺序：system.InitOrderSystem
// （=10），早于 source/system 首个 seed（api=11）与 stock 用户 seed（user=15），
// 晚于 admin_seed_gate（order=9，禁默认凭据门控）。这样 InitData 阶段先校验口令
// （弱口令 fail-closed 中止，迁移不执行），再应用迁移，最后 stock initUser 调用
// 受控首管 bootstrap.Initialize 时 admin_audit 与用户名唯一约束已就绪。
const initOrderSchemaMigration = system.InitOrderSystem

// schemaMigrationGate 是受控首管初始化的版本化迁移门：在 InitData 阶段应用
// businessMigrations()（admin_audit + sys_users.username UK + open_app），不写
// 任何业务数据。
type schemaMigrationGate struct{}

func init() {
	system.RegisterInit(initOrderSchemaMigration, &schemaMigrationGate{})
}

// InitializerName 返回唯一初始化器名（不与 source/system 任何 name 冲突）。
func (g *schemaMigrationGate) InitializerName() string { return "schema_migration_gate" }

// TableCreated 无表可建，恒返回 true 使 MigrateTable 在 createTables 中被跳过
// （迁移依赖 sys_users，该表由 initUser.MigrateTable 在 InitTables 阶段创建，
// 因此迁移必须在之后的 InitData 阶段执行）。
func (g *schemaMigrationGate) TableCreated(context.Context) bool { return true }

// DataInserted 恒返回 false：迁移每次 InitDB 都必须执行（versionledger 幂等，
// 重放 0 增量，不会重复应用）。
func (g *schemaMigrationGate) DataInserted(context.Context) bool { return false }

// MigrateTable 不建表，仅透传上下文。
func (g *schemaMigrationGate) MigrateTable(ctx context.Context) (context.Context, error) {
	return ctx, nil
}

// InitializeData 从 InitDB 上下文取 db 并应用版本化迁移。db 缺失或迁移失败时
// fail-closed 返回错误，InitDB 中止，后续 initUser 不运行（缺依赖安全失败）。
func (g *schemaMigrationGate) InitializeData(ctx context.Context) (context.Context, error) {
	db, ok := ctx.Value("db").(*gorm.DB)
	if !ok || db == nil {
		return ctx, errors.New("initialize: schema migration gate missing db in context (fail-closed)")
	}
	if _, err := runSchemaMigrations(db, businessMigrations()); err != nil {
		return ctx, err
	}
	return ctx, nil
}

// businessMigrations 返回本节点的有序版本化迁移列表（整合人串行 DDL 装配）。
// 当前含 D17 open_app（version 20260920000101）、F00 受控首管 adminbootstrap
// （admin_audit 20260921000101、sys_users.username UK 20260921000102）、D16
// schedule（schedule_lock/schedule_run 20260922000101）与 D16 buffer 刷写台账
// （buffer_flush_log 20260922000102）；后续域按版本递增追加。列表交给
// versionledger.Service.Up 应用，乱序/重复版本会被拒绝，不静默漂移。
func businessMigrations() []versionledger.Migration {
	// 严格升序：actor(…0007) → openapp → adminbootstrap → alert_event → access_log
	// → schedule → bufferflush → sign → update → annex(…0105) → actor_i18n →
	// annex_tool_* → alert_rule → ai_thread → ai_response_feedback。
	ms := make([]versionledger.Migration, 0, 20)
	ms = append(ms, actor.Migrations()...)
	ms = append(ms, openapp.Migrations()...)
	ms = append(ms, adminbootstrap.Migrations()...)
	ms = append(ms, alertevent.Migrations()...)
	ms = append(ms, accesslog.Migrations()...)
	ms = append(ms, schedule.Migrations()...)
	ms = append(ms, bufferflush.Migrations()...)
	ms = append(ms, signschema.Migrations()...)
	ms = append(ms, update.Migrations()...)
	ms = append(ms, annex.Migrations()...)
	ms = append(ms, actori18n.Migrations()...)
	ms = append(ms, annextooltask.Migrations()...)
	ms = append(ms, annextooltaskrow.Migrations()...)
	ms = append(ms, annextoolexecution.Migrations()...)
	// D03 分类/标签基表 + D01 config（MOD01 actor 链：config 供启动配置、type 供
	// 分类查找、class/content_class 供详情扩展分类、tag/content_tag 供列表标签筛选）。
	// 版本严格递增（class 114 → content_class 121，content_class 原 116 与 config
	// 冲突已改为 121）。
	ms = append(ms, classschema.Migrations()...)
	ms = append(ms, configschema.Migrations()...)
	ms = append(ms, contenttag.Migrations()...)
	ms = append(ms, typeschema.Migrations()...)
	ms = append(ms, tagschema.Migrations()...)
	ms = append(ms, contentclass.Migrations()...)
	ms = append(ms, alertrule.Migrations()...)
	ms = append(ms, aithread.Migrations()...)
	ms = append(ms, airesponsefeedback.Migrations()...)
	// MOD01 演员详情权限依赖 D08 会员组表 user_group（游客/默认会员/VIP 三组），
	// 否则全新安装下 AllowDetail 读 user_group 直接 1146、游客组未定义恒 403。
	// 版本 20261016118103/…04 紧随 airesponsefeedback（…18102）、早于 vod。
	ms = append(ms, usergroupschema.Migrations()...)
	ms = append(ms, seedDefaultUserGroups())
	// MOD01 演员详情「代表作品」关联影片依赖 D02 vod 主表 + 译文（版本严格递增，
	// 紧接现有最高版本、早于 role/role_i18n/vod_person）。
	ms = append(ms, vodschema.Migrations()...)
	ms = append(ms, vodi18n.Migrations()...)
	// MOD01 actor 关联内容依赖的 D03 角色/影片-人物关联表。role/role_i18n 供
	// 详情「参演角色」，vod_person 供详情「代表作品」；均无外键。
	ms = append(ms, roleschema.Migrations()...)
	ms = append(ms, rolei18n.Migrations()...)
	ms = append(ms, vodperson.Migrations()...)
	// MOD01 会员浏览/管理依赖的 D07 user、D08 user_group_map 与 D15
	// image_sync_failure 表（重版本，沿用各自 schema 切片的 DDL）。
	ms = append(ms, memberSchemaMigrations()...)
	ms = append(ms, contentseo.Migrations()...)
	ms = append(ms, contentAdminMigrations()...)
	ms = append(ms, frontendMigrations()...)
	return ms
}

func BusinessMigrations() []versionledger.Migration {
	return businessMigrations()
}

// seedDefaultUserGroups returns the idempotent data migration that inserts the
// three factory user_group rows (v11 DefaultUserGroupSeed + seed migration
// 20260913000002_seed_default_user_groups.php): id=1 游客 / 2 默认会员 / 3 VIP,
// all with wildcard type_rules `["*"]` and popedom `{"*":{1..5:true}}` (install
// = all open, admin tightens later). ON DUPLICATE KEY UPDATE id=id keeps any
// admin-modified row untouched (never silently overwrite).
func seedDefaultUserGroups() versionledger.Migration {
	return versionledger.Migration{
		Version: 20261016118104,
		Name:    "seed_default_user_groups",
		Up: []string{
			`INSERT INTO user_group (id, name, status, type_rules, popedom, points_day, points_week, points_month, points_year, points_exempt) VALUES
(1, '游客', 1, '["*"]', '{"*":{"1":true,"2":true,"3":true,"4":true,"5":true}}', 0, 0, 0, 0, 0),
(2, '默认会员', 1, '["*"]', '{"*":{"1":true,"2":true,"3":true,"4":true,"5":true}}', 0, 0, 0, 0, 0),
(3, 'VIP', 1, '["*"]', '{"*":{"1":true,"2":true,"3":true,"4":true,"5":true}}', 10, 70, 300, 3600, 1)
ON DUPLICATE KEY UPDATE id = id`,
		},
		Down: []string{
			`DELETE FROM user_group WHERE id IN (1, 2, 3)`,
		},
	}
}

// runSchemaMigrations 用真实 versionledger.GormStore 应用 migrations。
// db 为 nil 时 fail-closed 返回错误。返回本次应用的版本数与错误。
//
// 串行固定单连接：versionledger.GormStore.Apply 逐条 db.Exec 执行迁移语句，而
// MySQL 的用户变量(@var)与 PREPARE/EXECUTE 是会话级状态——连接池在并发借用下可能
// 把同一迁移的多条语句分到不同连接，导致 adminbootstrap 的 sys_users.username
// UNIQUE KEY 迁移（信息_schema 守卫 + 动态 ALTER）丢失会话状态而失败。这里用
// db.Connection 把整份迁移（含全部语句与版本记账）固定在同一条连接上执行；迁移
// 本就应串行于单连接（DDL 语义），单连接也消除了上述会话状态风险。
func runSchemaMigrations(db *gorm.DB, migrations []versionledger.Migration) (int, error) {
	if db == nil {
		return 0, errors.New("initialize: database not ready for schema migrations")
	}
	var applied int
	err := db.Connection(func(tx *gorm.DB) error {
		svc := versionledger.New(versionledger.NewGormStore(tx))
		n, err := svc.Up(context.Background(), migrations)
		applied = n
		return err
	})
	return applied, err
}

func init() {
	// 首次 /init 建库完成后应用版本化迁移（幂等；InitData 阶段的
	// schemaMigrationGate 已先应用，此处 0 增量）。重启/重载路径见 gorm.go
	// RegisterTables（GVA_DB 已就绪时立即执行）。订阅回调在 NotifyDBReady 时
	// 先于 installPlugin / initBizRouter 的回调执行（注册顺序更早），因此
	// open_app 表先于 openapp 路由挂载。
	//
	// 迁移失败 fail-closed：zap.L().Fatal 终止进程，后续回调（含 initBizRouter
	// 的 mount）不会执行，绝不带着缺失的 open_app 表继续挂载管理口。
	GetDBReadyNotifier().Subscribe(func() {
		if _, err := runSchemaMigrations(global.GVA_DB, businessMigrations()); err != nil {
			zap.L().Fatal("schema migrations failed after db ready", zap.Error(err))
		}
	})
}
