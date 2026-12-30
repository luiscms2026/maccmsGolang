package initialize

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/contentbatch"
	vodapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/vod/admin"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/batchapply"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/dedupestore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/query"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/querystore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/replaceflag"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func mountVodAdmin(group *gin.RouterGroup, db *gorm.DB, actor bizClaimsActor, inv actorWriteInvalidator) {
	writer := entity.New(db, entity.PostCommit{
		SyncIndex: func(ctx context.Context, mid string, id uint32) {
			inv.SyncMeili(ctx, 1, []int32{int32(id)})
		},
	})
	api := vodapi.NewVodAdminApi(writer, batchapply.New(db), query.New(querystore.NewGormStore(db)),
		replaceflag.New(db, replaceflag.PostCommit{}), dedupe.New(dedupestore.NewGormStore(db)), actor)
	video := group.Group("", inv.afterWrite("vod"))
	vodapi.InitAdminVodRouter(video, api)
	api.RegisterPlots(video, writer)
	contentbatch.RegisterSheet(video, "vod", db, actor, inv, func(ctx context.Context, row content.SheetRow) error {
		typeID := uint16(row.TypeID)
		_, err := writer.Create(ctx, entity.VodInput{Name: &row.Name, TypeID: &typeID})
		return err
	})
}

func (inv actorWriteInvalidator) afterWrite(domain string) gin.HandlerFunc {
	return func(request *gin.Context) {
		request.Next()
		if request.Request.Method == http.MethodGet || request.Writer.Status()/100 != 2 || inv.cache == nil {
			return
		}
		ctx := request.Request.Context()
		bumpErr := inv.BumpDomain(ctx, domain)
		_, domainErr := inv.cache.InvalidateDomain(ctx, domain)
		if err := errors.Join(bumpErr, domainErr, inv.cache.InvalidateHome(ctx)); err != nil {
			global.GVA_LOG.Error("content cache invalidation failed", zap.String("domain", domain), zap.Error(err))
		}
	}
}
