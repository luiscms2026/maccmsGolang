package initialize

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/songzhibin97/gkit/cache/local_cache"
	"go.uber.org/zap"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 合成角色 id（仅测试，不涉及真实凭据/数据）。
const (
	bizSuperAuthorityID  = uint(888)  // D01 超管（casbin_rule "888","*","*"）
	bizNoAccessAuthority = uint(9524) // 无任何策略
)

// bizSchemaDDL 是合成 SQLite schema：D01 身份表（sys_users/casbin_rule）、D16
// 调度表（schedule_lock/schedule_run）、D17 open_app 表。open_app 由版本化迁移
// 显式建表（非 AutoMigrate），测试按同构 DDL 重建，仅合成数据。
var bizSchemaDDL = []string{
	`CREATE TABLE sys_users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME,
		username TEXT,
		password TEXT,
		enable INTEGER NOT NULL DEFAULT 1,
		authority_id INTEGER NOT NULL DEFAULT 888
	)`,
	`CREATE TABLE casbin_rule (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		ptype TEXT,
		v0 TEXT,
		v1 TEXT,
		v2 TEXT,
		v3 TEXT,
		v4 TEXT,
		v5 TEXT
	)`,
	`CREATE TABLE schedule_lock (
		schedule_key TEXT PRIMARY KEY,
		status TEXT NOT NULL DEFAULT 'idle',
		current_run_id INTEGER,
		enabled INTEGER NOT NULL DEFAULT 1,
		updated_at TEXT
	)`,
	`CREATE TABLE schedule_run (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		schedule_key TEXT NOT NULL,
		trigger_type TEXT NOT NULL,
		status TEXT NOT NULL,
		admin_id INTEGER,
		started_at TEXT NOT NULL,
		finished_at TEXT,
		output TEXT
	)`,
	`CREATE TABLE open_app (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		app_key TEXT NOT NULL UNIQUE,
		app_secret TEXT NOT NULL,
		status INTEGER NOT NULL DEFAULT 1,
		scope TEXT NOT NULL DEFAULT '[]',
		daily_quota INTEGER NOT NULL DEFAULT 10000,
		remark TEXT NOT NULL DEFAULT '',
		last_called_at TEXT,
		created_at TEXT,
		updated_at TEXT
	)`,
}

