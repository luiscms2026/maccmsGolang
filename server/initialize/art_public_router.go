// Package initialize 的 ART01 文章公开密码验证端点接线。
//
// mountArtPasswordRouter 把 POST /api/arts/:id/password（v11
// app/api/controller/Art.php:94-108）装配到公共路由组：读 art.pwd、恒定时间
// 比对、按成员 u:{id}/游客 ip:{ip} 写 Valkey 解锁证据，内部页监听器的
// pagewire/art.PasswordUnlock 用同一键复查。db 与 Valkey 必须就绪，否则整组
// 跳过（fail-closed，密码文章恒 locked）。
package initialize

import (
	artspublic "github.com/flipped-aurora/gin-vue-admin/server/api/v1/public/arts"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func mountArtPasswordRouter(publicGroup *gin.RouterGroup, db *gorm.DB) {
	if db == nil || global.GVA_REDIS == nil {
		global.GVA_LOG.Error("art password router: database or valkey not ready, /api/arts/:id/password not mounted")
		return
	}
	authSvc := auth.New(
		auth.NewGormStore(db),
		auth.NewTokenStoreAdapter(tokens.NewValkeyStoreFromRedis(global.GVA_REDIS, "cmsai:")),
		nil,
		auth.Deps{},
	)
	artspublic.Mount(publicGroup.Group("/api"), db, global.GVA_REDIS, authSvc, "")
}
