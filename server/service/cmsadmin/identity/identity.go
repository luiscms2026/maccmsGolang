// Package identity 在 GVA 既有登录链之上，提供后台管理员「改密后旧授权失效」与「禁用后旧身份拒绝」的最小独立适配。
//
// 设计要点（对齐 docs/reference/domains/01-admin.md 与 v11 AdminAuthService.php:291–338、226–236）：
//   - 不重造登录与密码方案：复用 system.SysUser（sys_users）与 utils.BcryptHash/BcryptCheck。
//   - 不修改公共接线：本包只提供服务方法，不改 router/middleware/api，由后续接线方调用。
//   - 「旧授权失效」通过「用户 ID → 已签发 token」反向索引实现：登录成功后 RecordIssuedToken
//     登记 token；改密成功后 InvalidateAllTokens 将索引内全部 token 写入 jwt_blacklists 并加入
//     进程黑名单缓存，再清空索引。反向索引在生产用 Redis Set（对齐 v11 auth:admin:idx:<id>），
//     当前以内存实现作为单机替身（待联调）。
//   - 「禁用后旧身份拒绝」不做主动失效：CheckEnabled 每次现查 sys_users.enable，禁用（enable=2）
//     即拒绝，与 v11「禁用不需主动失效 token，findAdminByToken 每次现查 status」语义一致。
package identity

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"gorm.io/gorm"
)

var (
	// ErrUserNotFound 目标用户不存在。
	ErrUserNotFound = errors.New("用户不存在")
	// ErrWrongPassword 旧密码校验失败。
	ErrWrongPassword = errors.New("原密码错误")
	// ErrSamePassword 新旧密码相同。
	ErrSamePassword = errors.New("新密码不能与旧密码相同")
	// ErrWeakPassword 新密码为空。
	ErrWeakPassword = errors.New("新密码不能为空")
	// ErrEmptyToken token 为空。
	ErrEmptyToken = errors.New("token 不能为空")
	// ErrEmptyUserID userID 为空。
	ErrEmptyUserID = errors.New("userID 不能为空")
	// ErrAdminDisabled 管理员已被禁用（GVA sys_users.enable=2）。
	ErrAdminDisabled = errors.New("管理员已被禁用")
)

// TokenIndex 维护「用户 ID → 已签发 token」反向索引，使改密后能一次性失效该用户全部令牌。
// 生产实现可用 Redis Set（对齐 v11 auth:admin:idx:<id> 的一次性全量失效语义）。
type TokenIndex interface {
	// Add 登记 userID 名下一个新签发 token，ttl 为索引条目存活时间（应与 JWT 有效期一致）。
	Add(ctx context.Context, userID uint, token string, ttl time.Duration) error
	// Members 返回 userID 名下当前全部已登记 token。
	Members(ctx context.Context, userID uint) ([]string, error)
	// Delete 清空 userID 名下全部索引。
	Delete(ctx context.Context, userID uint) error
}

// RevocationCache 是进程内「已撤销 token」缓存（对应 GVA global.BlackCache）。
// 生产可用 global.BlackCache 的薄适配（SetDefault/Get）。
type RevocationCache interface {
	Set(token string)
	Get(token string) bool
}

// Service 提供改密后旧授权失效与禁用后旧身份拒绝的最小能力，构造时注入 DB、反向索引与进程缓存。
type Service struct {
	db    *gorm.DB
	index TokenIndex
	cache RevocationCache
}

// New 构造 Service。
func New(db *gorm.DB, index TokenIndex, cache RevocationCache) *Service {
	return &Service{db: db, index: index, cache: cache}
}

// RecordIssuedToken 登录成功后登记新签发 token，供改密时全量失效。
func (s *Service) RecordIssuedToken(ctx context.Context, userID uint, token string, ttl time.Duration) error {
	if token == "" {
		return ErrEmptyToken
	}
	if userID == 0 {
		return ErrEmptyUserID
	}
	return s.index.Add(ctx, userID, token, ttl)
}

