// Package initialize 的签到前端端点接线。
//
// mountSignRouter 把 D18 的每日签到三端点（POST /api/sign/checkin、
// GET /api/sign/info、POST /api/sign/milestones/:id/claim）装配到公共路由组：
//
//   - 会员身份：auth.Service（真实 GORM Store + Valkey token store）每请求现解
//     会员 bearer token（member auth 与管理员 JWT 是两套独立身份），nil/过期/禁用
//     会员映射 401；memberResolver 把 auth.Service.ResolveUser 适配到
//     signapi.UserResolver。
//   - 存储：sign.NewService(sign.NewGormStore(db))、milestone.NewService(
//     milestone.NewGormClaimStore(db, ledger.NewGormStore(db)))——签到/里程碑读写在
//     真实 sign_log/sign_milestone/sign_milestone_log 表，里程碑领取与积分账本在
//     同一事务（GormClaimStore.RecordClaim）。
//
// db 或 Valkey 未就绪时 fail-closed：整组 /api/sign 不挂载，绝不带内存替身冒充生产。
package initialize

import (
	"strings"

	signapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/points/sign"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	memberauth "github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
	signsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/sign"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// memberResolver adapts member auth to the sign handler's UserResolver: it
// extracts the bearer token and resolves the member via auth.Service, so an
// absent/expired/banned member yields (0, false) → 401 in the adapter.
type memberResolver struct{ authSvc *memberauth.Service }

func (r memberResolver) ResolveUser(c *gin.Context) (int64, bool) {
	user, err := r.authSvc.ResolveUser(c.Request.Context(), bearerToken(c))
	if err != nil || user == nil {
		return 0, false
	}
	return int64(user.ID), true
}

// bearerToken extracts the Bearer token from the Authorization header. It is
// the member-auth analogue of v11 UserAuthService::token parsing.
func bearerToken(c *gin.Context) string {
	h := c.GetHeader("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return h[7:]
	}
	return ""
}

// mountSignRouter wires the frontend daily sign-in endpoints. It is called from
// initBizRouter on the public (/api) group; db and the shared Valkey must both
// be ready or the whole group is skipped (fail-closed).
func mountSignRouter(publicGroup *gin.RouterGroup, db *gorm.DB) {
	if db == nil || global.GVA_REDIS == nil {
		global.GVA_LOG.Error("sign router: database or valkey not ready, /api/sign not mounted")
		return
	}
	authSvc := memberauth.New(
		memberauth.NewGormStore(db),
		memberauth.NewTokenStoreAdapter(tokens.NewValkeyStoreFromRedis(global.GVA_REDIS, "cmsai:")),
		nil,
		memberauth.Deps{},
	)
	checkin := signsvc.NewService(signsvc.NewGormStore(db))
	claim := milestone.NewService(milestone.NewGormClaimStore(db, ledger.NewGormStore(db)))
	api := signapi.NewApi(checkin, claim, memberResolver{authSvc: authSvc})
	signapi.InitSignRouter(publicGroup, api)
	mountPageActions(publicGroup.Group("/api"), db)
}
