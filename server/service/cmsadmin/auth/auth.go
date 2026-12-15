// Package auth implements the D01「管理员登录」service slice on top of GVA's
// existing identity model (system.SysUser / sys_users). It is the minimal
// counterpart of v11 AdminAuthService::login()
// (docs/reference/domains/01-admin.md A1/C 节):
//
//   - 复用 system.SysUser 与 utils.BcryptCheck，不重造密码方案；
//   - 账号维度固定窗口 20 次 / 15 分钟，账号存在按 admin_id、不存在按
//     sha256(小写用户名) 计 key（堵大小写绕过）；登录成功后账号维度整体清零；
//   - IP 维度固定窗口仅计失败：每次尝试先 INCR，成功后原子退还本次 1 次，
//     IP 维度不在登录处直接拒绝（供异常检测使用）；
//   - Valkey 不可用时 fail-closed：限流计数命令失败一律判定为已超限，返回
//     too_many_requests（映射 429）而非 500；
//   - 成功后签发 token 并调用 identity.RecordIssuedToken 登记反向索引，
//     使后续改密能一次性失效该 token。
//
// 本包只提供服务方法，不注册路由、不改公共接线（router/middleware/api），
// 与 identity/superadmin/settings 各包保持一致：HTTP 适配与真实 Valkey/
// JWT 密钥的注入由后续接线方完成。
package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"gorm.io/gorm"
)

const (
	// TokenTTL 是管理员 token 的有效期（秒），对齐 v11 AdminAuthService::TOKEN_TTL。
	TokenTTL = 7200

	// AccountRateLimitWindow 是账号维度固定窗口（15 分钟）。
	AccountRateLimitWindow = 900 * time.Second
	// AccountRateLimitMax 是账号维度窗口内最大尝试次数。
	AccountRateLimitMax = 20
	// IPRateLimitWindow 是 IP 维度固定窗口（15 分钟）。IP 维度仅计失败，
	// 不在登录处直接拒绝。
	IPRateLimitWindow = 900 * time.Second

	// EnableNormal / EnableFrozen 是 GVA sys_users.enable 的值（1 正常 / 2 冻结）。
	EnableNormal = 1
	EnableFrozen = 2
)

// Sentinel errors。ErrTooManyRequests 仅作 errors.Is 匹配用；真正携带
// Retry-After 的是 *RateLimitError。
var (
	ErrInvalidCredentials = errors.New("invalid_credentials")
	ErrValidationFailed   = errors.New("validation_failed")
	ErrCaptchaInvalid     = errors.New("captcha_invalid")
	ErrTooManyRequests    = errors.New("too_many_requests")
)

// RateLimitError 是限流拒绝错误，携带 Retry-After（秒），供 HTTP 适配层映射
// 到 429 + Retry-After 头。errors.Is(err, ErrTooManyRequests) 恒为真。
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string { return ErrTooManyRequests.Error() }

// Unwrap 使 errors.Is(err, ErrTooManyRequests) 命中哨兵错误。
func (e *RateLimitError) Unwrap() error { return ErrTooManyRequests }

// Admin 是登录所需的 sys_users 最小视图。
type Admin struct {
	ID       uint
	Name     string
	Password string
	Enable   int
}

// LoginResult 是成功登录的返回。
type LoginResult struct {
	Token     string
	ExpiresIn int // 秒，恒为 TokenTTL
}

// TokenRecorder 是 identity.RecordIssuedToken 的最小接口。
// *identity.Service 满足本接口。
type TokenRecorder interface {
	RecordIssuedToken(ctx context.Context, userID uint, token string, ttl time.Duration) error
}

// CaptchaVerifier 是可选的图形验证码校验边界。仅当 captchaRequired 为真时被调用。
type CaptchaVerifier interface {
	Verify(ctx context.Context, id, code string) bool
}

