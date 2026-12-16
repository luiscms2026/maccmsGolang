// Package auth is the HTTP adapter for the D01 admin-auth slice
// (docs/reference/domains/01-admin.md A1/A3/A4):
//
//   - POST /admin/auth/login   —— 免鉴权，复用 auth.Service.Login（200 token/
//     expires_in=7200、401 invalid_credentials、422 validation_failed/
//     captcha_invalid、429 too_many_requests + Retry-After）。
//   - POST /admin/auth/logout  —— 挂 AdminAuth，黑名单当前 token。
//   - GET  /admin/auth/me      —— 挂 AdminAuth，返回 id/name/auth/lang 白名单
//     （不回显口令）。
//   - PUT  /admin/auth/password—— 挂 AdminAuth、不挂权限点，自改密：复用
//     identity.ChangePassword，外加按 admin_id 固定窗口 15 分钟 5 次限流
//     （成功改密不清零）与 PasswordPolicy 强度校验。
//
// 本包只提供服务方法并暴露 InitAuthRouter 供挂载，不注册进全局路由、不改
// 公共接线（router/middleware/api）；生产挂载（登录挂公共组、其余挂
// JWTAuth-only 组、真实 Valkey/JWT 密钥注入）由整合人完成，与
// service/cmsadmin/auth、service/cmsadmin/identity 各服务切片的分工一致。
package auth

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	authsvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/auth"
)

// 自改密固定窗口限流口径，对齐 v11 AdminAuthService 的
// OLD_PASSWORD_RATE_LIMIT_WINDOW / OLD_PASSWORD_RATE_LIMIT_MAX
// （成功改密不清零；无论校验成功与否都计数）。
const (
	// PasswordRateLimitWindow 是自改密固定窗口（15 分钟）。
	PasswordRateLimitWindow = 900 * time.Second
	// PasswordRateLimitMax 是窗口内最大尝试次数（第 6 次起 429）。
	PasswordRateLimitMax = 5
)

// passwordRateLimitKey 是自改密限流 key（v11 oldPasswordRateLimitKey）。
func passwordRateLimitKey(adminID uint) string {
	return "ratelimit:admin_change_password:id:" + strconv.FormatUint(uint64(adminID), 10)
}

// LoginService 是 auth.Service.Login 的最小切片。*auth.Service 满足本接口。
type LoginService interface {
	Login(ctx context.Context, name, password, ip string, captchaID, captchaCode *string) (*authsvc.LoginResult, error)
}

// IdentityService 是 identity.Service 中本适配器需要的最小切片：
// CheckEnabled（每请求身份门）与 ChangePassword（自改密）。*identity.Service
// 满足本接口。
type IdentityService interface {
	CheckEnabled(ctx context.Context, id uint) error
	ChangePassword(ctx context.Context, id uint, oldPwd, newPwd string) error
}

// PermissionSetResolver 把角色 id 解析为 Casbin 权限集合（供 /me 的 auth 字段
// 反解权限点）。生产接线传入现查 casbin_rule 的实现；测试传入合成实现。
type PermissionSetResolver interface {
	SetOf(ctx context.Context, roleID uint) (*permissions.Set, error)
}

// RateLimiter 是固定窗口限流后端的最小边界（自改密专用）。*auth.MemoryRateLimiter
// 与 *auth.RedisRateLimiter 都满足本接口。
type RateLimiter interface {
	IncrFixedWindow(ctx context.Context, key string, window time.Duration) (int64, error)
	TTL(ctx context.Context, key string) (time.Duration, error)
}

// RevocationCache 是进程内「已撤销 token」缓存（登出时写入，对齐 GVA
// global.BlackCache）。*identity.MapCache / *identity.BlackCache 都满足本接口。
type RevocationCache interface {
	Set(token string)
	Get(token string) bool
}

// AuthApi 是 /admin/auth 的 HTTP 适配器。生产挂载（router/cmsadmin/auth 或
// initialize）注入真实依赖：auth.Service（Valkey 限流 + JWT 签发）、
// identity.Service（反向索引 + 撤销缓存）、casbin_rule 权限解析与权限点目录。
type AuthApi struct {
	db         *gorm.DB
	login      LoginService
	ident      IdentityService
	setSrc     PermissionSetResolver
	catalog    *permissions.Catalog
	revocation RevocationCache
	limiter    RateLimiter
}

// NewAuthApi 构造适配器。login/ident 必填；setSrc/catalog 为 /me 反解 auth
// 所需（nil 时 /me 返回空 auth 或 fail-closed）；revocation 为登出进程缓存
// （nil 时仅落库）；limiter 为自改密限流后端（nil 时自改密 fail-closed）。
func NewAuthApi(db *gorm.DB, login LoginService, ident IdentityService, setSrc PermissionSetResolver, catalog *permissions.Catalog, revocation RevocationCache, limiter RateLimiter) *AuthApi {
	return &AuthApi{
		db:         db,
		login:      login,
		ident:      ident,
		setSrc:     setSrc,
		catalog:    catalog,
		revocation: revocation,
		limiter:    limiter,
	}
}

