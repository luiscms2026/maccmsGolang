package unlock_test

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

	unlockapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/unlock"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	authsvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/auth"
	unlocksvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/unlock"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// envelope 是 GVA code/data/msg 信封（data 为 map 便于断言 data.error）。
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

// fixture 聚合被测 unlock HTTP 适配器与其依赖：隔离 SQLite、内存限流后端、
// 已挂载 /admin/auth/unlock 的 gin 引擎（claims 注入中间件模拟 JWTAuth）。
type fixture struct {
	db  *gorm.DB
	lim *authsvc.MemoryRateLimiter
	r   *gin.Engine
}

// setTestLog 保证 global.GVA_LOG 非 nil：utils.GetUserID 在 claims 缺失时会
// 回退到 GetClaims 并记录 error 日志，nil logger 会 panic。
func setTestLog(t *testing.T) {
	t.Helper()
	old := global.GVA_LOG
	global.GVA_LOG = zap.NewNop()
	t.Cleanup(func() { global.GVA_LOG = old })
}

// newFixture 打开内存 SQLite（只建 sys_users），构造真实 unlock.Service + 内存
// 限流后端，并按生产挂载口径（/admin 前缀 + 模拟 JWTAuth 的 claims 中间件）
// 交给 unlockapi.InitAuthRouter 挂载 auth/unlock。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	setTestLog(t)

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
	if err := db.Exec(`CREATE TABLE sys_users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME,
		username TEXT,
		password TEXT,
		enable INTEGER NOT NULL DEFAULT 1
	)`).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}

	lim := authsvc.NewMemoryRateLimiter()
	svc := unlocksvc.New(db, lim)
	api := unlockapi.NewUnlockApi(svc)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	protected := r.Group("/admin")
	// 模拟 JWTAuth：组件级测试用合成 x-admin-id 头注入 claims（生产由
	// middleware.JWTAuth 注入 *request.CustomClaims）。未带该头时不注入
	// claims，等价于未登录。
	protected.Use(func(c *gin.Context) {
		if raw := c.GetHeader("x-admin-id"); raw != "" {
			if n, err := strconv.ParseUint(raw, 10, 64); err == nil && n > 0 {
				c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: uint(n)}})
			}
		}
		c.Next()
	})
	unlockapi.InitAuthRouter(protected, api)

	return &fixture{db: db, lim: lim, r: r}
}