// Service 提供管理员登录能力，构造时注入 DB、限流后端、token 签发器与反向索引登记器。
type Service struct {
	db       *gorm.DB
	limiter  RateLimiter
	issuer   TokenIssuer
	recorder TokenRecorder

	captchaRequired bool
	captcha         CaptchaVerifier
}

// New 构造 Service。limiter 为 Valkey 固定窗口限流后端（内存实现见 MemoryRateLimiter，
// 生产用 RedisRateLimiter）；issuer 签发 JWT（见 NewJWTIssuer）；recorder 调用
// identity.RecordIssuedToken 登记反向索引。
func New(db *gorm.DB, limiter RateLimiter, issuer TokenIssuer, recorder TokenRecorder) *Service {
	return &Service{db: db, limiter: limiter, issuer: issuer, recorder: recorder}
}

// SetCaptchaRequirement 配置登录是否要求图形验证码。required 为假时忽略 verifier；
// required 为真且 verifier 为 nil 时，携带验证码的请求也会被拒绝（captcha_invalid）。
func (s *Service) SetCaptchaRequirement(required bool, verifier CaptchaVerifier) {
	s.captchaRequired = required
	s.captcha = verifier
}

// Login 执行管理员登录，对齐 v11 AdminAuthService::login()：
//
//   - 验证码必填时先于账号查询校验；
//   - 先查账号，再按「账号存在 → id、不存在 → sha256(小写用户名)」决定账号维度限流 key；
//   - IP 维度 INCR 与账号维度 INCR 都在口令校验之前完成，Valkey 不可用 fail-closed；
//   - 账号维度超过 20 次 → RateLimitError（429）；
//   - 口令校验先于 enable 判定（时序安全），账号不存在/口令错/冻结统一
//     ErrInvalidCredentials（401）；
//   - 成功后账号维度整体清零、IP 维度原子退还本次 1 次、签发 token 并登记反向索引。
func (s *Service) Login(ctx context.Context, name, password, ip string, captchaID, captchaCode *string) (*LoginResult, error) {
	// 入参校验先于验证码与限流计数，避免畸形请求消耗账号/IP 配额（v11 Auth::login
	// 控制器 validate('name' => 'require|string', 'password' => 'require|string')）。
	if name == "" || password == "" {
		return nil, ErrValidationFailed
	}
	if (captchaID != nil && len(*captchaID) > 64) || (captchaCode != nil && len(*captchaCode) > 20) {
		return nil, ErrValidationFailed
	}
	if s.captchaRequired {
		if captchaID == nil || *captchaID == "" || captchaCode == nil || *captchaCode == "" {
			return nil, ErrCaptchaInvalid
		}
		if s.captcha == nil || !s.captcha.Verify(ctx, *captchaID, *captchaCode) {
			return nil, ErrCaptchaInvalid
		}
	}

	normalizedName := strings.TrimSpace(name)

	admin, err := s.findAdmin(ctx, normalizedName)
	if err != nil {
		return nil, err
	}

	ipKey := ipRateLimitKey(ip)
	accountKey := accountRateLimitKey(normalizedName, admin)

	// IP 维度先占位计数（仅计失败：成功后原子退还本次 1 次）。fail-closed。
	if _, err := s.limiter.IncrFixedWindow(ctx, ipKey, IPRateLimitWindow); err != nil {
		return nil, s.failClosed(ipKey, IPRateLimitWindow)
	}

	// 账号维度固定窗口计数，校验口令之前完成占位判断（堵并发绕过）。
	accountCount, err := s.limiter.IncrFixedWindow(ctx, accountKey, AccountRateLimitWindow)
	if err != nil {
		return nil, s.failClosed(accountKey, AccountRateLimitWindow)
	}
	if accountCount > AccountRateLimitMax {
		return nil, s.tooManyRequests(ctx, accountKey)
	}

	// 时序安全：无论账号是否存在都真实跑一次 bcrypt 校验（不存在时对固定假哈希），
	// 且先校验口令、后判 enable。
	passwordValid := s.verifyPassword(password, admin)
	if admin == nil || !passwordValid || admin.Enable != EnableNormal {
		return nil, ErrInvalidCredentials
	}

	// 成功：账号维度整体清零（本账号自己的计数，不影响其他账号）。
	// 任一限流后端命令失败都按 fail-closed 返回 429，不签发 token（避免 Valkey
	// 在登录中途不可用时冒泡成 500）。
	if err := s.limiter.Delete(ctx, accountKey); err != nil {
		return nil, s.failClosed(accountKey, AccountRateLimitWindow)
	}
	// IP 维度只原子退还本次占用的 1 次计数（不改 TTL、不因退还创建 key）。
	if err := s.limiter.Refund(ctx, ipKey); err != nil {
		return nil, s.failClosed(ipKey, IPRateLimitWindow)
	}

	token, expiresIn, err := s.issuer.Issue(ctx, admin.ID, admin.Name)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("auth: issuer returned empty token")
	}
	if err := s.recorder.RecordIssuedToken(ctx, admin.ID, token, expiresIn); err != nil {
		return nil, err
	}

	return &LoginResult{Token: token, ExpiresIn: int(expiresIn / time.Second)}, nil
}

