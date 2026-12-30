package initialize

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func registerFilterTasks(group *gin.RouterGroup, db *gorm.DB, actor bizClaimsActor) *gin.RouterGroup {
	routes := map[string]string{}
	for _, resource := range []string{"art", "manga", "website", "vod"} {
		module := resource + "s"
		routes[group.BasePath()+"/"+module+"/batch"] = resource
		path := module + "/batch-tasks/:id"
		group.GET(path, func(request *gin.Context) {
			_, grants, err := actor.Resolve(request)
			if err != nil || !grants.Allows(permissions.Action{Path: "/admin/" + path, Method: "GET"}) {
				writeBizError(request, 403, "forbidden", "权限不足")
				return
			}
			id, err := strconv.ParseInt(request.Param("id"), 10, 64)
			if err != nil || id <= 0 {
				writeBizError(request, 422, "validation_failed", "任务编号无效")
				return
			}
			var task content.Task
			err = db.WithContext(request.Request.Context()).Where("resource=? AND id=?", resource, id).Take(&task).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				writeBizError(request, 404, "not_found", "任务不存在")
				return
			}
			if err != nil {
				writeBizError(request, 500, "internal_error", "读取任务失败")
				return
			}
			response.OkWithData(task.View(), request)
		})
	}
	return group.Group("", func(request *gin.Context) {
		resource := routes[request.FullPath()]
		if resource == "" || request.Request.Method != "POST" {
			request.Next()
			return
		}
		id, grants, err := actor.Resolve(request)
		if err != nil || !grants.Allows(permissions.ContentBatchAction(resource+"s")) {
			writeBizError(request, 403, "forbidden", "权限不足")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(request.Writer, request.Request.Body, 65536))
		if err != nil {
			writeBizError(request, 422, "validation_failed", "批量请求过大")
			return
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) != nil || fields["filter"] == nil {
			request.Request.Body = io.NopCloser(bytes.NewReader(body))
			request.Next()
			return
		}
		request.Abort()
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		decoder.DisallowUnknownFields()
		var change content.FilterChange
		if decoder.Decode(&change) != nil {
			writeBizError(request, 422, "validation_failed", "批量参数无效")
			return
		}
		if change.Delete && !grants.Allows(permissions.Action{Method: "DELETE", Path: "/admin/" + resource + "s"}) {
			writeBizError(request, 403, "forbidden", "缺少删除权限")
			return
		}
		if !change.DryRun && global.GVA_REDIS == nil {
			writeBizError(request, 503, "queue_unavailable", "批量队列不可用")
			return
		}
		task, err := content.SubmitTask(request.Request.Context(), db, resource, change, id)
		if errors.Is(err, content.ErrBatchInvalid) {
			writeBizError(request, 422, "validation_failed", "筛选或修改参数无效")
			return
		}
		if err != nil {
			writeBizError(request, 500, "internal_error", "任务提交失败")
			return
		}
		if change.DryRun {
			response.OkWithData(gin.H{"matched": task.Matched}, request)
			return
		}
		if err := content.EnqueueTask(request.Request.Context(), global.GVA_REDIS, task.ID); err != nil {
			failure := db.Model(&content.Task{}).Where("id=? AND status=0", task.ID).Updates(map[string]any{"status": 3, "error_message": "队列不可用", "finished_at": time.Now()})
			if failure.Error != nil {
				global.GVA_LOG.Error("content batch enqueue failure not persisted")
			}
			writeBizError(request, 503, "queue_unavailable", "批量队列不可用")
			return
		}
		response.OkWithData(task.View(), request)
	})
}
func StartContentWorker() func() {
	ctx, cancel := context.WithCancel(context.Background())
	start := func() {
		db := global.GVA_DB
		if db == nil || global.GVA_REDIS == nil {
			return
		}
		inv := newContentInvalidator(db)
		go func() {
			timer := time.NewTimer(time.Second)
			defer timer.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
					err := content.ConsumeTask(ctx, db, inv.valkey, inv)
					worked := err == nil
					if err != nil && ctx.Err() == nil {
						global.GVA_LOG.Error("content batch processing failed")
					}
					delay := 2 * time.Second
					if worked {
						delay = 50 * time.Millisecond
					}
					timer.Reset(delay)
				}
			}
		}()
	}
	if global.GVA_DB == nil {
		GetDBReadyNotifier().Subscribe(start)
	} else {
		start()
	}
	return cancel
}
