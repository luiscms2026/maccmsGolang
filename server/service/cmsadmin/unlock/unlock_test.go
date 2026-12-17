package unlock

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixture 聚合被测 unlock.Service 与其依赖：隔离 SQLite 与内存限流后端。
type fixture struct {
	db  *gorm.DB
	svc *Service
	lim *auth.MemoryRateLimiter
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

	lim := auth.NewMemoryRateLimiter()
	svc := New(db, lim)
	return &fixture{db: db, svc: svc, lim: lim}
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

// ttlFailLimiter 正常执行 INCR 计数，但让 TTL 命令失败，用于覆盖「已超限且
// Retry-After 查询失败时退回整个窗口」的分支。
type ttlFailLimiter struct {
	*auth.MemoryRateLimiter
}

func (l *ttlFailLimiter) TTL(context.Context, string) (time.Duration, error) {
	return 0, errors.New("valkey unavailable on ttl")
}

// TestUnlockCorrectPassword 正例：正确口令返回 nil，不改任何状态。
func TestUnlockCorrectPassword(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	if err := f.svc.Unlock(ctx, uid, "correct-password"); err != nil {
		t.Fatalf("Unlock err = %v, want nil", err)
	}
}

// TestUnlockWrongPasswordIncorrect 正反例：错误口令返回 ErrPasswordIncorrect
// （映射 422 admin_unlock_password_incorrect）。
func TestUnlockWrongPasswordIncorrect(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	err := f.svc.Unlock(ctx, uid, "wrong-password")
	if !errors.Is(err, ErrPasswordIncorrect) {
		t.Fatalf("Unlock err = %v, want ErrPasswordIncorrect", err)
	}
}

// TestUnlockNonexistentAccountSameCode 反例：账号不存在与口令错误同码
// ErrPasswordIncorrect（防探测），不泄漏账号是否存在。
func TestUnlockNonexistentAccountSameCode(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	err := f.svc.Unlock(ctx, 999, "any-password")
	if !errors.Is(err, ErrPasswordIncorrect) {
		t.Fatalf("Unlock err = %v, want ErrPasswordIncorrect", err)
	}
}

// TestUnlockRateLimitAfter10Attempts 正反例：连续 10 次错误口令均返回
// ErrPasswordIncorrect，第 11 次返回 *auth.RateLimitError（429）且带 Retry-After。
func TestUnlockRateLimitAfter10Attempts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	for i := 0; i < UnlockRateLimitMax; i++ {
		err := f.svc.Unlock(ctx, uid, "wrong-password")
		if !errors.Is(err, ErrPasswordIncorrect) {
			t.Fatalf("第 %d 次错误口令 err = %v, want ErrPasswordIncorrect", i+1, err)
		}
	}

	err := f.svc.Unlock(ctx, uid, "wrong-password")
	var rle *auth.RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("第 %d 次 err = %v, want RateLimitError", UnlockRateLimitMax+1, err)
	}
	if !errors.Is(err, auth.ErrTooManyRequests) {
		t.Errorf("限流错误应 errors.Is auth.ErrTooManyRequests")
	}
	if rle.RetryAfter <= 0 {
		t.Errorf("RetryAfter = %v, want > 0", rle.RetryAfter)
	}
	if rle.RetryAfter > UnlockRateLimitWindow {
		t.Errorf("RetryAfter = %v, 不应超过窗口 %v", rle.RetryAfter, UnlockRateLimitWindow)
	}
}

// TestUnlockSuccessCountsTowardLimit 正反例：成功解锁同样计入固定窗口（v11「含成功」），
// 连续 10 次成功解锁后第 11 次返回 429，且成功不清零计数。
func TestUnlockSuccessCountsTowardLimit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	for i := 0; i < UnlockRateLimitMax; i++ {
		if err := f.svc.Unlock(ctx, uid, "correct-password"); err != nil {
			t.Fatalf("第 %d 次正确口令 err = %v, want nil", i+1, err)
		}
	}

	err := f.svc.Unlock(ctx, uid, "correct-password")
	var rle *auth.RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("第 %d 次 err = %v, want RateLimitError（含成功计满）", UnlockRateLimitMax+1, err)
	}
}