// InitAuthRouter 挂载 /admin/auth 路由族。登录是免鉴权入口，挂在 publicGroup；
// logout/me/password 要求登录（每请求身份门在本适配器内现查 sys_users.enable），
// 挂在 protectedGroup（调用方保证该组已挂 JWTAuth）。两个 group 均应已带 /admin
// 前缀。生产挂载留整合人。
func InitAuthRouter(publicGroup, protectedGroup *gin.RouterGroup, api *AuthApi) {
	publicGroup.POST("auth/login", api.Login)
	protectedGroup.POST("auth/logout", api.Logout)
	protectedGroup.GET("auth/me", api.Me)
	protectedGroup.PUT("auth/password", api.ChangePassword)
}

// loginInput mirrors v11 Auth::login body keys（name/password 必填，captcha 可选）。
type loginInput struct {
	Name        string  `json:"name"`
	Password    string  `json:"password"`
	CaptchaID   *string `json:"captcha_id"`
	CaptchaCode *string `json:"captcha_code"`
}

// loginDTO is the successful login response（v11 {token, expires_in}）。
type loginDTO struct {
	Token     string `json:"token"`
	ExpiresIn int    `json:"expires_in"`
}

// Login handles POST /admin/auth/login. 入参校验、验证码、限流与签发全部委托
// auth.Service.Login；本层只做 JSON 绑定与错误码/HTTP 状态映射。
func (a *AuthApi) Login(c *gin.Context) {
	var in loginInput
	if err := c.ShouldBindJSON(&in); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	res, err := a.login.Login(c.Request.Context(), in.Name, in.Password, c.ClientIP(), in.CaptchaID, in.CaptchaCode)
	if err != nil {
		a.writeLoginError(c, err)
		return
	}
	response.OkWithData(loginDTO{Token: res.Token, ExpiresIn: res.ExpiresIn}, c)
}

// Logout handles POST /admin/auth/logout: 只失效当前 token，不影响其它设备。
// 当前 token 写入 jwt_blacklists + 进程撤销缓存（对齐 GVA JsonInBlacklist）。
func (a *AuthApi) Logout(c *gin.Context) {
	if _, ok := a.requireEnabled(c); !ok {
		return
	}
	token := utils.GetToken(c)
	if token == "" {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return
	}
	if a.db == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if err := a.db.WithContext(c.Request.Context()).Create(&system.JwtBlacklist{Jwt: token}).Error; err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if a.revocation != nil {
		a.revocation.Set(token)
	}
	response.OkWithData(gin.H{}, c)
}

// meDTO is the whitelisted current-admin view（01-admin.md A3）: 只回显
// id/name/auth/lang，绝不回显口令哈希或其它列。
type meDTO struct {
	ID   uint     `json:"id"`
	Name string   `json:"name"`
	Auth []string `json:"auth"`
	Lang string   `json:"lang"`
}

// Me handles GET /admin/auth/me. 现查 sys_users（对齐 v11 每次现查 status），
// 反解权限点目录得到 v11 风格的 auth 数组；GVA sys_users 无逐管理员界面语言列
// （v11 admin.lang 默认空串=站点默认），故 lang 恒回空串，字段保留以对齐契约。
func (a *AuthApi) Me(c *gin.Context) {
	id, ok := a.requireEnabled(c)
	if !ok {
		return
	}
	if a.db == nil || a.setSrc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	var row struct {
		ID          uint   `gorm:"column:id"`
		Username    string `gorm:"column:username"`
		AuthorityID uint   `gorm:"column:authority_id"`
	}
	if err := a.db.WithContext(c.Request.Context()).
		Model(&system.SysUser{}).
		Select("id", "username", "authority_id").
		Where("id = ?", id).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
			return
		}
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	set, err := a.setSrc.SetOf(c.Request.Context(), row.AuthorityID)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	response.OkWithData(meDTO{ID: row.ID, Name: row.Username, Auth: a.pointsFor(set), Lang: ""}, c)
}

// passwordInput mirrors v11 Auth::updatePassword body keys.
type passwordInput struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

