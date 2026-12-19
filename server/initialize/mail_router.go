// Package initialize 的邮件公开退订端点接线。
//
// mountMailRouter 把 D12 的公开退订端点 GET /api/mail/unsubscribe 装配到公共
// 路由组：mail.Service（真实 GORM msgstore.MailStore + fail-closed 空配置）。
// 生产 mail 配置（driver/host/secret 等）尚未接线——emptyMailConfig 返回零值
// Config，因此 UnsubscribeSecret 为空，公开退订端点对任意令牌 fail-closed 返回
// mail_unsubscribe_token_invalid（P0 越权清零：空 HMAC 密钥绝不自签通过）。
// 管理员日志端点 /admin/mail-logs 属管理面，留待 Casbin 接线后一并挂载。
package initialize

import (
	"context"

	mailapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/notify/mail"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/msgstore"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// emptyMailConfig is the fail-closed config source: no mail scope is configured,
// so UnsubscribeSecret stays empty and the public unsubscribe endpoint rejects
// every token (mail_unsubscribe_token_invalid). The real config store wiring is
// the 01 config domain's job.
type emptyMailConfig struct{}

func (emptyMailConfig) MailConfig(_ context.Context) (mail.Config, error) {
	return mail.Config{}, nil
}

// mountMailRouter wires the public mail endpoints. db must be ready or the
// whole group is skipped (fail-closed, never a memory-store stand-in).
func mountMailRouter(publicGroup *gin.RouterGroup, db *gorm.DB) {
	if db == nil {
		global.GVA_LOG.Error("mail router: database not ready, /api/mail/unsubscribe not mounted")
		return
	}
	svc := mail.New(msgstore.NewMailStore(db), emptyMailConfig{})
	api := mailapi.NewApi(mailapi.Deps{Unsubscribe: svc})
	mailapi.InitMailRouter(publicGroup, api)
}