// openBizTestDB 打开合成 SQLite 并建表。
func openBizTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "biz-router.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range bizSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func bizSeedUser(t *testing.T, db *gorm.DB, username string, enable int, authorityID uint) uint {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable, authority_id)
		 VALUES (?, ?, NULL, ?, ?, ?, ?)`,
		now, now, username, "x", enable, authorityID,
	).Error; err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
	var id uint
	if err := db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

func bizSeedRules(t *testing.T, db *gorm.DB, rules [][]string) {
	t.Helper()
	for _, r := range rules {
		if err := db.Exec(`INSERT INTO casbin_rule (ptype, v0, v1, v2) VALUES ('p', ?, ?, ?)`, r[0], r[1], r[2]).Error; err != nil {
			t.Fatalf("seed rule %v: %v", r, err)
		}
	}
}

func bizSeedSuperRole(t *testing.T, db *gorm.DB) {
	t.Helper()
	// 镜像受控首管初始化的超管通配授权（source/system/user.go 的
	// grantSuperAdminWildcard）：超管角色 888 在 casbin_rule 持有 "*","*"，
	// D01 点级权限链（permissions.Set.IsWildcard）据此识别超管。GVA stock
	// casbin seed 只给 888 显式 GVA 策略（不含通配，也不含 /admin/* 策略），
	// 因此真实启动必须由受控首管路径补授这条通配。
	bizSeedRules(t, db, permissions.NewSet(permissions.Wildcard).
		ToCasbinRules(strconv.FormatUint(uint64(bizSuperAuthorityID), 10)))
}

// setupBizGlobals 配置 middleware.JWTAuth 与 JWT 助手读取的全局状态，并注入
// 合成 OPENAPP_AES_KEY（32 字节 hex = 64 字符，仅测试，不提交、不回显）。
func setupBizGlobals(t *testing.T, db *gorm.DB) {
	t.Helper()
	oldDB := global.GVA_DB
	oldCfg := global.GVA_CONFIG
	oldCache := global.BlackCache
	oldLog := global.GVA_LOG
	t.Cleanup(func() {
		global.GVA_DB = oldDB
		global.GVA_CONFIG = oldCfg
		global.BlackCache = oldCache
		global.GVA_LOG = oldLog
	})
	global.GVA_DB = db
	global.GVA_CONFIG.JWT.SigningKey = "closeout-h04-test-signing-key"
	global.GVA_CONFIG.JWT.ExpiresTime = "168h"
	global.GVA_CONFIG.JWT.BufferTime = "24h"
	global.GVA_CONFIG.JWT.Issuer = "closeout-h04-test"
	global.BlackCache = local_cache.NewCache(local_cache.SetDefaultExpire(24 * time.Hour))
	global.GVA_LOG = zap.NewNop()
	t.Setenv(OpenAppAESKeyEnv, "2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a")
}

func bizIssueToken(t *testing.T, id uint, authorityID uint, username string) string {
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

// bizDo 驱动一个请求穿过装配后的路由，可选 x-token。
func bizDo(r *gin.Engine, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("x-token", token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// newBizAssembly 按 router.go 的实际装配路径构建：JWTAuth+CasbinHandler 保护的
// 私有组（GVA stock/自动代码生成路由用）+ initBizRouter（内部派生 JWTAuth-only
// 业务组，真实管理员/受保护 schedule/openapp 适配器走点级权限链，不经
// CasbinHandler）。这与生产 router.go:68-108 的结构一致。
func newBizAssembly(t *testing.T, db *gorm.DB) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	privateGroup := r.Group("/")
	privateGroup.Use(middleware.JWTAuth()).Use(middleware.CasbinHandler())
	initBizRouter(privateGroup, r.Group("/"), r)
	return r
}

func batchTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	if os.Getenv("ADMIN01_TEST_STACK") != "loopback" {
		db := openBizTestDB(t)
		if err := db.Exec("CREATE TABLE actor (id INTEGER PRIMARY KEY, type_id INTEGER, status INTEGER)").Error; err != nil {
			t.Fatal(err)
		}
		return db
	}
	db, err := gorm.Open(mysql.Open("root@tcp(127.0.0.1:3306)/admin01_synthetic?parseTime=true"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	syntax := strings.NewReplacer("AUTOINCREMENT", "AUTO_INCREMENT", "username TEXT", "username VARCHAR(191)")
	for _, ddl := range bizSchemaDDL[:2] {
		if err := db.Exec(syntax.Replace(ddl)).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runSchemaMigrations(db, businessMigrations()); err != nil {
		t.Fatal(err)
	}
	previous := global.GVA_REDIS
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	global.GVA_REDIS = client
	t.Cleanup(func() { global.GVA_REDIS = previous; client.Close() })
	return db
}

func TestActorBatchPermission(t *testing.T) {
	db := batchTestDB(t)
	setupBizGlobals(t, db)
	id := bizSeedUser(t, db, "editor", 1, bizNoAccessAuthority)
	router := newBizAssembly(t, db)
	const path = "/admin/actors/batch"
	token := bizIssueToken(t, id, bizNoAccessAuthority, "editor")
	if bizDo(router, http.MethodPost, path, "").Code != 401 || bizDo(router, http.MethodPost, path, token).Code != 403 {
		t.Fatal("unauthenticated or unprivileged batch reached input validation")
	}
	catalog, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	grant, err := catalog.Resolve([]string{"actor.update"})
	if err != nil || grant.Allows(permissions.ContentBatchAction("roles")) {
		t.Fatalf("actor.update must only grant actor actions: %v", err)
	}
	bizSeedRules(t, db, grant.ToCasbinRules(strconv.Itoa(int(bizNoAccessAuthority))))
	if got := bizDo(router, http.MethodPost, path, token).Code; got != 422 {
		t.Fatalf("actor.update empty batch status = %d, want 422", got)
	}
	if err := db.Exec("INSERT INTO actor (id,type_id,status) VALUES (1,1,0)").Error; err != nil {
		t.Fatal(err)
	}
	submit := func(method, url, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, url, strings.NewReader(body))
		request.Header.Set("x-token", token)
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}
	body := `{"ids":[1],"set":{"status":1}}`
	if db.Dialector.Name() == "mysql" {
		if err := db.Exec("INSERT INTO type (id,mid,pid) VALUES (1,8,0),(2,8,1)").Error; err != nil {
			t.Fatal(err)
		}
		updated := submit(http.MethodPut, "/admin/actors/1", `{"name":"张三","i18n":{"en":{"name":"Demo","content":"<b>ok</b><script>bad</script>"}}}`)
		var row struct{ En, Content string }
		err := db.Raw("SELECT a.en, i.content FROM actor a JOIN actor_i18n i ON a.id=i.actor_id WHERE a.id=1 AND i.lang='en'").Scan(&row).Error
		if updated.Code != 200 || err != nil || row.En != "zhangsan" || row.Content != "<b>ok</b>" {
			t.Fatalf("actor edit: HTTP %d row=%+v error=%v", updated.Code, row, err)
		}
		body = `{"ids":[1],"set":{"status":1,"type_id":2}}`
	}
	recorder := submit(http.MethodPost, path, body)
	var status int
	if err := db.Table("actor").Select("status").Where("id = 1").Scan(&status).Error; err != nil || status != 1 || recorder.Code != 200 {
		t.Fatalf("batch write failed: status=%d HTTP=%d error=%v", status, recorder.Code, err)
	}
	if db.Dialector.Name() == "mysql" {
		var parent int
		if err := db.Table("actor").Select("type_id_1").Where("id = 1 AND type_id = 2").Scan(&parent).Error; err != nil || parent != 1 {
			t.Fatalf("batch parent: %d error=%v", parent, err)
		}
		version, err := global.GVA_REDIS.Get(t.Context(), "cachever:page").Int()
		if err != nil || version != 3 {
			t.Fatalf("batch version = %d: %v", version, err)
		}
	}
	if err := db.Exec("DELETE FROM casbin_rule WHERE v1 = ?", path).Error; err != nil || bizDo(router, http.MethodPost, path, token).Code != 403 {
		t.Fatalf("revoked batch must fail before parsing: %v", err)
	}
	t.Run("ContentAdminRoutes", func(t *testing.T) { checkContentAdminRoutes(t, db) })
}

// TestInitBizRouterAssembly 是 H04 装配路径的集成测试：验证 initBizRouter 真实
// 挂载管理员/schedule/openapp 三个管理面、权限链（401 未登录 / 403 越权 /
// 200 超管）、内部页面端点绝不在公共引擎上注册。
func TestInitBizRouterAssembly(t *testing.T) {
	db := openBizTestDB(t)
	setupBizGlobals(t, db)
	bizSeedUser(t, db, "super", 1, bizSuperAuthorityID)
	bizSeedUser(t, db, "nobody", 1, bizNoAccessAuthority)
	bizSeedSuperRole(t, db)

	r := newBizAssembly(t, db)

	t.Run("internal_page_paths_not_registered", func(t *testing.T) {
		for _, p := range []string{resolve.InternalResolvePath, "/internal/v1/pages/cache"} {
			w := bizDo(r, http.MethodPost, p, "")
			if w.Code != http.StatusNotFound {
				t.Fatalf("POST %s: status = %d, want 404 (内部页面必须只走独立监听器)", p, w.Code)
			}
		}
	})

	t.Run("unauthenticated_rejected", func(t *testing.T) {
		for _, p := range []string{"/admin/admins", "/admin/schedules", "/admin/open-apps"} {
			w := bizDo(r, http.MethodGet, p, "")
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s (no token): status = %d, want 401", p, w.Code)
			}
		}
	})

	t.Run("no_access_role_forbidden", func(t *testing.T) {
		tok := bizIssueToken(t, 2, bizNoAccessAuthority, "nobody")
		for _, p := range []string{"/admin/admins", "/admin/schedules", "/admin/open-apps"} {
			w := bizDo(r, http.MethodGet, p, tok)
			if w.Code != http.StatusForbidden {
				t.Fatalf("GET %s (no-access role): status = %d, want 403", p, w.Code)
			}
		}
	})

	t.Run("super_admin_allowed", func(t *testing.T) {
		tok := bizIssueToken(t, 1, bizSuperAuthorityID, "super")
		for _, p := range []string{"/admin/admins", "/admin/schedules", "/admin/open-apps"} {
			w := bizDo(r, http.MethodGet, p, tok)
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s (super-admin): status = %d, want 200 (body %s)", p, w.Code, w.Body.String())
			}
		}
	})
}

// TestInitBizRouterSuperAdminRequiresWildcard 锁定真实启动的闭环依赖：GVA stock
// casbin seed 只给超管角色 888 显式 GVA 策略（不含通配，也不含 /admin/* 策略），
// 若受控首管路径没有补授 "*","*" 通配，超管的权限集合将不含任何业务 action，
// 三组管理口必须被点级权限链 403 拒绝（fail-closed，而不是静默放行）。
func TestInitBizRouterSuperAdminRequiresWildcard(t *testing.T) {
	db := openBizTestDB(t)
	setupBizGlobals(t, db)
	bizSeedUser(t, db, "super", 1, bizSuperAuthorityID)
	// 只给 stock GVA 显式策略（镜像 source/system/casbin.go 的 888 显式策略），
	// 不授通配，也不授 /admin/* 业务策略。
	bizSeedRules(t, db, [][]string{
		{strconv.FormatUint(uint64(bizSuperAuthorityID), 10), "/user/getUserInfo", "GET"},
		{strconv.FormatUint(uint64(bizSuperAuthorityID), 10), "/api/createApi", "POST"},
	})

	r := newBizAssembly(t, db)
	tok := bizIssueToken(t, 1, bizSuperAuthorityID, "super")
	for _, p := range []string{"/admin/admins", "/admin/schedules", "/admin/open-apps"} {
		w := bizDo(r, http.MethodGet, p, tok)
		if w.Code != http.StatusForbidden {
			t.Fatalf("GET %s (super-admin without wildcard): status = %d, want 403 (点级权限链 fail-closed)", p, w.Code)
		}
	}
}

// TestInitBizRouterMissingDBFailsClosed 验证数据库未就绪时 initBizRouter 不挂载
// 管理面（fail-closed），且 open-app 缺 AES 密钥时不挂载 open-app 但保留其余。
func TestInitBizRouterMissingDBFailsClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("nil_db_mounts_nothing", func(t *testing.T) {
		oldDB := global.GVA_DB
		oldLog := global.GVA_LOG
		t.Cleanup(func() { global.GVA_DB = oldDB; global.GVA_LOG = oldLog })
		global.GVA_DB = nil
		global.GVA_LOG = zap.NewNop()

		r := gin.New()
		privateGroup := r.Group("/")
		initBizRouter(privateGroup, r.Group("/"), r)
		// 无 DB：不 panic，且管理面不挂载（404）。
		for _, p := range []string{"/admin/admins", "/admin/schedules", "/admin/open-apps"} {
			w := bizDo(r, http.MethodGet, p, "")
			if w.Code != http.StatusNotFound {
				t.Fatalf("GET %s (nil db): status = %d, want 404 (未挂载)", p, w.Code)
			}
		}
	})

	t.Run("missing_aes_key_skips_openapp_only", func(t *testing.T) {
		db := openBizTestDB(t)
		setupBizGlobals(t, db)
		bizSeedUser(t, db, "super", 1, bizSuperAuthorityID)
		bizSeedSuperRole(t, db)
		// 显式清空 AES 密钥（空串 = 未配置）。
		t.Setenv(OpenAppAESKeyEnv, "")

		r := newBizAssembly(t, db)
		tok := bizIssueToken(t, 1, bizSuperAuthorityID, "super")

		// admin 与 schedule 仍真实挂载。
		if w := bizDo(r, http.MethodGet, "/admin/admins", tok); w.Code != http.StatusOK {
			t.Fatalf("GET /admin/admins (no AES key): status = %d, want 200", w.Code)
		}
		// open-app 缺密钥 fail-closed 未挂载。
		if w := bizDo(r, http.MethodGet, "/admin/open-apps", tok); w.Code != http.StatusNotFound {
			t.Fatalf("GET /admin/open-apps (no AES key): status = %d, want 404 (未挂载)", w.Code)
		}
	})
}
