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
//	       Valkey {queues:schedule.run} list (no nil / no-op enqueuer), and a
//	       repeat trigger is refused 422 without a second enqueue.
//
// It is gated on H04_TEST_MYSQL_DSN / H04_TEST_VALKEY_ADDR exactly like the
// other integration slices (integration/bootstrap, service/ssr/pagewire): unset
// → skip (the unit run has no external service); set but unreachable → fail
// (never silently pass).
package h04

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/initialize"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/songzhibin97/gkit/cache/local_cache"
	"go.uber.org/zap"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	superAuthorityID = uint(888) // D01 super-admin (casbin_rule "888","*","*")
	testAESKeyHex    = "2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a"
)

// schemaDDL is the minimal synthetic schema for the cross-group router assembly
// on MySQL: D01 identity (sys_users/casbin_rule), D16 schedule (schedule_lock/
// schedule_run) and D17 open_app. It mirrors the real v11 column shapes the
// three adapters read/write; the tables themselves are created here only so the
// router assembly has real rows to hit. open_app uses the same DDL as
// service/schema/openapp (PK id, UK idx_app_key, status index).
var schemaDDL = []string{
	`CREATE TABLE sys_users (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		created_at DATETIME NULL,
		updated_at DATETIME NULL,
		deleted_at DATETIME NULL,
		username VARCHAR(60) NOT NULL DEFAULT '',
		password VARCHAR(255) NOT NULL DEFAULT '',
		enable TINYINT NOT NULL DEFAULT 1,
		authority_id INT NOT NULL DEFAULT 888,
		PRIMARY KEY (id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE casbin_rule (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		ptype VARCHAR(100) NOT NULL DEFAULT '',
		v0 VARCHAR(100) NOT NULL DEFAULT '',
		v1 VARCHAR(100) NOT NULL DEFAULT '',
		v2 VARCHAR(100) NOT NULL DEFAULT '',
		v3 VARCHAR(100) NOT NULL DEFAULT '',
		v4 VARCHAR(100) NOT NULL DEFAULT '',
		v5 VARCHAR(100) NOT NULL DEFAULT '',
		PRIMARY KEY (id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE schedule_lock (
		schedule_key VARCHAR(100) NOT NULL,
		status VARCHAR(20) NOT NULL DEFAULT 'idle',
		current_run_id BIGINT NULL,
		enabled TINYINT NOT NULL DEFAULT 1,
		updated_at DATETIME NULL,
		PRIMARY KEY (schedule_key)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE schedule_run (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		schedule_key VARCHAR(100) NOT NULL,
		trigger_type VARCHAR(20) NOT NULL,
		status VARCHAR(20) NOT NULL,
		admin_id BIGINT NULL,
		started_at VARCHAR(40) NOT NULL,
		finished_at VARCHAR(40) NULL,
		output TEXT NULL,
		PRIMARY KEY (id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE open_app (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		name VARCHAR(80) NOT NULL,
		app_key VARCHAR(64) NOT NULL,
		app_secret VARCHAR(128) NOT NULL,
		status TINYINT UNSIGNED NOT NULL DEFAULT 1,
		scope TEXT NOT NULL,
		daily_quota INT UNSIGNED NOT NULL DEFAULT 10000,
		remark VARCHAR(255) NOT NULL DEFAULT '',
		last_called_at DATETIME NULL,
		created_at DATETIME NULL,
		updated_at DATETIME NULL,
		PRIMARY KEY (id),
		UNIQUE KEY idx_app_key (app_key),
		KEY idx_status (status)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("H04_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("H04_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(16)
	sqlDB.SetMaxIdleConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping mysql: %v", err)
	}
	return db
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

func resetSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS open_app`,
		`DROP TABLE IF EXISTS schedule_run`,
		`DROP TABLE IF EXISTS schedule_lock`,
		`DROP TABLE IF EXISTS casbin_rule`,
		`DROP TABLE IF EXISTS sys_users`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
}

