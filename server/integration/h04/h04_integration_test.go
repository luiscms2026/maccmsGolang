// Package h04 is the joint cross-group integration acceptance for the H04
// startup-and-routing repairs (repair9). It assembles the REAL production
// router (initialize.Routers) over an isolated MySQL 8.4 + Valkey 9.2.2 and
// proves that the three cross-group P1 fixes are actually connected through
// the production wiring — not merely unit-tested in isolation:
//
//	P1#1 (bootstrap): the super-admin wildcard + the real casbin point chain +
//	       a migration-ready schema, so the admin / schedule / open-app
//	       management routes actually mount and answer;
//	P1#2 (pages):    the internal page listener stays OFF the public/admin
//	       engine (both resolve and cache paths return 404 there);
//	P1#3 (queue):    the schedule trigger enqueues a real job onto the real
//	       Valkey {queues:schedule.run} list AND the real Worker consumes it,
//	       completing the run and resetting the lock — a genuine closed loop,
//	       not a producer-only half.
//
// The schema and first super-admin are produced by the REAL startup path —
// service/system.InitDBService.InitDB (admin_seed_gate → versioned migrations →
// source/system seeds including the controlled bootstrap.Initialize +
// grantSuperAdminWildcard) — never by hand-written DDL or a hand-seeded
// super-admin. The startup-migration path is additionally exercised through
// initialize.RegisterTables with DisableAutoMigrate (idempotent replay).
//
// It is gated on H04_TEST_MYSQL_DSN / H04_TEST_VALKEY_ADDR exactly like the
// other integration slices: unset → skip (the unit run has no external
// service); set but unreachable → fail (never silently pass).
package h04

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/initialize"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/bootstrap"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/songzhibin97/gkit/cache/local_cache"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	superAuthorityID = uint(888) // D01 super-admin (casbin_rule "888","*","*")
	testAESKeyHex    = "2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a"
	strongPassword   = "StrongPass1" // v11 PasswordPolicy: 8-72 bytes, letter+digit
)

// testDSNConfig carries the parsed isolated-MySQL connection settings. The DSN
// is injected via environment only (synthetic, ephemeral, per run).
type testDSNConfig struct {
	user   string
	pass   string
	addr   string
	dbName string
}

func mustDSN(t *testing.T) testDSNConfig {
	t.Helper()
	dsn := os.Getenv("H04_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("H04_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 实例")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse H04_TEST_MYSQL_DSN: %v", err)
	}
	return testDSNConfig{user: cfg.User, pass: cfg.Passwd, addr: cfg.Addr, dbName: cfg.DBName}
}

func openValkey(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("H04_TEST_VALKEY_ADDR")
	if addr == "" {
		t.Skip("H04_TEST_VALKEY_ADDR 未设置；需指向独立合成 Valkey 实例")
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 13})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		t.Fatalf("valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(context.Background()).Err(); err != nil {
		t.Fatalf("valkey flushdb: %v", err)
	}
	return rdb
}

// openAdminSQL opens a raw admin connection with no default database, used only
// to create/drop the per-run isolated database (never to touch app data).
func openAdminSQL(t *testing.T, cfg testDSNConfig) *sql.DB {
	t.Helper()
	dsn := fmt.Sprintf("%s:%s@tcp(%s)/", cfg.user, cfg.pass, cfg.addr)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatalf("open admin sql: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Ping(); err != nil {
		t.Fatalf("ping admin sql: %v", err)
	}
	return db
}

