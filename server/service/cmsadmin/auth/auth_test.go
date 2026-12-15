package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixture 聚合被测 auth.Service 与其依赖：隔离 SQLite、内存限流后端、JWT 签发器、
// 以及 identity 的反向索引/进程缓存。全部数据合成。
type fixture struct {
	db     *gorm.DB
	svc    *Service
	lim    *MemoryRateLimiter
	index  *identity.MapIndex
	cache  *identity.MapCache
	issuer *JWTIssuer
}

// newFixture 打开内存 SQLite（单连接保持存活），只建本服务触及的 sys_users 列。
func newFixture(t *testing.T) *fixture {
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
		enable INTEGER DEFAULT 1
	)`).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}

	lim := NewMemoryRateLimiter()
	index := identity.NewMapIndex()
	cache := identity.NewMapCache()
	ident := identity.New(db, index, cache)
	issuer := NewJWTIssuer("test-signing-key", TokenTTL*time.Second)
	svc := New(db, lim, issuer, ident)
	return &fixture{db: db, svc: svc, lim: lim, index: index, cache: cache, issuer: issuer}
}

// seedAdmin 插入一个管理员，返回其 ID。
func seedAdmin(t *testing.T, db *gorm.DB, username, password string, enable int) uint {
	t.Helper()
	now := time.Now()
	if err := db.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, enable) VALUES (?, ?, NULL, ?, ?, ?)`,
		now, now, username, utils.BcryptHash(password), enable,
	).Error; err != nil {
		t.Fatalf("seed admin %s: %v", username, err)
	}
	var id uint
	if err := db.Raw(`SELECT id FROM sys_users WHERE username = ?`, username).Scan(&id).Error; err != nil {
		t.Fatalf("read user id: %v", err)
	}
	return id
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

// opFailLimiter 正常执行所有计数操作，但按需让 Delete 或 Refund 失败，
// 用于覆盖「校验口令成功之后 Valkey 才不可用」的中途故障分支。
type opFailLimiter struct {
	*MemoryRateLimiter
	failDelete bool
	failRefund bool
}

func (l *opFailLimiter) Delete(ctx context.Context, key string) error {
	if l.failDelete {
		return errors.New("valkey unavailable on delete")
	}
	return l.MemoryRateLimiter.Delete(ctx, key)
}

func (l *opFailLimiter) Refund(ctx context.Context, key string) error {
	if l.failRefund {
		return errors.New("valkey unavailable on refund")
	}
	return l.MemoryRateLimiter.Refund(ctx, key)
}

// TestLoginSuccessClearsAccountKeyAndRecordsToken 对应 G01 成功分支：
// 正确口令 → token 非空、expires_in=7200、账号限流键清零、IP 维度退还本次计数、
// token 已登记进 identity 反向索引。
func TestLoginSuccessClearsAccountKeyAndRecordsToken(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := seedAdmin(t, f.db, "admin", "correct-password", EnableNormal)

	res, err := f.svc.Login(ctx, "admin", "correct-password", "192.0.2.1", nil, nil)
	if err != nil {
		t.Fatalf("Login err = %v, want nil", err)
	}
	if res == nil {
		t.Fatal("Login returned nil result")
	}
	if res.Token == "" {
		t.Errorf("token 应为非空")
	}
	if res.ExpiresIn != TokenTTL {
		t.Errorf("expires_in = %d, want %d", res.ExpiresIn, TokenTTL)
	}

	// 账号维度限流键已清零。
	accountKey := accountRateLimitKey("admin", &Admin{ID: uid})
	if n := f.lim.Get(accountKey); n != 0 {
		t.Errorf("账号限流键未清零，计数 = %d, want 0", n)
	}

	// IP 维度仅计失败：成功登录后应退还本次占用的 1 次。
	ipKey := ipRateLimitKey("192.0.2.1")
	if n := f.lim.Get(ipKey); n != 0 {
		t.Errorf("IP 维度成功登录后应退还至 0，计数 = %d", n)
	}

	// identity.RecordIssuedToken 已登记本次 token。
	members, err := f.index.Members(ctx, uid)
	if err != nil {
		t.Fatalf("index.Members: %v", err)
	}
	if len(members) != 1 || members[0] != res.Token {
		t.Errorf("反向索引应登记本次 token，实际 %v", members)
	}
}