func seedSuperAdmin(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable, authority_id)
		 VALUES (?, ?, NULL, ?, ?, 1, ?)`,
		now, now, "super", "x", superAuthorityID,
	).Error; err != nil {
		t.Fatalf("seed super admin: %v", err)
	}
	// The super-admin wildcard, mirroring source/system/user.go's
	// grantSuperAdminWildcard: role 888 holds ("*","*") in casbin_rule, so the
	// point-level permission chain (permissions.Set.IsWildcard) recognizes the
	// super-admin. GVA stock casbin seed has no such wildcard, so the real
	// first-admin path must grant it.
	rules := permissions.NewSet(permissions.Wildcard).
		ToCasbinRules(strconv.FormatUint(uint64(superAuthorityID), 10))
	for _, r := range rules {
		if err := db.Exec(`INSERT INTO casbin_rule (ptype, v0, v1, v2) VALUES ('p', ?, ?, ?)`,
			r[0], r[1], r[2]).Error; err != nil {
			t.Fatalf("seed casbin rule %v: %v", r, err)
		}
	}
	// A schedule_lock row for the manual trigger target.
	if err := db.Exec(
		`INSERT INTO schedule_lock (schedule_key, status, enabled) VALUES ('buffer_flush', 'idle', 1)`,
	).Error; err != nil {
		t.Fatalf("seed schedule_lock: %v", err)
	}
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

// setupGlobals points the production globals at the isolated stack and restores
// them afterwards. It mirrors the state core.RunServer establishes before
// initialize.Routers() runs.
func setupGlobals(t *testing.T, db *gorm.DB, rdb redis.UniversalClient) {
	t.Helper()
	oldDB, oldRedis, oldCfg, oldCache, oldLog, oldRoutes :=
		global.GVA_DB, global.GVA_REDIS, global.GVA_CONFIG, global.BlackCache, global.GVA_LOG, global.GVA_ROUTERS
	t.Cleanup(func() {
		global.GVA_DB, global.GVA_REDIS, global.GVA_CONFIG, global.BlackCache, global.GVA_LOG, global.GVA_ROUTERS =
			oldDB, oldRedis, oldCfg, oldCache, oldLog, oldRoutes
	})
	global.GVA_DB = db
	global.GVA_REDIS = rdb
	global.GVA_CONFIG.JWT.SigningKey = "joint-test-h04-signing-key"
	global.GVA_CONFIG.JWT.ExpiresTime = "168h"
	global.GVA_CONFIG.JWT.BufferTime = "24h"
	global.GVA_CONFIG.JWT.Issuer = "joint-test-h04"
	global.GVA_CONFIG.Local.StorePath = "/assets"
	global.BlackCache = local_cache.NewCache(local_cache.SetDefaultExpire(24 * time.Hour))
	global.GVA_LOG = zap.NewNop()
	global.GVA_ROUTERS = nil
	t.Setenv(initialize.OpenAppAESKeyEnv, testAESKeyHex)
}

// TestH04CrossGroupAssembly is the joint acceptance: the real production router
// over a real MySQL + Valkey mounts all three H04 management surfaces, keeps the
// internal page endpoints off the public engine, and wires the schedule trigger
// to a real Valkey enqueuer (observable RPUSH, repeat trigger refused).
func TestH04CrossGroupAssembly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openMySQL(t)
	rdb := openValkey(t)
	ctx := context.Background()
	resetSchema(t, db)
	seedSuperAdmin(t, db)
	setupGlobals(t, db, rdb)

	engine := initialize.Routers()
	tok := issueToken(t, 1, superAuthorityID, "super")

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

	t.Run("schedule_trigger_enqueues_real_job", func(t *testing.T) {
		queueKey := "{queues:" + schedule.ScheduleRunQueueName + "}"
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
			t.Fatalf("repeat POST /admin/schedules/buffer_flush/run: status = %d, want 422 (body %s)", w.Code, w.Body.String())
		}
		items2, err := rdb.LRange(ctx, queueKey, 0, -1).Result()
		if err != nil {
			t.Fatalf("LRANGE %s after repeat: %v", queueKey, err)
		}
		if len(items2) != 1 {
			t.Fatalf("queue length after repeat = %d, want 1 (no duplicate enqueue)", len(items2))
		}
	})
}