// seedAdmin 插入一个管理员，返回其 ID。
func seedAdmin(t *testing.T, db *gorm.DB, username, password string) uint {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable) VALUES (?, ?, NULL, ?, ?, 1)`,
		now, now, username, utils.BcryptHash(password),
	).Error; err != nil {
		t.Fatalf("seed admin %s: %v", username, err)
	}
	var id uint
	if err := db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
}

// do 通过真实 gin 引擎向 /admin/auth/unlock 发起一次请求，返回 recorder 与信封。
func do(t *testing.T, r *gin.Engine, adminID uint, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/admin/auth/unlock", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if adminID != 0 {
		req.Header.Set("x-admin-id", strconv.FormatUint(uint64(adminID), 10))
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w, env
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// failingLimiter 模拟 Valkey 不可用：所有命令返回错误。
type failingLimiter struct{}

func (failingLimiter) IncrFixedWindow(context.Context, string, time.Duration) (int64, error) {
	return 0, errors.New("valkey unavailable")
}
func (failingLimiter) Delete(context.Context, string) error { return errors.New("valkey unavailable") }
func (failingLimiter) Refund(context.Context, string) error { return errors.New("valkey unavailable") }
func (failingLimiter) TTL(context.Context, string) (time.Duration, error) {
	return 0, errors.New("valkey unavailable")
}

// TestD01 是 D01 域入口中锁屏解锁（V05607）的 HTTP 组件测试。
func TestD01(t *testing.T) {
	t.Run("V05607", func(t *testing.T) {
		t.Run("correct_password_200", testUnlockCorrectPassword)
		t.Run("wrong_password_422_incorrect", testUnlockWrongPassword)
		t.Run("nonexistent_account_same_code_422", testUnlockNonexistentAccount)
		t.Run("rate_limit_11th_429_retry_after", testUnlockRateLimit)
		t.Run("success_counts_toward_limit", testUnlockSuccessCountsTowardLimit)
		t.Run("validation_failed_cases", testUnlockValidationFailed)
		t.Run("no_token_401", testUnlockNoToken)
		t.Run("no_password_echo", testUnlockNoPasswordEcho)
	})
	t.Run("fault_injection", func(t *testing.T) {
		t.Run("limiter_fail_closed_429", testUnlockLimiterFailClosed)
		t.Run("nil_service_500", testUnlockNilService)
	})
}

func testUnlockCorrectPassword(t *testing.T) {
	f := newFixture(t)
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	w, env := do(t, f.r, uid, mustJSON(map[string]string{"password": "correct-password"}))
	if w.Code != http.StatusOK {
		t.Fatalf("correct password: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("correct password: code = %d, want 0 (success)", env.Code)
	}
	// 成功返回空对象，不回显口令。
	if strings.Contains(w.Body.String(), "correct-password") {
		t.Fatalf("correct password: 响应回显口令: %s", w.Body.String())
	}
}

func testUnlockWrongPassword(t *testing.T) {
	f := newFixture(t)
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	w, env := do(t, f.r, uid, mustJSON(map[string]string{"password": "wrong-password"}))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("wrong password: status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "admin_unlock_password_incorrect" {
		t.Fatalf("wrong password: error = %#v, want admin_unlock_password_incorrect", env.Data["error"])
	}
	if strings.Contains(w.Body.String(), "wrong-password") {
		t.Fatalf("wrong password: 响应回显口令: %s", w.Body.String())
	}
}

func testUnlockNonexistentAccount(t *testing.T) {
	f := newFixture(t)

	// 账号不存在与口令错误同码 422 admin_unlock_password_incorrect（防探测）。
	w, env := do(t, f.r, 999, mustJSON(map[string]string{"password": "any-password"}))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("nonexistent account: status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "admin_unlock_password_incorrect" {
		t.Fatalf("nonexistent account: error = %#v, want admin_unlock_password_incorrect", env.Data["error"])
	}
}

func testUnlockRateLimit(t *testing.T) {
	f := newFixture(t)
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	// 前 10 次错误口令均 422（不 429）。
	for i := 0; i < unlocksvc.UnlockRateLimitMax; i++ {
		w, env := do(t, f.r, uid, mustJSON(map[string]string{"password": "wrong-password"}))
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("attempt %d: status = %d, want 422 (body %s)", i+1, w.Code, w.Body.String())
		}
		if code, _ := env.Data["error"].(string); code != "admin_unlock_password_incorrect" {
			t.Fatalf("attempt %d: error = %#v, want admin_unlock_password_incorrect", i+1, env.Data["error"])
		}
	}

	// 第 11 次 → 429 + Retry-After。
	w, env := do(t, f.r, uid, mustJSON(map[string]string{"password": "wrong-password"}))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("attempt 11: status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "too_many_requests" {
		t.Fatalf("attempt 11: error = %#v, want too_many_requests", env.Data["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("attempt 11: Retry-After = %q, want positive seconds", ra)
	}
}

func testUnlockSuccessCountsTowardLimit(t *testing.T) {
	f := newFixture(t)
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	// 成功解锁同样计入固定窗口（v11「含成功、成功后不清零」）：前 10 次 200，
	// 第 11 次 429。
	for i := 0; i < unlocksvc.UnlockRateLimitMax; i++ {
		w, _ := do(t, f.r, uid, mustJSON(map[string]string{"password": "correct-password"}))
		if w.Code != http.StatusOK {
			t.Fatalf("success attempt %d: status = %d, want 200 (body %s)", i+1, w.Code, w.Body.String())
		}
	}

	w, env := do(t, f.r, uid, mustJSON(map[string]string{"password": "correct-password"}))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("success attempt 11: status = %d, want 429（含成功计满）(body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "too_many_requests" {
		t.Fatalf("success attempt 11: error = %#v, want too_many_requests", env.Data["error"])
	}
}

func testUnlockValidationFailed(t *testing.T) {
	f := newFixture(t)
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	cases := []struct {
		name string
		body string
	}{
		{"missing_password", `{}`},
		{"empty_password", `{"password":""}`},
		{"non_string_password", `{"password":123}`},
		{"extra_key", `{"password":"x","foo":"bar"}`},
		{"wrong_key_only", `{"pass":"x"}`},
		{"null_body", `null`},
		{"array_body", `[]`},
	}
	for _, tc := range cases {
		w, env := do(t, f.r, uid, tc.body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status = %d, want 422 (body %s)", tc.name, w.Code, w.Body.String())
		}
		if code, _ := env.Data["error"].(string); code != "validation_failed" {
			t.Fatalf("%s: error = %#v, want validation_failed", tc.name, env.Data["error"])
		}
	}

	// 空口令先于限流计数被拒绝（不消耗配额）：10 次空口令后仍可按正常路径解锁。
	for i := 0; i < unlocksvc.UnlockRateLimitMax; i++ {
		w, _ := do(t, f.r, uid, `{"password":""}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("empty attempt %d: status = %d, want 422", i+1, w.Code)
		}
	}
	if n := f.lim.Get(unlockRateLimitKey(uid)); n != 0 {
		t.Fatalf("validation failure must not consume quota, count=%d", n)
	}
}

