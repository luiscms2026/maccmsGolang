package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	authapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/songzhibin97/gkit/cache/local_cache"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	authsvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/auth"
)

const testSigningKey = "auth-handler-test-signing-key"

// Synthetic role ids and account data. All data is synthetic; no real
// credentials, keys or business data are involved.
const (
	superAuthorityID    = uint(888)  // D01 super-admin (casbin_rule "888","*","*")
	readOnlyAuthorityID = uint(9528) // admin.read only
	noAccessAuthorityID = uint(9524) // no policies at all
)

// envelope is the generic GVA code/data/msg body for error assertions.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// loginBody decodes POST /admin/auth/login success.
type loginBody struct {
	Code int       `json:"code"`
	Data loginData `json:"data"`
	Msg  string    `json:"msg"`
}

type loginData struct {
	Token     string `json:"token"`
	ExpiresIn int    `json:"expires_in"`
}

// meBody decodes GET /admin/auth/me success.
type meBody struct {
	Code int    `json:"code"`
	Data meData `json:"data"`
	Msg  string `json:"msg"`
}

type meData struct {
	ID   uint     `json:"id"`
	Name string   `json:"name"`
	Auth []string `json:"auth"`
	Lang string   `json:"lang"`
}

// fixture wires the real JWTAuth middleware + the real auth services over a
// synthetic SQLite DB, mirroring what the integrator will do (login on the
// public group, logout/me/password on the JWTAuth-protected group).
type fixture struct {
	db       *gorm.DB
	engine   *gin.Engine
	lim      *authsvc.MemoryRateLimiter
	index    *identity.MapIndex
	revCache *identity.BlackCache
	ident    *identity.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	// Global state the JWTAuth middleware reads (signing key + blacklist cache).
	oldCfg := global.GVA_CONFIG
	oldCache := global.BlackCache
	oldLog := global.GVA_LOG
	t.Cleanup(func() {
		global.GVA_CONFIG = oldCfg
		global.BlackCache = oldCache
		global.GVA_LOG = oldLog
	})
	global.GVA_CONFIG.JWT.SigningKey = testSigningKey
	global.BlackCache = local_cache.NewCache(local_cache.SetDefaultExpire(24 * time.Hour))
	global.GVA_LOG = zap.NewNop()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	stmts := []string{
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
		`CREATE TABLE jwt_blacklists (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME,
			jwt TEXT
		)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	lim := authsvc.NewMemoryRateLimiter()
	index := identity.NewMapIndex()
	// The revocation cache wraps global.BlackCache so that logout / password
	// invalidation is observed by the same cache JWTAuth's isBlacklist reads
	// (production wiring: identity.NewBlackCache(global.BlackCache)).
	revCache := identity.NewBlackCache(global.BlackCache)
	ident := identity.New(db, index, revCache)
	issuer := authsvc.NewJWTIssuer(testSigningKey, authsvc.TokenTTL*time.Second)
	loginSvc := authsvc.New(db, lim, issuer, ident)

	cat, err := permissions.DefaultCatalog()
	if err != nil {
		t.Fatalf("default catalog: %v", err)
	}
	setSrc := testSetResolver{db: db}
	api := authapi.NewAuthApi(db, loginSvc, ident, setSrc, cat, revCache, lim)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	// 与 router/cmsadmin 的挂载一致：整合人先建 /admin 组（登录挂公共、其余挂
	// JWTAuth 组），再交给 InitAuthRouter 挂 auth/* 资源路径。
	public := r.Group("/admin")
	protected := r.Group("/admin")
	protected.Use(middleware.JWTAuth())
	authapi.InitAuthRouter(public, protected, api)

	return &fixture{db: db, engine: r, lim: lim, index: index, revCache: revCache, ident: ident}
}

// testSetResolver reads an authority's Casbin permission set from casbin_rule,
// mirroring router/cmsadmin's casbinRuleSource (the production wiring).
type testSetResolver struct{ db *gorm.DB }

func (r testSetResolver) SetOf(ctx context.Context, roleID uint) (*permissions.Set, error) {
	var rows []struct {
		V1 string
		V2 string
	}
	if err := r.db.WithContext(ctx).Table("casbin_rule").
		Select("v1, v2").
		Where("ptype = ? AND v0 = ?", "p", strconv.FormatUint(uint64(roleID), 10)).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	infos := make([]struct {
		Path   string
		Method string
	}, 0, len(rows))
	for _, row := range rows {
		infos = append(infos, struct {
			Path   string
			Method string
		}{Path: row.V1, Method: row.V2})
	}
	set := permissions.NewSet()
	for _, info := range infos {
		set.Add(permissions.Action{Path: info.Path, Method: info.Method})
	}
	return set, nil
}

// seedUser inserts a sys_users row with a bcrypt password and returns its id.
func seedUser(t *testing.T, db *gorm.DB, username, password string, enable int, authorityID uint) uint {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable, authority_id)
		 VALUES (?, ?, NULL, ?, ?, ?, ?)`,
		now, now, username, utils.BcryptHash(password), enable, authorityID,
	).Error; err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
	var id uint
	if err := db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

// seedSuper seeds an enabled super-admin (authority_id=888).
func seedSuper(t *testing.T, db *gorm.DB, username, password string) uint {
	t.Helper()
	return seedUser(t, db, username, password, 1, superAuthorityID)
}

func seedRules(t *testing.T, db *gorm.DB, rules [][]string) {
	t.Helper()
	for _, r := range rules {
		if err := db.Exec(`INSERT INTO casbin_rule (ptype, v0, v1, v2) VALUES ('p', ?, ?, ?)`, r[0], r[1], r[2]).Error; err != nil {
			t.Fatalf("seed rule %v: %v", r, err)
		}
	}
}

// seedSuperRole seeds the super-admin wildcard ("*","*").
func seedSuperRole(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedRules(t, db, [][]string{
		{strconv.FormatUint(uint64(superAuthorityID), 10), "*", "*"},
	})
}

// seedRole seeds a role's Casbin policies from the default catalog points.
func seedRole(t *testing.T, db *gorm.DB, cat *permissions.Catalog, roleID uint, points ...string) {
	t.Helper()
	set, err := cat.Resolve(points)
	if err != nil {
		t.Fatalf("resolve points %v: %v", points, err)
	}
	seedRules(t, db, set.ToCasbinRules(strconv.FormatUint(uint64(roleID), 10)))
}

func do(t *testing.T, r *gin.Engine, method, path, token, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("x-token", token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w, env
}

// login issues a token through POST /admin/auth/login and returns it.
func login(t *testing.T, f *fixture, name, password string) (string, int) {
	t.Helper()
	w, _ := do(t, f.engine, http.MethodPost, "/admin/auth/login", "", mustJSON(loginInputJSON{Name: name, Password: password}))
	if w.Code != http.StatusOK {
		t.Fatalf("login %s: status = %d, want 200 (body %s)", name, w.Code, w.Body.String())
	}
	var lb loginBody
	if err := json.Unmarshal(w.Body.Bytes(), &lb); err != nil {
		t.Fatalf("decode login body: %v", err)
	}
	return lb.Data.Token, lb.Data.ExpiresIn
}

type loginInputJSON struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// TestD01 is the D01 domain entry for the admin-auth HTTP slice: G01 (login
// success/failure/rate-limit), A3 (me whitelist), logout (single-token
// blacklist) and A4 (self password change with rate limit + strength).
func TestD01(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		t.Run("login_success_token_expires_in_7200", testD01LoginSuccess)
		t.Run("login_wrong_password_401", testD01LoginWrongPassword)
		t.Run("login_validation_failed_422", testD01LoginValidationFailed)
		t.Run("login_rate_limit_21st_429_retry_after", testD01LoginRateLimit)
	})
	t.Run("A3", func(t *testing.T) {
		t.Run("me_super_admin_auth_wildcard", testD01MeSuperAdmin)
		t.Run("me_restricted_admin_points", testD01MeRestrictedAdmin)
		t.Run("me_no_token_401", testD01MeNoToken)
		t.Run("me_disabled_admin_401", testD01MeDisabledAdmin)
	})
	t.Run("logout", func(t *testing.T) {
		t.Run("logout_blacklists_current_token", testD01Logout)
	})
	t.Run("A4", func(t *testing.T) {
		t.Run("password_change_success_invalidates_old_token", testD01PasswordSuccess)
		t.Run("password_wrong_old_422", testD01PasswordWrongOld)
		t.Run("password_weak_422", testD01PasswordWeak)
		t.Run("password_rate_limit_6th_429", testD01PasswordRateLimit)
	})
	t.Run("fault_injection", func(t *testing.T) {
		t.Run("password_limiter_fail_closed_429", testD01PasswordLimiterFailClosed)
	})
}