// ChangePassword handles PUT /admin/auth/password（自改密，只要求登录、不挂权限点）。
// 顺序对齐 v11：必填校验 → 固定窗口限流（15min/5次，fail-closed 429）→ 强度校验
// （password_too_weak）→ identity.ChangePassword（旧口令校验 + 同事务旧 token 全量
// 失效）。强度校验先于旧口令校验是本适配器的既有简化（identity.ChangePassword 把
// 旧口令校验、同口令拒绝、写库与 token 失效打包在一个事务内），仅影响「旧口令错且
// 新口令弱」这一组合的错误码（返回 password_too_weak 而非 old_password_incorrect）。
func (a *AuthApi) ChangePassword(c *gin.Context) {
	id, ok := a.requireEnabled(c)
	if !ok {
		return
	}
	var in passwordInput
	if err := c.ShouldBindJSON(&in); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if in.OldPassword == "" || in.NewPassword == "" {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if !a.allowPasswordAttempt(c, id) {
		return
	}
	if !passwordStrong(in.NewPassword) {
		a.writeError(c, http.StatusUnprocessableEntity, "password_too_weak", "密码强度不足")
		return
	}
	if err := a.ident.ChangePassword(c.Request.Context(), id, in.OldPassword, in.NewPassword); err != nil {
		a.writePasswordError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// allowPasswordAttempt 执行自改密固定窗口限流：先 INCR，超限或后端不可用
// （fail-closed）都返回 429 + Retry-After。
func (a *AuthApi) allowPasswordAttempt(c *gin.Context, adminID uint) bool {
	if a.limiter == nil {
		// 无限流后端接线时 fail-closed，拒绝放行（缺依赖安全失败）。
		a.writeRateLimited(c, PasswordRateLimitWindow)
		return false
	}
	key := passwordRateLimitKey(adminID)
	count, err := a.limiter.IncrFixedWindow(c.Request.Context(), key, PasswordRateLimitWindow)
	if err != nil {
		a.writeRateLimited(c, PasswordRateLimitWindow)
		return false
	}
	if count > PasswordRateLimitMax {
		retryAfter := PasswordRateLimitWindow
		if ttl, err := a.limiter.TTL(c.Request.Context(), key); err == nil && ttl > 0 {
			retryAfter = ttl
		}
		a.writeRateLimited(c, retryAfter)
		return false
	}
	return true
}

// pointsFor 把权限集合反解为 v11 风格的 auth 数组：超管通配 ("*","*") 映射为
// ["*"]（与 v11 auth 列一致），普通角色经权限点目录反解为点名字符串数组。
func (a *AuthApi) pointsFor(set *permissions.Set) []string {
	if set == nil {
		return []string{}
	}
	if set.IsWildcard() {
		return []string{"*"}
	}
	if a.catalog == nil {
		return []string{}
	}
	return a.catalog.PointsFor(set)
}

// requireEnabled 是 logout/me/password 共用的每请求身份门：解析 JWT claims 里的
// 管理员 id，经 identity.CheckEnabled 现查 sys_users.enable；缺失身份、已删除或
// 已禁用的管理员返回 401，其它错误返回 500。
func (a *AuthApi) requireEnabled(c *gin.Context) (uint, bool) {
	id := utils.GetUserID(c)
	if id == 0 {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, false
	}
	if a.ident == nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, false
	}
	if err := a.ident.CheckEnabled(c.Request.Context(), id); err != nil {
		switch {
		case errors.Is(err, identity.ErrAdminDisabled), errors.Is(err, identity.ErrUserNotFound):
			a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		default:
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		}
		return 0, false
	}
	return id, true
}

// writeLoginError 把 auth.Service.Login 的哨兵错误映射为 v11 机器码与 HTTP 状态。
func (a *AuthApi) writeLoginError(c *gin.Context, err error) {
	var rle *authsvc.RateLimitError
	switch {
	case errors.As(err, &rle):
		a.writeRateLimited(c, rle.RetryAfter)
	case errors.Is(err, authsvc.ErrValidationFailed):
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case errors.Is(err, authsvc.ErrCaptchaInvalid):
		a.writeError(c, http.StatusUnprocessableEntity, "captcha_invalid", "验证码错误")
	case errors.Is(err, authsvc.ErrInvalidCredentials):
		a.writeError(c, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writePasswordError 把 identity.ChangePassword 的哨兵错误映射为 v11 机器码。
func (a *AuthApi) writePasswordError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, identity.ErrWrongPassword):
		a.writeError(c, http.StatusUnprocessableEntity, "old_password_incorrect", "原密码错误")
	case errors.Is(err, identity.ErrSamePassword):
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case errors.Is(err, identity.ErrWeakPassword):
		a.writeError(c, http.StatusUnprocessableEntity, "password_too_weak", "密码强度不足")
	case errors.Is(err, identity.ErrUserNotFound):
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeRateLimited 输出 429 + Retry-After（秒，至少 1 秒）。
func (a *AuthApi) writeRateLimited(c *gin.Context, retryAfter time.Duration) {
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	c.Header("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
	a.writeError(c, http.StatusTooManyRequests, "too_many_requests", "请求过于频繁")
}

// writeError 输出 GVA code/data/msg 信封（code=7），机器码在 data.error，与
// api/v1/cmsadmin 的其它适配器一致。
func (a *AuthApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// passwordStrong 实现 v11 PasswordPolicy::validate（password_too_weak）：
// 长度 8–72 字节（strlen 口径）且同时包含至少一个字母与至少一个数字。
func passwordStrong(pwd string) bool {
	if len(pwd) < 8 || len(pwd) > 72 {
		return false
	}
	var hasLetter, hasDigit bool
	for i := 0; i < len(pwd); i++ {
		c := pwd[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			hasLetter = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	return hasLetter && hasDigit
}
