package initialize

import (
	"context"
	"path/filepath"
	"testing"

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
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openMigrationTestDB 打开一个独立临时 SQLite，供迁移接线测试用（仅合成数据）。
func openMigrationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "mig.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// sqliteMigrations 是 SQLite 兼容的合成迁移（真实 open_app DDL 为 MySQL 方言，
// 已由 H02/H03 在 MySQL 8.4 实测；此处验证 versionledger 应用/账本/幂等机制）。
var sqliteMigrations = []versionledger.Migration{
	{Version: 1, Name: "synthetic_one", Up: []string{`CREATE TABLE IF NOT EXISTS m_one (id INTEGER PRIMARY KEY)`}, Down: []string{`DROP TABLE IF EXISTS m_one`}},
	{Version: 2, Name: "synthetic_two", Up: []string{`CREATE TABLE IF NOT EXISTS m_two (id INTEGER PRIMARY KEY)`}, Down: []string{`DROP TABLE IF EXISTS m_two`}},
}

// TestBusinessMigrationsAssembled 锁定整合人串行 DDL 装配：当前有序列表含 actor、
// D17 open_app、F00 adminbootstrap、alert_event/access_log、D16 schedule、
// bufferflush、sign、update、annex、actor_i18n、annex_tool_*、alert_rule、
// ai_thread、ai_response_feedback，与各域 Migrations() 逐项一致且严格升序（不复制、
// 不遗漏、不改写版本）。
func TestBusinessMigrationsAssembled(t *testing.T) {
	got := businessMigrations()
	want := make([]versionledger.Migration, 0, 20)
	want = append(want, actor.Migrations()...)
	want = append(want, openapp.Migrations()...)
	want = append(want, adminbootstrap.Migrations()...)
	want = append(want, alertevent.Migrations()...)
	want = append(want, accesslog.Migrations()...)
	want = append(want, schedule.Migrations()...)
	want = append(want, bufferflush.Migrations()...)
	want = append(want, signschema.Migrations()...)
	want = append(want, update.Migrations()...)
	want = append(want, annex.Migrations()...)
	want = append(want, actori18n.Migrations()...)
	want = append(want, annextooltask.Migrations()...)
	want = append(want, annextooltaskrow.Migrations()...)
	want = append(want, annextoolexecution.Migrations()...)
	want = append(want, classschema.Migrations()...)
	want = append(want, configschema.Migrations()...)
	want = append(want, contenttag.Migrations()...)
	want = append(want, typeschema.Migrations()...)
	want = append(want, tagschema.Migrations()...)
	want = append(want, contentclass.Migrations()...)
	want = append(want, alertrule.Migrations()...)
	want = append(want, aithread.Migrations()...)
	want = append(want, airesponsefeedback.Migrations()...)
	want = append(want, usergroupschema.Migrations()...)
	want = append(want, seedDefaultUserGroups())
	want = append(want, vodschema.Migrations()...)
	want = append(want, vodi18n.Migrations()...)
	want = append(want, roleschema.Migrations()...)
	want = append(want, rolei18n.Migrations()...)
	want = append(want, vodperson.Migrations()...)
	want = append(want, memberSchemaMigrations()...)
	want = append(want, contentseo.Migrations()...)
	want = append(want, contentAdminMigrations()...)
	want = append(want, frontendMigrations()...)
	if len(got) != len(want) {
		t.Fatalf("businessMigrations() len = %d, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i].Version != want[i].Version || got[i].Name != want[i].Name {
			t.Fatalf("businessMigrations()[%d] = {version=%d name=%q}, want {version=%d name=%q}",
				i, got[i].Version, got[i].Name, want[i].Version, want[i].Name)
		}
	}
	if err := versionledger.Validate(got); err != nil {
		t.Fatalf("businessMigrations() 非严格升序: %v", err)
	}
	if got[0].Version != actor.Version {
		t.Fatalf("businessMigrations() first = %d, want actor %d", got[0].Version, actor.Version)
	}
	if got[len(got)-53].Version != 20261223000005 {
		t.Fatal("unexpected pre-admin ledger head")
	}
	if got[len(got)-20].Version != 20261224000033 {
		t.Fatal("unexpected admin ledger boundary")
	}
	if got[len(got)-12].Version != 20261225000008 {
		t.Fatal("unexpected ledger before site")
	}
	if got[len(got)-11].Version != 20261225000009 {
		t.Fatal("site migration out of order")
	}
	if got[len(got)-8].Version != 20261226000003 {
		t.Fatal("plugin migration out of order")
	}
	if got[len(got)-5].Version != 20261226000006 {
		t.Fatal("play server migration out of order")
	}
	if got[len(got)-4].Version != 20261226000007 {
		t.Fatal("content unlock migration out of order")
	}
	if got[len(got)-1].Version != 20261227000003 {
		t.Fatalf("businessMigrations() last = %d, want %d", got[len(got)-1].Version, 20261227000003)
	}
}

// TestSchemaMigrationGateOrder verifies the migration gate ordering contract:
// schemaMigrationGate (order 10) runs after the default-credentials gate (order
// 9) and before the stock user seed, so admin_audit + username UK exist before
// bootstrap.Initialize. source/system 的用户 seed 顺序为
// api(11)→apiIgnore(12)→casbin(13)→authority(14)→user(15)，即 InitOrderSystem+5。
func TestSchemaMigrationGateOrder(t *testing.T) {
	const stockUserSeedOrder = system.InitOrderSystem + 5
	if initOrderSchemaMigration != system.InitOrderSystem {
		t.Fatalf("initOrderSchemaMigration = %d, want %d", initOrderSchemaMigration, system.InitOrderSystem)
	}
	if initOrderSchemaMigration <= initOrderAdminSeedGate {
		t.Fatalf("initOrderSchemaMigration = %d, want > initOrderAdminSeedGate %d", initOrderSchemaMigration, initOrderAdminSeedGate)
	}
	if initOrderSchemaMigration >= stockUserSeedOrder {
		t.Fatalf("initOrderSchemaMigration = %d, want < stock user seed %d", initOrderSchemaMigration, stockUserSeedOrder)
	}
}

// TestSchemaMigrationGateFailsClosedMissingDB verifies the migration gate's
// InitializeData refuses to run without a db in the context (缺依赖安全失败).
func TestSchemaMigrationGateFailsClosedMissingDB(t *testing.T) {
	g := &schemaMigrationGate{}
	if g.TableCreated(context.Background()) != true {
		t.Fatal("TableCreated() = false, want true (gate has no table to create)")
	}
	if g.DataInserted(context.Background()) {
		t.Fatal("DataInserted() = true, want false (migrations must always run)")
	}
	if _, err := g.InitializeData(context.Background()); err == nil {
		t.Fatal("InitializeData(no db) = nil, want error (fail-closed)")
	}
	ctx := context.WithValue(context.Background(), "db", (*gorm.DB)(nil))
	if _, err := g.InitializeData(ctx); err == nil {
		t.Fatal("InitializeData(nil db) = nil, want error (fail-closed)")
	}
}

// TestRunSchemaMigrations 验证迁移接线：versionledger 应用合成迁移、记账、幂等
// 重放 0 增量、nil db fail-closed。
func TestRunSchemaMigrations(t *testing.T) {
	t.Run("applies_and_records_ledger", func(t *testing.T) {
		db := openMigrationTestDB(t)
		applied, err := runSchemaMigrations(db, sqliteMigrations)
		if err != nil {
			t.Fatalf("runSchemaMigrations: %v", err)
		}
		if applied != len(sqliteMigrations) {
			t.Fatalf("applied = %d, want %d", applied, len(sqliteMigrations))
		}
		var versions []int
		if err := db.Raw(`SELECT version FROM schema_migrations ORDER BY version`).Scan(&versions).Error; err != nil {
			t.Fatalf("read ledger: %v", err)
		}
		if len(versions) != len(sqliteMigrations) {
			t.Fatalf("ledger rows = %d, want %d", len(versions), len(sqliteMigrations))
		}
		for _, tbl := range []string{"m_one", "m_two", "schema_migrations"} {
			if !db.Migrator().HasTable(tbl) {
				t.Fatalf("table %s not created", tbl)
			}
		}
	})

	t.Run("idempotent_replay", func(t *testing.T) {
		db := openMigrationTestDB(t)
		if _, err := runSchemaMigrations(db, sqliteMigrations); err != nil {
			t.Fatalf("first run: %v", err)
		}
		applied, err := runSchemaMigrations(db, sqliteMigrations)
		if err != nil {
			t.Fatalf("second run: %v", err)
		}
		if applied != 0 {
			t.Fatalf("second run applied = %d, want 0 (幂等)", applied)
		}
	})

	t.Run("nil_db_fails_closed", func(t *testing.T) {
		if _, err := runSchemaMigrations(nil, sqliteMigrations); err == nil {
			t.Fatal("runSchemaMigrations(nil) = nil, want error (fail-closed)")
		}
	})
}

// TestRunSchemaMigrationsSingleConnection 锁定 runSchemaMigrations 的串行单连接
// 契约：一份迁移的多条语句必须跑在同一条连接上（SQLite 的 TEMP 表是会话级对象，
// 第二条语句 INSERT 到第一条语句创建的 TEMP 表，若被连接池分到不同连接会报
// "no such table"）。这对应生产 MySQL 里 adminbootstrap 的 sys_users.username
// UNIQUE KEY 迁移——其 @var/PREPARE/EXECUTE 是会话级状态，必须同连接执行。
func TestRunSchemaMigrationsSingleConnection(t *testing.T) {
	db := openMigrationTestDB(t)
	// 关掉空闲连接复用（SetMaxIdleConns(0)）：database/sql 会为每条语句新开连接，
	// 若不靠 db.Connection 固定单连接，会话级 TEMP 表会在下一条语句丢失（对照旧实现
	// 会报 "no such table"）。这锁定 runSchemaMigrations 的串行单连接契约，并对应
	// 生产 MySQL 连接池在并发借用下可能把同一迁移的多条语句分到不同连接的风险。
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxIdleConns(0)
	sessionScoped := []versionledger.Migration{
		{
			Version: 100,
			Name:    "session_scoped_probe",
			Up: []string{
				`CREATE TEMP TABLE mgo_session_probe (x INTEGER)`,
				`INSERT INTO mgo_session_probe (x) VALUES (1)`,
			},
			Down: []string{`DROP TABLE IF EXISTS mgo_session_probe`},
		},
	}
	applied, err := runSchemaMigrations(db, sessionScoped)
	if err != nil {
		t.Fatalf("runSchemaMigrations(session-scoped) = %v, want nil (单连接内会话状态必须可见)", err)
	}
	if applied != 1 {
		t.Fatalf("applied = %d, want 1", applied)
	}
	// 记账仍正常写入（版本已记录）。
	var versions []int
	if err := db.Raw(`SELECT version FROM schema_migrations ORDER BY version`).Scan(&versions).Error; err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	if len(versions) != 1 || versions[0] != 100 {
		t.Fatalf("ledger versions = %v, want [100]", versions)
	}
}