func testD01LoginSuccess(t *testing.T) {
	f := newFixture(t)
	seedSuper(t, f.db, "admin", "correct-password")

	token, expiresIn := login(t, f, "admin", "correct-password")
	if token == "" {
		t.Fatalf("token 应为非空")
	}
	if expiresIn != authsvc.TokenTTL {
		t.Fatalf("expires_in = %d, want %d", expiresIn, authsvc.TokenTTL)
	}
}

func testD01LoginWrongPassword(t *testing.T) {
	f := newFixture(t)
	seedSuper(t, f.db, "admin", "correct-password")

	w, env := do(t, f.engine, http.MethodPost, "/admin/auth/login", "", mustJSON(loginInputJSON{Name: "admin", Password: "wrong"}))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != "invalid_credentials" {
		t.Fatalf("wrong password: error = %#v, want invalid_credentials", env.Data["error"])
	}
}

func testD01LoginValidationFailed(t *testing.T) {
	f := newFixture(t)
	seedSuper(t, f.db, "admin", "correct-password")

	for _, body := range []string{
		mustJSON(loginInputJSON{Name: "", Password: "x"}),
		mustJSON(loginInputJSON{Name: "admin", Password: ""}),
		`{"name":123,"password":"x"}`,
	} {
		w, env := do(t, f.engine, http.MethodPost, "/admin/auth/login", "", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("validation failure: status = %d, want 422 (body %s)", w.Code, body)
		}
		if env.Data["error"] != "validation_failed" {
			t.Fatalf("validation failure: error = %#v, want validation_failed", env.Data["error"])
		}
	}
}