func testUnlockNoToken(t *testing.T) {
	f := newFixture(t)
	seedAdmin(t, f.db, "admin", "correct-password")

	// 未带身份（无 claims）→ 401，而非 500。
	w, env := do(t, f.r, 0, mustJSON(map[string]string{"password": "correct-password"}))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: status = %d, want 401 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "unauthorized" {
		t.Fatalf("no token: error = %#v, want unauthorized", env.Data["error"])
	}
}

func testUnlockNoPasswordEcho(t *testing.T) {
	f := newFixture(t)
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	// 用带明显特征的密码验证任何响应都不回显它。
	marker := "unlock-marker-password-XYZ"
	seedAdmin(t, f.db, "marker", marker)

	// 正确口令（成功响应）。
	w, _ := do(t, f.r, uid, mustJSON(map[string]string{"password": marker}))
	if strings.Contains(w.Body.String(), marker) {
		t.Fatalf("success response echoed password: %s", w.Body.String())
	}
	// 错误口令（错误响应）。
	w, _ = do(t, f.r, uid, mustJSON(map[string]string{"password": marker + "x"}))
	if strings.Contains(w.Body.String(), marker+"x") {
		t.Fatalf("error response echoed password: %s", w.Body.String())
	}
	// 空口令（validation_failed 响应）。
	w, _ = do(t, f.r, uid, `{"password":""}`)
	if strings.Contains(w.Body.String(), "unlock-marker-password-XYZ") {
		t.Fatalf("validation response echoed password: %s", w.Body.String())
	}
}

// testUnlockLimiterFailClosed 故障注入：限流后端不可用（Valkey 停用）→ 429
// too_many_requests + Retry-After，而非 500。
func testUnlockLimiterFailClosed(t *testing.T) {
	setTestLog(t)
	db := newUnlockDB(t)
	svc := unlocksvc.New(db, failingLimiter{})
	api := unlockapi.NewUnlockApi(svc)
	r := newUnlockEngine(api)

	uid := seedAdmin(t, db, "admin", "correct-password")

	w, env := do(t, r, uid, mustJSON(map[string]string{"password": "correct-password"}))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("limiter fail-closed: status = %d, want 429 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "too_many_requests" {
		t.Fatalf("limiter fail-closed: error = %#v, want too_many_requests", env.Data["error"])
	}
	if ra := w.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("limiter fail-closed: Retry-After = %q, want positive seconds", ra)
	}
}

// testUnlockNilService 反例：未接线服务切片时 fail-closed 返回 500（编程错误），
// 绝不放行。
func testUnlockNilService(t *testing.T) {
	setTestLog(t)
	api := unlockapi.NewUnlockApi(nil)
	r := newUnlockEngine(api)

	w, env := do(t, r, 1, mustJSON(map[string]string{"password": "any"}))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("nil service: status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if code, _ := env.Data["error"].(string); code != "internal_error" {
		t.Fatalf("nil service: error = %#v, want internal_error", env.Data["error"])
	}
}

// unlockRateLimitKey 复刻 service/cmsadmin/unlock 的限流 key（供断言未消耗配额）。
func unlockRateLimitKey(adminID uint) string {
	return "ratelimit:admin_unlock_password:id:" + strconv.FormatUint(uint64(adminID), 10)
}

// newUnlockDB 打开内存 SQLite（复用 newFixture 建表逻辑）。
func newUnlockDB(t *testing.T) *gorm.DB {
	t.Helper()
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
	if err := db.Exec(`CREATE TABLE sys_users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME,
		username TEXT,
		password TEXT,
		enable INTEGER NOT NULL DEFAULT 1
	)`).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	return db
}

// newUnlockEngine 按生产挂载口径构建 /admin/auth/unlock 引擎（模拟 JWTAuth 的
// claims 注入中间件）。
func newUnlockEngine(api *unlockapi.UnlockApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	protected := r.Group("/admin")
	protected.Use(func(c *gin.Context) {
		if raw := c.GetHeader("x-admin-id"); raw != "" {
			if n, err := strconv.ParseUint(raw, 10, 64); err == nil && n > 0 {
				c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: uint(n)}})
			}
		}
		c.Next()
	})
	unlockapi.InitAuthRouter(protected, api)
	return r
}