// findAdmin 按用户名查 sys_users（GVA 软删除语义：deleted_at IS NULL）。
func (s *Service) findAdmin(ctx context.Context, name string) (*Admin, error) {
	var user system.SysUser
	err := s.db.WithContext(ctx).
		Select("id", "username", "password", "enable").
		Where("username = ?", name).
		First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Admin{
		ID:       user.ID,
		Name:     user.Username,
		Password: user.Password,
		Enable:   user.Enable,
	}, nil
}

// verifyPassword 校验口令；admin 为 nil 时对固定假哈希校验（时序对齐）。
func (s *Service) verifyPassword(password string, admin *Admin) bool {
	hash := dummyPasswordHash
	if admin != nil {
		hash = admin.Password
	}
	return utils.BcryptCheck(password, hash)
}

// tooManyRequests 返回携带 Retry-After 的限流错误；Retry-After 取该 key 的剩余 TTL，
// 至少 1 秒，TTL 不可用时退回整个窗口。
func (s *Service) tooManyRequests(ctx context.Context, key string) error {
	retryAfter := AccountRateLimitWindow
	if ttl, err := s.limiter.TTL(ctx, key); err == nil && ttl > 0 {
		retryAfter = ttl
	}
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	return &RateLimitError{RetryAfter: retryAfter}
}

// failClosed 在限流后端不可用时返回 429（而非 500），Retry-After 取整个窗口。
func (s *Service) failClosed(key string, window time.Duration) error {
	return &RateLimitError{RetryAfter: window}
}

// dummyPasswordHash 是账号不存在时用来做 bcrypt 校验的固定假哈希，内容与真实
// 账号无关（对齐 v11 AdminAuthService::DUMMY_PASSWORD_HASH 的时序侧信道防护）。
var dummyPasswordHash = func() string {
	return utils.BcryptHash("maccmsgo-admin-dummy-password")
}()

// ipRateLimitKey 是 IP 维度限流 key（对齐 v11 ratelimit:admin_login:ip:<ip>）。
func ipRateLimitKey(ip string) string {
	return "ratelimit:admin_login:ip:" + ip
}

// accountRateLimitKey 是账号维度限流 key：账号存在按 admin_id，不存在按
// sha256(小写用户名)。
func accountRateLimitKey(normalizedName string, admin *Admin) string {
	if admin != nil {
		return "ratelimit:admin_login:account:id:" + strconv.FormatUint(uint64(admin.ID), 10)
	}
	sum := sha256.Sum256([]byte(strings.ToLower(normalizedName)))
	return "ratelimit:admin_login:account:" + hex.EncodeToString(sum[:])
}
