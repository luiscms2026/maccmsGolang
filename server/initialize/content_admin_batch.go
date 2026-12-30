package initialize

import (
	"context"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/contentbatch"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func mountContentBatches(group *gin.RouterGroup, db *gorm.DB, actor bizClaimsActor, inv content.WriteInvalidator) {
	authorize := func(request *gin.Context, action permissions.Action) bool {
		_, grants, err := actor.Resolve(request)
		if err != nil {
			writeBizError(request, http.StatusInternalServerError, "internal_error", "权限查询失败")
			return false
		}
		if !grants.Allows(action) {
			writeBizError(request, http.StatusForbidden, "forbidden", "权限不足")
			return false
		}
		return true
	}
	invalid := func(request *gin.Context) {
		writeBizError(request, http.StatusUnprocessableEntity, "validation_failed", "批量修改参数无效")
	}
	for _, entity := range []content.Entity{content.Art, content.Manga, content.Role, content.Topic, content.Website} {
		apply := func(ctx context.Context, ids []int32, fields map[string]any) (content.BatchResult, error) {
			return content.ApplyBatch(ctx, db, inv, entity, ids, fields)
		}
		fail := func(request *gin.Context, err error) {
			switch err {
			case content.ErrBatchInvalid:
				invalid(request)
			case content.ErrBatchType:
				writeBizError(request, http.StatusUnprocessableEntity, entity.Name+"_type_invalid", "分类无效")
			default:
				writeBizError(request, http.StatusInternalServerError, "internal_error", "批量修改失败")
			}
		}
		contentbatch.Register(group, entity.Name+"s", authorize, contentbatch.IDsAndSet(apply, invalid, fail))
	}
}
