package initialize

import (
	classapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/classes"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/types"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/classes"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tree"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/typebatch"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/typedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/typeextend"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func mountClassification(group *gin.RouterGroup, db *gorm.DB, actor bizClaimsActor, inv actorWriteInvalidator) {
	classapi.InitClassesRouter(group.Group("", inv.afterWrite("class")), classapi.NewClassesApi(classes.New(classes.GormStore{DB: db}), actor))
	api := types.NewTypesApi(taxonomy.NewAdmin(db), tree.New(typebatch.TreeStore{DB: db}), typebatch.New(typebatch.BatchStore{DB: db}, typebatch.WithPinyin(taxonomy.DefaultPinyin)), typedupe.New(typedupe.GormStore{DB: db}), typeextend.New(typebatch.ExtendStore{DB: db}), i18n.New(typebatch.TranslationStore{DB: db}), actor)
	types.InitTypesRouter(group.Group("", inv.afterWrite("type")), api)
}
