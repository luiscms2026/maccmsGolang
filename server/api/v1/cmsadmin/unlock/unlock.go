// Package unlock is the HTTP adapter for the D01「锁屏解锁」slice
// (POST /admin/auth/unlock, reference/raw/routes.tsv 行 13, trace V05607)：
//
//   - 仅接受 password 单键：请求体出现 password 以外的任何键、password 缺失、
//     非字符串或空串都判 422 validation_failed（对齐 v11 Auth::unlock 的
//     array_diff_key + require|string 语义）；
//   - 复用 service/cmsadmin/unlock.Service.Unlock 的固定窗口限流（15min/10、
//     含成功、成功后不清零）与口令校验，映射其哨兵错误：
//   - 口令错与账号不存在同码 422 admin_unlock_password_incorrect（防探测）；
//   - 入参非法 422 validation_failed；
//   - 超限或限流后端不可用（fail-closed）→ 429 too_many_requests + Retry-After；
//   - 成功返回空对象，绝不回显口令。
//
// 本包只提供服务方法并暴露 InitAuthRouter 供挂载，不注册进全局路由、不改公共
// 接线（router/middleware/api）。生产挂载（把 auth/unlock 挂到已带 /admin 前缀
// 且挂了 JWTAuth 的受保护组，对应 v11 AdminAuth 中间件；每请求身份门/启用态
// 复查由整合人沿 auth 包的 requireEnabled 同口径落实）由整合人完成。
package unlock

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"

	authsvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/auth"
	unlocksvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/unlock"
)

// UnlockService 是 unlock.Service 中本适配器需要的最小切片。*unlock.Service
// 满足本接口。
type UnlockService interface {
	Unlock(ctx context.Context, adminID uint, password string) error
}

// UnlockApi 是 POST /admin/auth/unlock 的 HTTP 适配器。生产挂载注入真实
// unlock.Service（真实 DB + Valkey 固定窗口限流后端，fail-closed）。
type UnlockApi struct {
	svc UnlockService
}

// NewUnlockApi 构造适配器。svc 必填；为 nil 时 Unlock 一律返回 500
// （编程错误，不放行）。
func NewUnlockApi(svc UnlockService) *UnlockApi {
	return &UnlockApi{svc: svc}
}

// InitAuthRouter 挂载 POST /admin/auth/unlock。调用方负责提供已带 /admin 前缀
// 且已挂 JWTAuth 的受保护组（对应 v11 AdminAuth 中间件）；本函数只挂
// auth/unlock 资源路径，与 api/v1/cmsadmin/auth 的 InitAuthRouter 同口径，
// 生产挂载留整合人。
func InitAuthRouter(protectedGroup *gin.RouterGroup, api *UnlockApi) {
	protectedGroup.POST("auth/unlock", api.Unlock)
}

// Unlock handles POST /admin/auth/unlock（锁屏解锁，校验当前管理员口令）。
// 身份取自 JWT claims（utils.GetUserID），缺失返回 401；仅接受 password 单键；
// 委托 unlock.Service.Unlock 校验口令与固定窗口限流，映射其哨兵错误。
func (a *UnlockApi) Unlock(c *gin.Context) {
	adminID := utils.GetUserID(c)
	if adminID == 0 {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return
	}
	password, err := bindPassword(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if a.svc == nil {
		// 无服务切片接线：不放行（缺依赖安全失败）。
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if err := a.svc.Unlock(c.Request.Context(), adminID, password); err != nil {
		a.writeUnlockError(c, err)
		return
	}
	// 成功返回空对象，不回显口令。
	response.OkWithData(gin.H{}, c)
}

// errUnlockInput 表示请求体不符合「仅 password 单键、非空字符串」的契约。
// 具体原因不区分，统一映射 422 validation_failed。
var errUnlockInput = errors.New("unlock: invalid input")

// bindPassword 解析请求体并强制「仅 password 单键 + 非空字符串」（v11
// Auth::unlock 的 array_diff_key($data, ['password'=>true]) 与
// require|string 校验）。任何不符都返回 errUnlockInput。
func bindPassword(c *gin.Context) (string, error) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(c.Request.Body).Decode(&raw); err != nil {
		return "", errUnlockInput
	}
	for k := range raw {
		if k != "password" {
			return "", errUnlockInput
		}
	}
	pw, ok := raw["password"]
	if !ok {
		return "", errUnlockInput
	}
	var s string
	if err := json.Unmarshal(pw, &s); err != nil {
		return "", errUnlockInput
	}
	if s == "" {
		return "", errUnlockInput
	}
	return s, nil
}

// writeUnlockError 把 unlock.Service.Unlock 的哨兵错误映射为 v11 机器码与
// HTTP 状态：*auth.RateLimitError（含 fail-closed）→ 429 + Retry-After；
// ErrPasswordIncorrect → 422 admin_unlock_password_incorrect（口令错与账号
// 不存在同码，防探测）；ErrValidationFailed → 422 validation_failed。
func (a *UnlockApi) writeUnlockError(c *gin.Context, err error) {
	var rle *authsvc.RateLimitError
	switch {
	case errors.As(err, &rle):
		a.writeRateLimited(c, rle.RetryAfter)
	case errors.Is(err, unlocksvc.ErrPasswordIncorrect):
		a.writeError(c, http.StatusUnprocessableEntity, "admin_unlock_password_incorrect", "密码错误")
	case errors.Is(err, unlocksvc.ErrValidationFailed):
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeRateLimited 输出 429 + Retry-After（秒，至少 1 秒）。
func (a *UnlockApi) writeRateLimited(c *gin.Context, retryAfter time.Duration) {
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	c.Header("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
	a.writeError(c, http.StatusTooManyRequests, "too_many_requests", "请求过于频繁")
}

// writeError 输出 GVA code/data/msg 信封（code=7），机器码在 data.error，与
// api/v1/cmsadmin 的其它适配器一致。
func (a *UnlockApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
