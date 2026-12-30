package initialize

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
	"gorm.io/gorm"
)

func oauthSettings(db *gorm.DB) *settings.Service {
	var fields []settings.Field
	for _, provider := range []string{"github", "gitee", "qq", "weixin"} {
		fields = append(fields, settings.Field{Name: provider + "_client_id", Type: settings.TypeString, Default: "", MaxLen: 100}, settings.Field{Name: provider + "_client_secret", Type: settings.TypeString, Default: "", MaxLen: 200, Secret: true})
		if provider == "qq" || provider == "weixin" {
			fields = append(fields, settings.Field{Name: provider + "_status", Type: settings.TypeBool, Default: false})
		}
	}
	return settings.New(settings.NewDefinition(settings.NewScope("oauth", fields...)), settings.NewConfigStore(db))
}
