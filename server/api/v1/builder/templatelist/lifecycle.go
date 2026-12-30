package templatelist

import (
	"errors"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	templates "github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatelist"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (api *TemplateListApi) RegisterLifecycle(group *gin.RouterGroup, service *templates.Service, db *gorm.DB) {
	for method, path := range map[string]string{"DELETE": "templates/:dir", "POST": "templates/:dir/restore-builtin"} {
		group.Handle(method, path, func(request *gin.Context) {
			if _, _, ok := api.authorized(request, permissions.Action{Method: method, Path: "/admin/" + path}); !ok {
				return
			}
			if len(request.Request.URL.Query()) != 0 || request.Request.ContentLength != 0 {
				api.writeError(request, 422, "validation_failed", "不接受额外参数")
				return
			}
			dir := request.Param("dir")
			count, err := service.Remove(request.Request.Context(), db, dir, method == "POST")
			switch {
			case err == nil:
				response.OkWithData(gin.H{"dir": dir, "deleted_objects": count}, request)
			case errors.Is(err, templates.ErrInvalidPack), errors.Is(err, templates.ErrNotBuiltin), errors.Is(err, templates.ErrBuiltin), errors.Is(err, templates.ErrEmpty), errors.Is(err, templates.ErrInUse):
				api.writeError(request, 422, err.Error(), "当前主题包不能执行此操作")
			default:
				api.writeError(request, 500, "internal_error", "主题包操作失败")
			}
		})
	}
}
