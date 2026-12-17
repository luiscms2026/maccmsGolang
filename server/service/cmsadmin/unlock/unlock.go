// Package unlock implements the D01「锁屏解锁」service slice on top of GVA's
// existing identity model (system.SysUser / sys_users). It is the minimal
// counterpart of v11 AdminUnlockService::unlock()
// (docs/reference/domains/01-admin.md A5, PHP 参考 app/common/service/AdminUnlockService.php):
//
//   - 复用 system.SysUser 与 utils.BcryptCheck，不重造密码方案；
//   - 按 admin_id 固定窗口 15 分钟 10 次限流（含成功，成功后不清零），
//     复用 auth.RateLimiter 的固定窗口语义；Valkey 不可用时 fail-closed 返回
//     too_many_requests（映射 429）而非 500；
//   - 账号不存在与口令错误返回同一错误 admin_unlock_password_incorrect（422，
//     防探测），且账号不存在时对固定假哈希跑一次 bcrypt 校验（时序对齐）；
//   - 不改任何状态：锁屏是前端界面状态，无服务端会话可「解」。
//
// 本包只提供服务方法，不注册路由、不改公共接线（router/middleware/api），
// 与 auth/identity/superadmin 等各包保持一致：HTTP 适配与真实 Valkey 的
// 注入由后续接线方完成。
package unlock

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"gorm.io/gorm"
)

const (
	// UnlockRateLimitWindow 是锁屏解锁固定窗口（15 分钟）。
	UnlockRateLimitWindow = 900 * time.Second
	// UnlockRateLimitMax 是窗口内最大尝试次数（含成功；第 11 次起 429）。
	UnlockRateLimitMax = 10
)

// Sentinel errors。ErrPasswordIncorrect / ErrValidationFailed 仅作 errors.Is
// 匹配用，真正携带 Retry-After 的是 *auth.RateLimitError。
var (
	// ErrPasswordIncorrect 是口令错误与账号不存在的统一错误（映射 422
	// admin_unlock_password_incorrect），不区分原因以堵探测。
	ErrPasswordIncorrect = errors.New("admin_unlock_password_incorrect")
	// ErrValidationFailed 是入参校验失败（映射 422 validation_failed）。
	ErrValidationFailed = errors.New("validation_failed")
)

// Service 提供锁屏解锁能力，构造时注入 DB 与固定窗口限流后端。
type Service struct {
	db      *gorm.DB
	limiter auth.RateLimiter
}

// New 构造 Service。limiter 为固定窗口限流后端（内存实现见 auth.MemoryRateLimiter，
// 生产用 auth.RedisRateLimiter）；为 nil 时 Unlock 一律 fail-closed 返回 429。
func New(db *gorm.DB, limiter auth.RateLimiter) *Service {
	return &Service{db: db, limiter: limiter}
}

// Unlock 校验 adminID 名下 sys_users 的登录密码，对齐 v11 AdminUnlockService::unlock()：
//
//   - 空口令先于限流计数拒绝（validation_failed），避免畸形请求消耗配额；
//   - 按 admin_id 固定窗口限流（15min/10，含成功，成功后不清零），超限或
//     后端不可用（fail-closed）都返回 *auth.RateLimitError（映射 429 + Retry-After）；
//   - 账号不存在与口令错误返回同一 ErrPasswordIncorrect（422），且账号不存在时
//     对固定假哈希跑一次 bcrypt（时序对齐）；
//   - 不改任何状态，无服务端会话可「解」。
func (s *Service) Unlock(ctx context.Context, adminID uint, password string) error {
	if password == "" {
		return ErrValidationFailed
	}

	key := unlockRateLimitKey(adminID)
	if s.limiter == nil {
		// 无限流后端接线时 fail-closed，拒绝放行（缺依赖安全失败）。
		return s.failClosed()
	}
	count, err := s.limiter.IncrFixedWindow(ctx, key, UnlockRateLimitWindow)
	if err != nil {
		return s.failClosed()
	}
	if count > UnlockRateLimitMax {
		return s.tooManyRequests(ctx, key)
	}

	// 口令校验。账号不存在时对固定假哈希跑 bcrypt（时序对齐），错误码统一。
	hash, found, err := s.passwordHash(ctx, adminID)
	if err != nil {
		return err
	}
	if !found {
		hash = dummyPasswordHash
	}
	if !utils.BcryptCheck(password, hash) {
		return ErrPasswordIncorrect
	}
	return nil
}

// passwordHash 查 sys_users 的 password 列；账号不存在返回 found=false。
func (s *Service) passwordHash(ctx context.Context, adminID uint) (hash string, found bool, err error) {
	var user system.SysUser
	err = s.db.WithContext(ctx).
		Select("password").
		Where("id = ?", adminID).
		First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return user.Password, true, nil
}

// tooManyRequests 返回携带 Retry-After 的限流错误；Retry-After 取该 key 的剩余 TTL，
// 至少 1 秒，TTL 不可用时退回整个窗口。
func (s *Service) tooManyRequests(ctx context.Context, key string) error {
	retryAfter := UnlockRateLimitWindow
	if ttl, err := s.limiter.TTL(ctx, key); err == nil && ttl > 0 {
		retryAfter = ttl
	}
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	return &auth.RateLimitError{RetryAfter: retryAfter}
}

// failClosed 在限流后端不可用时返回 429（而非 500），Retry-After 取整个窗口。
func (s *Service) failClosed() error {
	return &auth.RateLimitError{RetryAfter: UnlockRateLimitWindow}
}

// unlockRateLimitKey 是锁屏解锁限流 key（对齐 v11 AdminUnlockService::RATE_DOMAIN
// = admin_unlock_password，按管理员 id 计数）。
func unlockRateLimitKey(adminID uint) string {
	return "ratelimit:admin_unlock_password:id:" + strconv.FormatUint(uint64(adminID), 10)
}

// dummyPasswordHash 是账号不存在时用来做 bcrypt 校验的固定假哈希，内容与真实
// 账号无关（对齐 v11 登录的时序侧信道防护）。
var dummyPasswordHash = func() string {
	return utils.BcryptHash("maccmsgo-admin-unlock-dummy-password")
}()