// CheckEnabled 核验 userID 名下用户是否处于启用状态（GVA sys_users.enable：1 正常 / 2 冻结）。
// 这是「管理员禁用后旧身份拒绝」的最小适配：中间件每请求解析 token 后调用，现查 enable，
// 禁用即返回 ErrAdminDisabled，无需主动把旧 token 写入黑名单（对齐 v11 每次现查 status 的语义）。
// 返回 nil 表示启用；ErrUserNotFound 表示用户不存在；ErrAdminDisabled 表示已被禁用。
func (s *Service) CheckEnabled(ctx context.Context, userID uint) error {
	if userID == 0 {
		return ErrEmptyUserID
	}
	var user system.SysUser
	if err := s.db.WithContext(ctx).Select("id", "enable").Where("id = ?", userID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUserNotFound
		}
		return err
	}
	if user.Enable != 1 {
		return ErrAdminDisabled
	}
	return nil
}

// IsTokenRevoked 判断 token 是否已撤销：先查进程缓存，未命中再查 jwt_blacklists 并回填缓存。
func (s *Service) IsTokenRevoked(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return true, nil
	}
	if s.cache.Get(token) {
		return true, nil
	}
	var count int64
	if err := s.db.WithContext(ctx).Model(&system.JwtBlacklist{}).Where("jwt = ?", token).Count(&count).Error; err != nil {
		return false, err
	}
	if count > 0 {
		s.cache.Set(token)
		return true, nil
	}
	return false, nil
}

// InvalidateAllTokens 将 userID 名下全部已登记 token 撤销（写入 jwt_blacklists + 进程缓存），
// 成功后清空反向索引。返回本次撤销的 token 数。
func (s *Service) InvalidateAllTokens(ctx context.Context, userID uint) (int, error) {
	tokens, err := s.index.Members(ctx, userID)
	if err != nil {
		return 0, err
	}
	if len(tokens) == 0 {
		return 0, nil
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return blacklistTokens(tx, tokens)
	}); err != nil {
		return 0, err
	}
	for _, token := range tokens {
		s.cache.Set(token)
	}
	// 清空索引：即便失败，token 已入黑名单，安全侧已生效；返回已撤销数量与错误供调用方记录。
	if err := s.index.Delete(ctx, userID); err != nil {
		return len(tokens), err
	}
	return len(tokens), nil
}

// blacklistTokens writes all tokens into GVA's jwt_blacklists inside the
// caller's transaction, so a failure rolls back every token as a unit.
func blacklistTokens(tx *gorm.DB, tokens []string) error {
	for _, token := range tokens {
		if err := tx.Create(&system.JwtBlacklist{Jwt: token}).Error; err != nil {
			return err
		}
	}
	return nil
}

// ChangePassword 校验旧密码后写入新密码，并使该用户全部旧 token 失效。
// 密码方案复用 utils.BcryptHash/BcryptCheck；旧密码错误时不做任何改动。
func (s *Service) ChangePassword(ctx context.Context, userID uint, oldPwd, newPwd string) error {
	if newPwd == "" {
		return ErrWeakPassword
	}
	if oldPwd == newPwd {
		return ErrSamePassword
	}
	tokens, err := s.index.Members(ctx, userID)
	if err != nil {
		return err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user system.SysUser
		if err := tx.Select("id", "password").Where("id = ?", userID).First(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrUserNotFound
			}
			return err
		}
		if !utils.BcryptCheck(oldPwd, user.Password) {
			return ErrWrongPassword
		}
		if err := tx.Model(&user).Update("password", utils.BcryptHash(newPwd)).Error; err != nil {
			return err
		}
		// 密码更新与旧 token 入黑名单同一事务：任一失败都整体回滚，避免
		// 出现“密码已改但旧授权仍有效”的半完成状态。
		return blacklistTokens(tx, tokens)
	})
	if err != nil {
		return err
	}
	for _, token := range tokens {
		s.cache.Set(token)
	}
	if err := s.index.Delete(ctx, userID); err != nil {
		return err
	}
	return nil
}
