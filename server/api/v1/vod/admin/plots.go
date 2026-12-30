package admin

import (
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/plot"
	"github.com/gin-gonic/gin"
	"net/http"
)

func (api *VodAdminApi) RegisterPlots(group *gin.RouterGroup, writer *entity.VodService) {
	group.PUT("vods/:id/plots", func(request *gin.Context) {
		if !api.authorized(request, permissions.Action{Path: "/admin/vods/:id/plots", Method: http.MethodPut}) {
			return
		}
		id, ok := api.pathID(request)
		if !ok {
			return
		}
		body, ok := api.bindRawMap(request)
		if !ok {
			return
		}
		if len(body) != 1 || body["plots"] == nil {
			api.writeError(request, 422, "validation_failed", "剧情格式错误")
			return
		}
		if err := writer.ReplacePlots(request.Request.Context(), id, body["plots"]); err != nil {
			if plot.ValidationCode(err) != "" {
				api.writeError(request, 422, "validation_failed", "剧情格式错误")
				return
			}
			api.writeServiceError(request, err)
			return
		}
		response.OkWithData(gin.H{"id": id}, request)
	})
}