// TestUnlockValkeyUnavailableFailClosed 故障注入：Valkey 不可用时返回
// *auth.RateLimitError（映射 429）而非 500（fail-closed）。
func TestUnlockValkeyUnavailableFailClosed(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	f.svc.limiter = failingLimiter{}

	err := f.svc.Unlock(ctx, uid, "correct-password")
	var rle *auth.RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("Valkey 不可用时 err = %v, want RateLimitError（fail-closed 429）", err)
	}
	if !errors.Is(err, auth.ErrTooManyRequests) {
		t.Errorf("fail-closed 错误应 errors.Is auth.ErrTooManyRequests")
	}
	if rle.RetryAfter != UnlockRateLimitWindow {
		t.Errorf("fail-closed RetryAfter = %v, want %v（整个窗口）", rle.RetryAfter, UnlockRateLimitWindow)
	}
}

// TestUnlockNilLimiterFailClosed 故障注入：无限流后端接线时同样 fail-closed 返回
// 429 而非放行（缺依赖安全失败）。
func TestUnlockNilLimiterFailClosed(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	f.svc.limiter = nil

	err := f.svc.Unlock(ctx, uid, "correct-password")
	var rle *auth.RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("nil limiter 时 err = %v, want RateLimitError（fail-closed）", err)
	}
}

// TestUnlockTTLFailureFallsBackToWholeWindow 故障注入：已超限但 TTL 查询失败时，
// Retry-After 退回整个窗口而非 500。
func TestUnlockTTLFailureFallsBackToWholeWindow(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := seedAdmin(t, f.db, "admin", "correct-password")
	f.svc.limiter = &ttlFailLimiter{MemoryRateLimiter: f.lim}

	for i := 0; i < UnlockRateLimitMax; i++ {
		if err := f.svc.Unlock(ctx, uid, "wrong-password"); !errors.Is(err, ErrPasswordIncorrect) {
			t.Fatalf("第 %d 次 err = %v, want ErrPasswordIncorrect", i+1, err)
		}
	}

	err := f.svc.Unlock(ctx, uid, "wrong-password")
	var rle *auth.RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("超限后 err = %v, want RateLimitError", err)
	}
	if rle.RetryAfter != UnlockRateLimitWindow {
		t.Errorf("TTL 失败时 RetryAfter = %v, want 退回整个窗口 %v", rle.RetryAfter, UnlockRateLimitWindow)
	}
}

// TestUnlockEmptyPasswordValidationFailed 正反例：空口令先于限流计数被拒绝
// （validation_failed），且不消耗任何限流配额。
func TestUnlockEmptyPasswordValidationFailed(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := seedAdmin(t, f.db, "admin", "correct-password")

	err := f.svc.Unlock(ctx, uid, "")
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Unlock err = %v, want ErrValidationFailed", err)
	}
	key := unlockRateLimitKey(uid)
	if n := f.lim.Get(key); n != 0 {
		t.Fatalf("validation failure must not consume quota, count=%d", n)
	}
}

// TestUnlockRateLimitIsPerAdmin 反例：限流按 admin_id 隔离，A 账号 10 次错误不影响
// B 账号正常解锁。
func TestUnlockRateLimitIsPerAdmin(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := seedAdmin(t, f.db, "admin-a", "pw-a")
	b := seedAdmin(t, f.db, "admin-b", "pw-b")

	for i := 0; i < UnlockRateLimitMax; i++ {
		if err := f.svc.Unlock(ctx, a, "wrong-a"); !errors.Is(err, ErrPasswordIncorrect) {
			t.Fatalf("A 第 %d 次 err = %v, want ErrPasswordIncorrect", i+1, err)
		}
	}
	// A 已限流。
	var rle *auth.RateLimitError
	if err := f.svc.Unlock(ctx, a, "wrong-a"); !errors.As(err, &rle) {
		t.Fatalf("A 第 %d 次应限流, got %v", UnlockRateLimitMax+1, err)
	}
	// B 不受影响，仍可正确解锁。
	if err := f.svc.Unlock(ctx, b, "pw-b"); err != nil {
		t.Fatalf("B 解锁应不受 A 影响, err = %v", err)
	}
}