func testD01LoginRateLimit(t *testing.T) {
	f := newFixture(t)
	seedSuper(t, f.db, "admin", "correct-password")

	// 20 consecutive wrong attempts still return 401 (invalid_credentials).
	for i := 0; i < authsvc.AccountRateLimitMax; i++ {
		w, _ := do(t, f.engine, http.MethodPost, "/admin/auth/login", "", mustJSON(loginInputJSON{Name: "admin", Password: "wrong"}))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i+1, w.Code)
		}
	}

	// 21st attempt → 429 + Retry-After.
	w, env := do(t, f.engine, http.MethodPost, "/admin/auth/login", "", mustJSON(loginInputJSON{Name: "admin", Password: "wrong"}))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("attempt 21: status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != "too_many_requests" {
		t.Fatalf("attempt 21: error = %#v, want too_many_requests", env.Data["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("attempt 21: Retry-After = %q, want positive seconds", ra)
	}
}

func testD01MeSuperAdmin(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	id := seedSuper(t, f.db, "admin", "correct-password")

	token, _ := login(t, f, "admin", "correct-password")
	w, _ := do(t, f.engine, http.MethodGet, "/admin/auth/me", token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("me: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var mb meBody
	if err := json.Unmarshal(w.Body.Bytes(), &mb); err != nil {
		t.Fatalf("decode me body: %v", err)
	}
	if mb.Data.ID != id {
		t.Fatalf("me.id = %d, want %d", mb.Data.ID, id)
	}
	if mb.Data.Name != "admin" {
		t.Fatalf("me.name = %q, want admin", mb.Data.Name)
	}
	if len(mb.Data.Auth) != 1 || mb.Data.Auth[0] != "*" {
		t.Fatalf("me.auth = %v, want [\"*\"]", mb.Data.Auth)
	}
	if mb.Data.Lang != "" {
		t.Fatalf("me.lang = %q, want 空串（GVA sys_users 无逐管理员语言列）", mb.Data.Lang)
	}
	// 白名单：响应体不出现 password 等敏感列。
	if strings.Contains(w.Body.String(), "password") {
		t.Fatalf("me 响应回显了 password，违反白名单: %s", w.Body.String())
	}
}

func testD01MeRestrictedAdmin(t *testing.T) {
	f := newFixture(t)
	cat, _ := permissions.DefaultCatalog()
	seedRole(t, f.db, cat, readOnlyAuthorityID, "admin.read")
	id := seedUser(t, f.db, "reader", "correct-password", 1, readOnlyAuthorityID)

	token, _ := login(t, f, "reader", "correct-password")
	w, _ := do(t, f.engine, http.MethodGet, "/admin/auth/me", token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("me: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var mb meBody
	if err := json.Unmarshal(w.Body.Bytes(), &mb); err != nil {
		t.Fatalf("decode me body: %v", err)
	}
	if mb.Data.ID != id {
		t.Fatalf("me.id = %d, want %d", mb.Data.ID, id)
	}
	if mb.Data.Name != "reader" {
		t.Fatalf("me.name = %q, want reader", mb.Data.Name)
	}
	if len(mb.Data.Auth) != 1 || mb.Data.Auth[0] != "admin.read" {
		t.Fatalf("me.auth = %v, want [\"admin.read\"]", mb.Data.Auth)
	}
}

func testD01MeNoToken(t *testing.T) {
	f := newFixture(t)
	seedSuper(t, f.db, "admin", "correct-password")

	w, _ := do(t, f.engine, http.MethodGet, "/admin/auth/me", "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no-token me: status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
}

func testD01MeDisabledAdmin(t *testing.T) {
	f := newFixture(t)
	id := seedUser(t, f.db, "frozen", "correct-password", 2, superAuthorityID)

	// A disabled admin's still-valid token is refused 401 (identity gate).
	issuer := authsvc.NewJWTIssuer(testSigningKey, time.Hour)
	token, _, err := issuer.Issue(context.Background(), id, "frozen")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	w, env := do(t, f.engine, http.MethodGet, "/admin/auth/me", token, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled me: status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != "unauthorized" {
		t.Fatalf("disabled me: error = %#v, want unauthorized", env.Data["error"])
	}
}

func testD01Logout(t *testing.T) {
	f := newFixture(t)
	seedSuper(t, f.db, "admin", "correct-password")

	token, _ := login(t, f, "admin", "correct-password")

	w, _ := do(t, f.engine, http.MethodPost, "/admin/auth/logout", token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("logout: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	// 当前 token 已入进程缓存与 jwt_blacklists。
	if !f.revCache.Get(token) {
		t.Fatalf("logout 后 token 未写入进程撤销缓存")
	}
	var n int64
	if err := f.db.Model(&system.JwtBlacklist{}).Where("jwt = ?", token).Count(&n).Error; err != nil {
		t.Fatalf("count blacklist: %v", err)
	}
	if n != 1 {
		t.Fatalf("jwt_blacklists 中 token 行数 = %d, want 1", n)
	}

	// 同一 token 再访问受保护端点 → 401（JWTAuth 现查黑名单缓存）。
	w2, _ := do(t, f.engine, http.MethodGet, "/admin/auth/me", token, "")
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("logout 后 me: status = %d, want 401 (body %s)", w2.Code, w2.Body.String())
	}
}

func testD01PasswordSuccess(t *testing.T) {
	f := newFixture(t)
	seedSuperRole(t, f.db)
	seedSuper(t, f.db, "admin", "old-secret-1")

	token, _ := login(t, f, "admin", "old-secret-1")

	w, _ := do(t, f.engine, http.MethodPut, "/admin/auth/password", token,
		mustJSON(map[string]string{"old_password": "old-secret-1", "new_password": "new-secret-2"}))
	if w.Code != http.StatusOK {
		t.Fatalf("password change: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	// 旧 token 已失效（改密使全部 token 入黑名单）。
	if !f.revCache.Get(token) {
		t.Fatalf("改密后旧 token 未写入进程撤销缓存")
	}
	w2, _ := do(t, f.engine, http.MethodGet, "/admin/auth/me", token, "")
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("改密后旧 token me: status = %d, want 401", w2.Code)
	}

	// 新口令可登录，旧口令不可。
	_, _ = login(t, f, "admin", "new-secret-2")
	w3, _ := do(t, f.engine, http.MethodPost, "/admin/auth/login", "", mustJSON(loginInputJSON{Name: "admin", Password: "old-secret-1"}))
	if w3.Code != http.StatusUnauthorized {
		t.Fatalf("旧口令登录: status = %d, want 401", w3.Code)
	}
}

func testD01PasswordWrongOld(t *testing.T) {
	f := newFixture(t)
	seedSuper(t, f.db, "admin", "correct-password")

	token, _ := login(t, f, "admin", "correct-password")
	w, env := do(t, f.engine, http.MethodPut, "/admin/auth/password", token,
		mustJSON(map[string]string{"old_password": "wrong-old", "new_password": "new-secret-2"}))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("wrong old: status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != "old_password_incorrect" {
		t.Fatalf("wrong old: error = %#v, want old_password_incorrect", env.Data["error"])
	}
}

func testD01PasswordWeak(t *testing.T) {
	f := newFixture(t)
	seedSuper(t, f.db, "admin", "correct-password")

	token, _ := login(t, f, "admin", "correct-password")
	for _, weak := range []string{"short1", "alllowercase", "12345678", "onlyletters"} {
		w, env := do(t, f.engine, http.MethodPut, "/admin/auth/password", token,
			mustJSON(map[string]string{"old_password": "correct-password", "new_password": weak}))
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("weak %q: status = %d, want 422 (body %s)", weak, w.Code, w.Body.String())
		}
		if env.Data["error"] != "password_too_weak" {
			t.Fatalf("weak %q: error = %#v, want password_too_weak", weak, env.Data["error"])
		}
	}
}

// failingLimiter 模拟 Valkey 不可用（自改密限流后端故障注入）。
type failingLimiter struct{}

func (failingLimiter) IncrFixedWindow(context.Context, string, time.Duration) (int64, error) {
	return 0, errors.New("valkey unavailable")
}
func (failingLimiter) TTL(context.Context, string) (time.Duration, error) {
	return 0, errors.New("valkey unavailable")
}

// testD01PasswordLimiterFailClosed 故障注入：自改密限流后端不可用时 fail-closed
// 返回 429 + Retry-After，而非 500。
func testD01PasswordLimiterFailClosed(t *testing.T) {
	f := newFixture(t)
	seedSuper(t, f.db, "admin", "correct-password")
	token, _ := login(t, f, "admin", "correct-password")

	cat, _ := permissions.DefaultCatalog()
	issuer := authsvc.NewJWTIssuer(testSigningKey, authsvc.TokenTTL*time.Second)
	loginSvc := authsvc.New(f.db, f.lim, issuer, f.ident)
	api := authapi.NewAuthApi(f.db, loginSvc, f.ident, testSetResolver{db: f.db}, cat, f.revCache, failingLimiter{})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	public := r.Group("/admin")
	protected := r.Group("/admin")
	protected.Use(middleware.JWTAuth())
	authapi.InitAuthRouter(public, protected, api)

	w, env := do(t, r, http.MethodPut, "/admin/auth/password", token,
		mustJSON(map[string]string{"old_password": "correct-password", "new_password": "new-secret-2"}))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("limiter fail-closed: status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != "too_many_requests" {
		t.Fatalf("limiter fail-closed: error = %#v, want too_many_requests", env.Data["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("limiter fail-closed: Retry-After = %q, want positive seconds", ra)
	}
}

func testD01PasswordRateLimit(t *testing.T) {
	f := newFixture(t)
	seedSuper(t, f.db, "admin", "correct-password")

	token, _ := login(t, f, "admin", "correct-password")

	// 5 次尝试（无论结果）都放行到业务校验；第 6 次 → 429。
	for i := 0; i < authapi.PasswordRateLimitMax; i++ {
		w, _ := do(t, f.engine, http.MethodPut, "/admin/auth/password", token,
			mustJSON(map[string]string{"old_password": "wrong-old", "new_password": "new-secret-2"}))
		if w.Code == http.StatusTooManyRequests {
			t.Fatalf("attempt %d: 过早 429", i+1)
		}
	}

	w, env := do(t, f.engine, http.MethodPut, "/admin/auth/password", token,
		mustJSON(map[string]string{"old_password": "wrong-old", "new_password": "new-secret-2"}))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("attempt 6: status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	if env.Data["error"] != "too_many_requests" {
		t.Fatalf("attempt 6: error = %#v, want too_many_requests", env.Data["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("attempt 6: Retry-After = %q, want positive seconds", ra)
	}
}