// freshDatabase returns a unique per-run database name and provisions it (drop
// any leftover, create empty). The cleanup drops it so only this run's resource
// is reclaimed.
func freshDatabase(t *testing.T, admin *sql.DB) string {
	t.Helper()
	name := fmt.Sprintf("h04_joint_%d", time.Now().UnixNano())
	for _, stmt := range []string{
		"DROP DATABASE IF EXISTS " + name,
		"CREATE DATABASE " + name + " CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci",
	} {
		if _, err := admin.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	t.Cleanup(func() {
		_, _ = admin.Exec("DROP DATABASE IF EXISTS " + name)
	})
	return name
}

// setupGlobals points the production globals at the isolated stack and restores
// them afterwards. It mirrors the state initializeSystem (main.go) establishes
// before initialize.Routers() runs, plus a viper instance backed by a temp
// config file so InitDB's WriteConfig can write without touching the host.
func setupGlobals(t *testing.T, dbName string, rdb redis.UniversalClient) {
	t.Helper()
	oldDB := global.GVA_DB
	oldRedis := global.GVA_REDIS
	oldLog := global.GVA_LOG
	oldVP := global.GVA_VP
	oldCfg := global.GVA_CONFIG
	oldCache := global.BlackCache
	oldRoutes := global.GVA_ROUTERS
	oldActiveDB := global.GVA_ACTIVE_DBNAME
	t.Cleanup(func() {
		global.GVA_DB = oldDB
		global.GVA_REDIS = oldRedis
		global.GVA_LOG = oldLog
		global.GVA_VP = oldVP
		global.GVA_CONFIG = oldCfg
		global.BlackCache = oldCache
		global.GVA_ROUTERS = oldRoutes
		global.GVA_ACTIVE_DBNAME = oldActiveDB
	})

	v := viper.New()
	v.SetConfigFile(filepath.Join(t.TempDir(), "config.yaml"))
	v.SetConfigType("yaml")
	global.GVA_VP = v

	global.GVA_CONFIG.JWT.SigningKey = "joint-test-h04-signing-key"
	global.GVA_CONFIG.JWT.ExpiresTime = "168h"
	global.GVA_CONFIG.JWT.BufferTime = "24h"
	global.GVA_CONFIG.JWT.Issuer = "joint-test-h04"
	global.GVA_CONFIG.System.RouterPrefix = ""
	global.GVA_CONFIG.Local.StorePath = filepath.Join(t.TempDir(), "assets")
	global.GVA_CONFIG.System.UseRedis = false

	global.GVA_REDIS = rdb
	global.BlackCache = local_cache.NewCache(local_cache.SetDefaultExpire(24 * time.Hour))
	global.GVA_LOG = zap.NewNop()
	global.GVA_ROUTERS = nil
	active := dbName
	global.GVA_ACTIVE_DBNAME = &active

	t.Setenv(initialize.OpenAppAESKeyEnv, testAESKeyHex)
}

func issueToken(t *testing.T, id uint, authorityID uint, username string) string {
	t.Helper()
	j := utils.NewJWT()
	claims := j.CreateClaims(request.BaseClaims{
		UUID:        uuid.New(),
		ID:          id,
		Username:    username,
		NickName:    username,
		AuthorityId: authorityID,
	})
	token, err := j.CreateToken(claims)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	return token
}

func do(r *gin.Engine, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("x-token", token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// superAdminRow returns the real super-admin id/username minted by the
// controlled first-super-admin path.
func superAdminRow(t *testing.T, db *gorm.DB) (uint, string) {
	t.Helper()
	var id uint
	var username string
	if err := db.Raw(`SELECT id, username FROM sys_users WHERE authority_id = ? AND enable = 1 AND deleted_at IS NULL ORDER BY id LIMIT 1`,
		bootstrap.SuperAdminAuthorityID).Row().Scan(&id, &username); err != nil {
		t.Fatalf("query super-admin: %v", err)
	}
	if id == 0 {
		t.Fatal("no super-admin row after InitDB")
	}
	return id, username
}

func countRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM " + table).Scan(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func hasIndex(t *testing.T, db *gorm.DB, table, index string) bool {
	t.Helper()
	return db.Migrator().HasIndex(table, index)
}

// TestH04CrossGroupAssembly is the joint acceptance: the real production router
// over a real MySQL + Valkey mounts all three H04 management surfaces, keeps the
// internal page endpoints off the public engine, and wires the schedule trigger
// through a real Valkey enqueuer to a real Worker that completes the run.
func TestH04CrossGroupAssembly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := mustDSN(t)
	rdb := openValkey(t)
	admin := openAdminSQL(t, cfg)
	dbName := freshDatabase(t, admin)
	setupGlobals(t, dbName, rdb)

	// ---- Phase 1: real startup initialization (first-admin + migrations) ----
	host, port, err := net.SplitHostPort(cfg.addr)
	if err != nil {
		t.Fatalf("split addr %q: %v", cfg.addr, err)
	}
	initConf := request.InitDB{
		AdminPassword: strongPassword,
		DBType:        "mysql",
		Host:          host,
		Port:          port,
		UserName:      cfg.user,
		Password:      cfg.pass,
		DBName:        dbName,
	}
	if err := (&system.InitDBService{}).InitDB(initConf); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	db := global.GVA_DB

	const expectedMigrations = 93
	t.Run("first_admin_and_migrations", func(t *testing.T) {
		// 受控首管：启用超管（authority 888, enable 1）+ 一行系统审计。
		if _, username := superAdminRow(t, db); username == "" {
			t.Fatal("super-admin username empty")
		}
		if n := countRows(t, db, "admin_audit"); n != 1 {
			t.Fatalf("admin_audit rows = %d, want 1", n)
		}
		// 超管通配授权（grantSuperAdminWildcard）：casbin_rule 持有 888,"*","*"。
		var wildcard int64
		if err := db.Raw(`SELECT COUNT(*) FROM casbin_rule WHERE ptype = 'p' AND v0 = ? AND v1 = '*' AND v2 = '*'`,
			strconv.FormatUint(uint64(bootstrap.SuperAdminAuthorityID), 10)).Scan(&wildcard).Error; err != nil {
			t.Fatalf("count wildcard: %v", err)
		}
		if wildcard != 1 {
			t.Fatalf("super-admin wildcard rows = %d, want 1", wildcard)
		}
		// 版本化迁移：open_app + admin_audit + username UK + schedule +
		// buffer_flush_log + sign_log/sign_milestone/sign_milestone_log 共 8 版。
		if n := countRows(t, db, "schema_migrations"); n != expectedMigrations {
			t.Fatalf("schema_migrations rows = %d, want %d", n, expectedMigrations)
		}
		if !db.Migrator().HasTable("buffer_flush_log") {
			t.Fatal("buffer_flush_log not created by migrations")
		}
		if !db.Migrator().HasTable("sign_log") || !db.Migrator().HasTable("sign_milestone") || !db.Migrator().HasTable("sign_milestone_log") {
			t.Fatal("sign_log / sign_milestone / sign_milestone_log not created by migrations")
		}
		// schedule 表 + 锁行播种 + 索引。
		if !db.Migrator().HasTable("schedule_lock") || !db.Migrator().HasTable("schedule_run") {
			t.Fatal("schedule_lock / schedule_run not created by migrations")
		}
		if n := countRows(t, db, "schedule_lock"); int(n) != len(schedule.DefaultRegistry().Keys()) {
			t.Fatalf("schedule_lock rows = %d, want %d (one per registry key)", n, len(schedule.DefaultRegistry().Keys()))
		}
		if !hasIndex(t, db, "schedule_run", "idx_key_id") {
			t.Fatal("schedule_run missing idx_key_id")
		}
		if !hasIndex(t, db, "sys_users", "uk_sys_users_username") {
			t.Fatal("sys_users missing uk_sys_users_username")
		}
	})

	// ---- Phase 2: startup migration path (DisableAutoMigrate, idempotent) ----
	t.Run("startup_migration_idempotent", func(t *testing.T) {
		oldDisable := global.GVA_CONFIG.System.DisableAutoMigrate
		global.GVA_CONFIG.System.DisableAutoMigrate = true
		t.Cleanup(func() { global.GVA_CONFIG.System.DisableAutoMigrate = oldDisable })
		initialize.RegisterTables()
		if n := countRows(t, db, "schema_migrations"); n != expectedMigrations {
			t.Fatalf("schema_migrations after restart path = %d, want still %d", n, expectedMigrations)
		}
		if n := countRows(t, db, "schedule_lock"); int(n) != len(schedule.DefaultRegistry().Keys()) {
			t.Fatalf("schedule_lock after restart path = %d, want still %d", n, len(schedule.DefaultRegistry().Keys()))
		}
	})

	// ---- Phase 3: real router assembly ----
	engine := initialize.Routers()
	t.Run("MemberPageActions", func(test *testing.T) {
		call := func(method, path, body, token string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)
			return recorder
		}
		const input = `{"name":"fixtureuser","password":"SampleTest8274"}`
		var token string
		for _, action := range []string{"register", "login"} {
			recorder := call("POST", "/api/auth/"+action, input, "")
			var response struct {
				Data  struct{ Token string }
				Error string
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || recorder.Code != 200 || len(response.Data.Token) != 64 {
				test.Fatalf("%s: status=%d error=%s", action, recorder.Code, response.Error)
			}
			token = response.Data.Token
			found := false
			for _, cookie := range recorder.Result().Cookies() {
				if cookie.Name == "cmsai_user_token" && cookie.HttpOnly && cookie.Value == token {
					found = true
				}
			}
			if !found {
				test.Fatal("missing page cookie")
			}
		}
		if recorder := call("GET", "/api/auth/me", "", token); recorder.Code != 200 || !strings.Contains(recorder.Body.String(), "fixtureuser") {
			test.Fatalf("profile: %d", recorder.Code)
		}
		if recorder := call("POST", "/api/auth/logout", "{}", token); recorder.Code != 200 {
			test.Fatalf("logout: %d", recorder.Code)
		}
		if recorder := call("GET", "/api/auth/me", "", token); recorder.Code != 401 {
			test.Fatalf("expired member: %d", recorder.Code)
		}
	})
	adminID, username := superAdminRow(t, db)
	tok := issueToken(t, adminID, superAuthorityID, username)
	ctx := context.Background()

	t.Run("management_routes_mounted", func(t *testing.T) {
		for _, p := range []string{"/admin/admins", "/admin/schedules", "/admin/open-apps"} {
			if w := do(engine, http.MethodGet, p, tok); w.Code != http.StatusOK {
				t.Fatalf("GET %s (super-admin): status = %d, want 200 (body %s)", p, w.Code, w.Body.String())
			}
		}
	})

	t.Run("unauthenticated_rejected", func(t *testing.T) {
		for _, p := range []string{"/admin/admins", "/admin/schedules", "/admin/open-apps"} {
			if w := do(engine, http.MethodGet, p, ""); w.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s (no token): status = %d, want 401", p, w.Code)
			}
		}
	})

	t.Run("internal_pages_not_on_public_engine", func(t *testing.T) {
		for _, p := range []string{resolve.InternalResolvePath, "/internal/v1/pages/cache"} {
			if w := do(engine, http.MethodPost, p, ""); w.Code != http.StatusNotFound {
				t.Fatalf("POST %s: status = %d, want 404 (内部页面必须只走独立监听器)", p, w.Code)
			}
		}
	})

	// ---- Phase 4: trigger → enqueue → production Worker consume (closed loop) ----
	queueKey := "{queues:" + schedule.ScheduleRunQueueName + "}"

	t.Run("schedule_trigger_production_worker_closed_loop", func(t *testing.T) {
		// First trigger: 201 and exactly one observable RPUSH.
		if w := do(engine, http.MethodPost, "/admin/schedules/buffer_flush/run", tok); w.Code != http.StatusCreated {
			t.Fatalf("POST /admin/schedules/buffer_flush/run: status = %d, want 201 (body %s)", w.Code, w.Body.String())
		}
		items, err := rdb.LRange(ctx, queueKey, 0, -1).Result()
		if err != nil {
			t.Fatalf("LRANGE %s: %v", queueKey, err)
		}
		if len(items) != 1 {
			t.Fatalf("queue length = %d, want 1 (real enqueuer, not a no-op)", len(items))
		}
		var payload struct {
			RunID int64  `json:"run_id"`
			Key   string `json:"key"`
		}
		if err := json.Unmarshal([]byte(items[0]), &payload); err != nil {
			t.Fatalf("decode payload %q: %v", items[0], err)
		}
		if payload.Key != "buffer_flush" || payload.RunID == 0 {
			t.Fatalf("payload = %+v, want key=buffer_flush and a non-zero run_id", payload)
		}

		// Repeat trigger while still running: 422 and no second enqueue.
		if w := do(engine, http.MethodPost, "/admin/schedules/buffer_flush/run", tok); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("repeat POST: status = %d, want 422 (body %s)", w.Code, w.Body.String())
		}
		items2, _ := rdb.LRange(ctx, queueKey, 0, -1).Result()
		if len(items2) != 1 {
			t.Fatalf("queue length after repeat = %d, want 1 (no duplicate enqueue)", len(items2))
		}

		// Real PRODUCTION consumer (initialize.NewScheduleWorker — the same
		// assembly core.RunServer starts) consumes the queue. buffer:flush-all
		// now dispatches to the real BufferFlushService.FlushAll (no buffered
		// increments → no-op success), so the run reaches SUCCESS and the lock
		// resets — never stuck running. This proves the consumer is actually
		// wired, not a test-only synthetic runner.
		worker := initialize.NewScheduleWorker(db, rdb)
		processed, err := worker.RunOnce(ctx)
		if err != nil {
			t.Fatalf("production Worker.RunOnce: %v", err)
		}
		if !processed {
			t.Fatal("production Worker.RunOnce processed = false, want true")
		}

		run, err := schedule.NewGormStore(db).GetRun(ctx, payload.RunID)
		if err != nil {
			t.Fatalf("GetRun(%d): %v", payload.RunID, err)
		}
		if run.Status != schedule.RunStatusSuccess {
			t.Fatalf("run status = %q, want success (buffer:flush-all dispatched to real FlushAll)", run.Status)
		}

		// Lock reset to idle: a fresh trigger is again possible.
		if w := do(engine, http.MethodPost, "/admin/schedules/buffer_flush/run", tok); w.Code != http.StatusCreated {
			t.Fatalf("POST after worker completes: status = %d, want 201 (lock must be idle)", w.Code)
		}
		// Drain the second run's queued job.
		if _, err := worker.RunOnce(ctx); err != nil {
			t.Fatalf("second Worker.RunOnce: %v", err)
		}
		left, _ := rdb.LLen(ctx, queueKey).Result()
		if left != 0 {
			t.Fatalf("queue length after drains = %d, want 0", left)
		}
	})

	t.Run("buffer_flush_production_end_to_end", func(t *testing.T) {
		// 真实生产装配闭环：合成业务库 + 实际 Valkey 缓冲 → CounterBuffer.Incr
		// → HTTP 手动触发 → StartScheduleWorker（生产消费者）消费 → 真实
		// BufferFlushService.FlushAll 刷写业务表，且仅一次；run 置 success、锁释放。
		for _, stmt := range []string{
			`CREATE TABLE IF NOT EXISTS vod (id INT UNSIGNED NOT NULL AUTO_INCREMENT, name VARCHAR(255) NOT NULL DEFAULT '', hits INT UNSIGNED NOT NULL DEFAULT 0, hits_day INT UNSIGNED NOT NULL DEFAULT 0, hits_week INT UNSIGNED NOT NULL DEFAULT 0, hits_month INT UNSIGNED NOT NULL DEFAULT 0, hits_at DATETIME NULL DEFAULT NULL, PRIMARY KEY (id)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
			`CREATE TABLE IF NOT EXISTS live (id INT UNSIGNED NOT NULL AUTO_INCREMENT, name VARCHAR(255) NOT NULL DEFAULT '', hits INT UNSIGNED NOT NULL DEFAULT 0, hits_day INT UNSIGNED NOT NULL DEFAULT 0, hits_week INT UNSIGNED NOT NULL DEFAULT 0, hits_month INT UNSIGNED NOT NULL DEFAULT 0, hits_at DATETIME NULL DEFAULT NULL, PRIMARY KEY (id)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("create counter table: %v", err)
			}
		}
		for _, stmt := range []string{
			`INSERT INTO vod (id, name, hits, hits_day, hits_week, hits_month, hits_at) VALUES (1, 's', 100, 10, 20, 30, NOW())`,
			`INSERT INTO vod (id, name, hits, hits_day, hits_week, hits_month, hits_at) VALUES (2, 's', 0, 0, 0, 0, NULL)`,
			`INSERT INTO live (id, name, hits, hits_day, hits_week, hits_month, hits_at) VALUES (1, 's', 5, 1, 2, 3, '2026-01-01 00:00:00')`,
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("seed counter row: %v", err)
			}
		}

		// 真实写侧：CounterBuffer.Incr 落到真实 Valkey 计数哈希（业务增量）。
		cb := buffer.NewCounterBuffer(bufferflush.DefaultRegistry(), rdb, "")
		for _, inc := range [][4]string{
			{"vod_hits", "1", "hits", "7"},
			{"vod_hits_total", "2", "hits", "5"},
			{"live_hits", "1", "hits", "4"},
		} {
			n, err := strconv.ParseUint(inc[3], 10, 32)
			if err != nil {
				t.Fatalf("parse increment: %v", err)
			}
			if err := cb.Incr(ctx, inc[0], inc[1], inc[2], uint32(n)); err != nil {
				t.Fatalf("CounterBuffer.Incr(%s,%s,%s): %v", inc[0], inc[1], inc[2], err)
			}
		}

		// 真实生产消费者（StartScheduleWorker：core.RunServer 启动同一路径，用
		// global.GVA_DB / global.GVA_REDIS 装配）。不手工替换 Runner。stop 在本子测试
		// 结束前取消并等待消费循环退出，避免残留 goroutine 在全局依赖被清理后
		// 空转/panic（check-command-2 P1#3 修复）。
		stop := initialize.StartScheduleWorker()
		t.Cleanup(stop)

		triggerAndAwait := func() {
			t.Helper()
			w := do(engine, http.MethodPost, "/admin/schedules/buffer_flush/run", tok)
			if w.Code != http.StatusCreated {
				t.Fatalf("POST buffer_flush/run: status = %d, want 201 (body %s)", w.Code, w.Body.String())
			}
			var body struct {
				Data struct {
					ID int64 `json:"id"`
				} `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Data.ID == 0 {
				t.Fatalf("trigger response run id: body=%s err=%v", w.Body.String(), err)
			}
			gs := schedule.NewGormStore(db)
			deadline := time.Now().Add(10 * time.Second)
			for {
				run, err := gs.GetRun(ctx, body.Data.ID)
				if err != nil {
					t.Fatalf("GetRun(%d): %v", body.Data.ID, err)
				}
				if run.Status != schedule.RunStatusRunning {
					if run.Status != schedule.RunStatusSuccess {
						t.Fatalf("run %d status = %q, want success (output %v)", body.Data.ID, run.Status, run.Output)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("run %d stuck running (worker did not consume)", body.Data.ID)
				}
				time.Sleep(50 * time.Millisecond)
			}
		}

		readCounters := func(table string, id int) (h, d, w, m uint32) {
			t.Helper()
			var row struct {
				Hits      uint32 `gorm:"column:hits"`
				HitsDay   uint32 `gorm:"column:hits_day"`
				HitsWeek  uint32 `gorm:"column:hits_week"`
				HitsMonth uint32 `gorm:"column:hits_month"`
			}
			if err := db.Raw("SELECT hits, hits_day, hits_week, hits_month FROM "+table+" WHERE id = ?", id).Scan(&row).Error; err != nil {
				t.Fatalf("read %s %d: %v", table, id, err)
			}
			return row.Hits, row.HitsDay, row.HitsWeek, row.HitsMonth
		}

		triggerAndAwait()

		// vod 1: vod_hits 滚动口径，同日 → 四列 +7。
		if h, d, w, m := readCounters("vod", 1); h != 107 || d != 17 || w != 27 || m != 37 {
			t.Fatalf("vod 1 = hits=%d day=%d week=%d month=%d, want 107/17/27/37", h, d, w, m)
		}
		// vod 2: vod_hits_total 只加 hits 一列。
		if h, d, w, m := readCounters("vod", 2); h != 5 || d != 0 || w != 0 || m != 0 {
			t.Fatalf("vod 2 = hits=%d day=%d week=%d month=%d, want 5/0/0/0", h, d, w, m)
		}
		// vod 2 的 hits_at 必须仍是 NULL（totalOnly 只碰 hits 一列，check-command-2 P1#2）。
		var vod2HitsAt sql.NullString
		if err := db.Raw(`SELECT hits_at FROM vod WHERE id = 2`).Scan(&vod2HitsAt).Error; err != nil {
			t.Fatalf("read vod 2 hits_at: %v", err)
		}
		if vod2HitsAt.Valid {
			t.Fatalf("vod 2 hits_at = %q, want NULL (vod_hits_total must not rewrite hits_at)", vod2HitsAt.String)
		}
		// live 1: live_hits 非滚动 → 四列无条件 +4。
		if h, d, w, m := readCounters("live", 1); h != 9 || d != 5 || w != 6 || m != 7 {
			t.Fatalf("live 1 = hits=%d day=%d week=%d month=%d, want 9/5/6/7", h, d, w, m)
		}

		// 锁已释放：再次触发返回 201 且第二轮空刷不重复计数。
		triggerAndAwait()
		if h, d, w, m := readCounters("vod", 1); h != 107 || d != 17 || w != 27 || m != 37 {
			t.Fatalf("vod 1 after second flush = hits=%d day=%d week=%d month=%d, want unchanged 107/17/27/37 (no double count)", h, d, w, m)
		}
		if h, _, _, _ := readCounters("vod", 2); h != 5 {
			t.Fatalf("vod 2 after second flush = %d, want unchanged 5", h)
		}
		if h, _, _, _ := readCounters("live", 1); h != 9 {
			t.Fatalf("live 1 after second flush = %d, want unchanged 9", h)
		}
	})

	t.Run("schedule_runs_and_enabled_routes", func(t *testing.T) {
		// GET /admin/schedules/:key/runs returns the manual-run history (P2.3).
		if w := do(engine, http.MethodGet, "/admin/schedules/buffer_flush/runs", tok); w.Code != http.StatusOK {
			t.Fatalf("GET runs: status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		// PUT /admin/schedules/:key/enabled on a toggleable task succeeds.
		putReq := httptest.NewRequest(http.MethodPut, "/admin/schedules/update_check/enabled",
			strings.NewReader(`{"enabled": false}`))
		putReq.Header.Set("x-token", tok)
		putReq.Header.Set("Content-Type", "application/json")
		putW := httptest.NewRecorder()
		engine.ServeHTTP(putW, putReq)
		if putW.Code != http.StatusOK {
			t.Fatalf("PUT update_check/enabled: status = %d, want 200 (body %s)", putW.Code, putW.Body.String())
		}
		// PUT on a non-toggleable task is rejected 422 schedule_not_toggleable.
		putReq2 := httptest.NewRequest(http.MethodPut, "/admin/schedules/buffer_flush/enabled",
			strings.NewReader(`{"enabled": false}`))
		putReq2.Header.Set("x-token", tok)
		putReq2.Header.Set("Content-Type", "application/json")
		putW2 := httptest.NewRecorder()
		engine.ServeHTTP(putW2, putReq2)
		if putW2.Code != http.StatusUnprocessableEntity {
			t.Fatalf("PUT buffer_flush/enabled: status = %d, want 422 (body %s)", putW2.Code, putW2.Body.String())
		}
		// Re-enable update_check so the registry's toggleable state is restored.
		putReq3 := httptest.NewRequest(http.MethodPut, "/admin/schedules/update_check/enabled",
			strings.NewReader(`{"enabled": true}`))
		putReq3.Header.Set("x-token", tok)
		putReq3.Header.Set("Content-Type", "application/json")
		putW3 := httptest.NewRecorder()
		engine.ServeHTTP(putW3, putReq3)
		if putW3.Code != http.StatusOK {
			t.Fatalf("PUT update_check/enabled (re-enable): status = %d, want 200 (body %s)", putW3.Code, putW3.Body.String())
		}
	})
}