// TestLoginWrongPasswordInvalidCredentials 对应 G01 失败分支：错误口令 → ErrInvalidCredentials。
func TestLoginWrongPasswordInvalidCredentials(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	seedAdmin(t, f.db, "admin", "correct-password", EnableNormal)

	_, err := f.svc.Login(ctx, "admin", "wrong-password", "192.0.2.1", nil, nil)
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login err = %v, want ErrInvalidCredentials", err)
	}
}

// TestLoginNonexistentAccountInvalidCredentials 反例：账号不存在同样返回
// ErrInvalidCredentials，不区分原因（防探测）。
func TestLoginNonexistentAccountInvalidCredentials(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	_, err := f.svc.Login(ctx, "ghost", "any-password", "192.0.2.1", nil, nil)
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login err = %v, want ErrInvalidCredentials", err)
	}
}

// TestLoginDisabledAccountInvalidCredentials 反例：冻结账号（enable=2）即使口令正确
// 也返回 ErrInvalidCredentials（v11 先口令后 status，统一 401）。
func TestLoginDisabledAccountInvalidCredentials(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	seedAdmin(t, f.db, "frozen", "correct-password", EnableFrozen)

	_, err := f.svc.Login(ctx, "frozen", "correct-password", "192.0.2.1", nil, nil)
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login err = %v, want ErrInvalidCredentials", err)
	}
}

// TestLoginAccountRateLimitAfter20Failures 对应 G01 限流分支：连续 20 次错误均
// ErrInvalidCredentials，第 21 次返回 RateLimitError（429）且带 Retry-After。
func TestLoginAccountRateLimitAfter20Failures(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	seedAdmin(t, f.db, "admin", "correct-password", EnableNormal)

	for i := 0; i < AccountRateLimitMax; i++ {
		_, err := f.svc.Login(ctx, "admin", "wrong-password", "192.0.2.1", nil, nil)
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("第 %d 次错误口令 err = %v, want ErrInvalidCredentials", i+1, err)
		}
	}

	_, err := f.svc.Login(ctx, "admin", "wrong-password", "192.0.2.1", nil, nil)
	var rle *RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("第 %d 次 err = %v, want RateLimitError", AccountRateLimitMax+1, err)
	}
	if !errors.Is(err, ErrTooManyRequests) {
		t.Errorf("限流错误应 errors.Is ErrTooManyRequests")
	}
	if rle.RetryAfter <= 0 {
		t.Errorf("RetryAfter = %v, want > 0", rle.RetryAfter)
	}
	if rle.RetryAfter > AccountRateLimitWindow {
		t.Errorf("RetryAfter = %v, 不应超过窗口 %v", rle.RetryAfter, AccountRateLimitWindow)
	}

	// IP 维度仅计失败：连续 21 次失败均计入 IP 计数器（永不退还）。
	if n := f.lim.Get(ipRateLimitKey("192.0.2.1")); n != AccountRateLimitMax+1 {
		t.Errorf("IP 维度失败计数 = %d, want %d", n, AccountRateLimitMax+1)
	}
}

// TestLoginValkeyUnavailableFailClosed 对应 G07 故障注入：Valkey 不可用时返回
// RateLimitError（映射 429）而非 500（fail-closed）。
func TestLoginValkeyUnavailableFailClosed(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	seedAdmin(t, f.db, "admin", "correct-password", EnableNormal)

	f.svc.limiter = failingLimiter{}

	_, err := f.svc.Login(ctx, "admin", "correct-password", "192.0.2.1", nil, nil)
	var rle *RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("Valkey 不可用时 err = %v, want RateLimitError（fail-closed 429）", err)
	}
	if !errors.Is(err, ErrTooManyRequests) {
		t.Errorf("fail-closed 错误应 errors.Is ErrTooManyRequests")
	}
	if rle.RetryAfter != IPRateLimitWindow {
		t.Errorf("fail-closed RetryAfter = %v, want %v（整个窗口）", rle.RetryAfter, IPRateLimitWindow)
	}
}

