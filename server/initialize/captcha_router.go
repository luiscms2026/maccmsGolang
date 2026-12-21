// Package initialize 的 D08 前台图形验证码与验证码墙端点接线。
//
// mountCaptchaRouter 把两个匿名端点 GET /api/captcha（签发一次性图形挑战）与
// POST /api/verify/check（校验答案并签发可复用的 show 通行令牌）装配到公共
// 路由组。它复用 pagewire/actor 的 NewShowCaptchaService（同一 Valkey + 空前缀
// + 出厂默认配置），因此这里签发的 pass token 能被内部页监听器（actorpage
// ShowGate）用同一 Valkey 校验——验证墙的生产闭环（签发 → 兑换 → 校验）才真正
// 连通。Valkey 未就绪时 fail-closed 整组跳过（绝不内存假成功）。
package initialize

import (
	captchaapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/member/captcha"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	actorwire "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/actor"
	"github.com/gin-gonic/gin"
)

// mountCaptchaRouter wires the anonymous captcha endpoints. The v11 contract
// (and the frontend JS) address them at /api/captcha and /api/verify/check, so
// they are mounted under an explicit /api group (the public group's base path
// is the empty router-prefix). It shares the same Valkey + empty prefix as the
// internal page listener's ShowGate captcha (pagewire.New passes prefix ""),
// so a token issued here verifies there.
func mountCaptchaRouter(publicGroup *gin.RouterGroup) {
	if global.GVA_REDIS == nil {
		global.GVA_LOG.Error("captcha router: valkey not ready, /api/captcha and /api/verify/check not mounted")
		return
	}
	svc := actorwire.NewShowCaptchaService(global.GVA_REDIS, "", nil)
	captchaapi.InitRouter(publicGroup.Group("/api"), captchaapi.NewApi(svc))
}
