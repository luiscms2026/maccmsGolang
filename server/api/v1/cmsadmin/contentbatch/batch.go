package contentbatch

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

type Authorize func(*gin.Context, permissions.Action) bool

func Register(group *gin.RouterGroup, module string, authorize Authorize, handle gin.HandlerFunc) {
	action := permissions.ContentBatchAction(module)
	group.Handle(action.Method, strings.TrimPrefix(action.Path, "/admin/"), func(request *gin.Context) {
		if authorize(request, action) {
			handle(request)
		}
	})
}

type Apply func(context.Context, []int32, map[string]any) (content.BatchResult, error)

func IDsAndSet(apply Apply, invalid func(*gin.Context), fail func(*gin.Context, error)) gin.HandlerFunc {
	return func(request *gin.Context) {
		decoder := json.NewDecoder(http.MaxBytesReader(request.Writer, request.Request.Body, 64<<10))
		decoder.UseNumber()
		var body map[string]any
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body) != 2 {
			invalid(request)
			return
		}
		raw, _ := body["ids"].([]any)
		set, _ := body["set"].(map[string]any)
		if len(raw) == 0 || len(raw) > 1000 || len(set) == 0 {
			invalid(request)
			return
		}
		ids := make([]int32, len(raw))
		for index, item := range raw {
			id, ok := content.BatchUint(item, 1<<31-1)
			if !ok || id == 0 {
				invalid(request)
				return
			}
			ids[index] = int32(id)
		}
		result, err := apply(request.Request.Context(), ids, set)
		if err != nil {
			fail(request, err)
			return
		}
		response.OkWithData(result, request)
	}
}