// TestLoginSuccessDoesNotAffectOtherAccounts 反例：A 账号登录成功清零的是 A 自己的
// 账号限流键，不影响 B 账号的计数。
func TestLoginSuccessDoesNotAffectOtherAccounts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := seedAdmin(t, f.db, "admin-a", "pw-a", EnableNormal)
	b := seedAdmin(t, f.db, "admin-b", "pw-b", EnableNormal)

	// B 先失败 1 次，留下账号维度计数。
	if _, err := f.svc.Login(ctx, "admin-b", "wrong", "192.0.2.1", nil, nil); err == nil {
		t.Fatal("预期 B 错误口令失败")
	}
	bKey := accountRateLimitKey("admin-b", &Admin{ID: b})
	if n := f.lim.Get(bKey); n != 1 {
		t.Fatalf("B 账号计数 = %d, want 1", n)
	}

	// A 登录成功。
	if _, err := f.svc.Login(ctx, "admin-a", "pw-a", "192.0.2.2", nil, nil); err != nil {
		t.Fatalf("A 登录失败: %v", err)
	}

	// A 清零，B 不受影响。
	aKey := accountRateLimitKey("admin-a", &Admin{ID: a})
	if n := f.lim.Get(aKey); n != 0 {
		t.Errorf("A 账号限流键未清零，计数 = %d", n)
	}
	if n := f.lim.Get(bKey); n != 1 {
		t.Errorf("B 账号计数被误清零，实际 %d, want 1", n)
	}
}

// TestLoginCaptchaRequiredRejectsMissingCaptcha 覆盖 A1 验证码分支：开启验证码后，
// 缺失验证码先于账号查询被拒绝。
func TestLoginCaptchaRequiredRejectsMissingCaptcha(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	seedAdmin(t, f.db, "admin", "correct-password", EnableNormal)
	f.svc.SetCaptchaRequirement(true, nil)

	_, err := f.svc.Login(ctx, "admin", "correct-password", "192.0.2.1", nil, nil)
	if !errors.Is(err, ErrCaptchaInvalid) {
		t.Fatalf("Login err = %v, want ErrCaptchaInvalid", err)
	}
}

// TestLoginValidationFailed 对应 A1：name/password 必填字符串，缺失（空串）或
// 验证码超长返回 validation_failed（422），且不消耗任何限流计数。
func TestLoginValidationFailed(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	seedAdmin(t, f.db, "admin", "correct-password", EnableNormal)

	for _, tc := range []struct {
		name string
		in   func() (*LoginResult, error)
	}{
		{"empty name", func() (*LoginResult, error) {
			return f.svc.Login(ctx, "", "correct-password", "192.0.2.1", nil, nil)
		}},
		{"empty password", func() (*LoginResult, error) {
			return f.svc.Login(ctx, "admin", "", "192.0.2.1", nil, nil)
		}},
		{"captcha id too long", func() (*LoginResult, error) {
			id := strings.Repeat("a", 65)
			code := "1234"
			return f.svc.Login(ctx, "admin", "correct-password", "192.0.2.1", &id, &code)
		}},
		{"captcha code too long", func() (*LoginResult, error) {
			id := "cid"
			code := strings.Repeat("b", 21)
			return f.svc.Login(ctx, "admin", "correct-password", "192.0.2.1", &id, &code)
		}},
	} {
		if _, err := tc.in(); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("%s: err = %v, want ErrValidationFailed", tc.name, err)
		}
	}
	if n := f.lim.Get(ipRateLimitKey("192.0.2.1")); n != 0 {
		t.Fatalf("validation failure must not consume IP quota, count=%d", n)
	}
	uid := uint(1)
	if n := f.lim.Get(accountRateLimitKey("admin", &Admin{ID: uid})); n != 0 {
		t.Fatalf("validation failure must not consume account quota, count=%d", n)
	}
}

// TestLoginMidFlightValkeyFailureFailClosed 故障注入：口令校验成功后 Delete/Refund
// 任一限流命令失败，仍返回 429 RateLimitError 而非原始错误（500），且不签发/登记 token。
func TestLoginMidFlightValkeyFailureFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name       string
		failDelete bool
		failRefund bool
	}{
		{"delete fails", true, false},
		{"refund fails", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			ctx := context.Background()
			uid := seedAdmin(t, f.db, "admin", "correct-password", EnableNormal)
			f.svc.limiter = &opFailLimiter{MemoryRateLimiter: f.lim, failDelete: tc.failDelete, failRefund: tc.failRefund}

			res, err := f.svc.Login(ctx, "admin", "correct-password", "192.0.2.1", nil, nil)
			var rle *RateLimitError
			if !errors.As(err, &rle) || !errors.Is(err, ErrTooManyRequests) {
				t.Fatalf("err = %v, want RateLimitError(429)", err)
			}
			if res != nil {
				t.Fatalf("result = %+v, want nil on fail-closed", res)
			}
			members, _ := f.index.Members(ctx, uid)
			if len(members) != 0 {
				t.Fatalf("no token may be recorded on fail-closed, got %v", members)
			}
		})
	}
}
