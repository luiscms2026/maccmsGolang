package moderation

import (
	"encoding/json"
	"errors"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/social/moderation"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type Actor interface {
	Resolve(*gin.Context) (uint, *permissions.Set, error)
}

func fail(request *gin.Context, status int, code string) {
	request.AbortWithStatusJSON(status, response.Response{Code: response.ERROR, Data: gin.H{"error": code}, Msg: http.StatusText(status)})
}
func finish(request *gin.Context, data any, err error) {
	switch {
	case err == nil:
		response.OkWithData(data, request)
	case errors.Is(err, moderation.ErrInvalid):
		fail(request, 422, "validation_failed")
	case errors.Is(err, gorm.ErrRecordNotFound):
		fail(request, 404, "not_found")
	default:
		fail(request, 500, "internal_error")
	}
}
func register(group *gin.RouterGroup, actor Actor, method, path string, handler gin.HandlerFunc) {
	group.Handle(method, path, func(request *gin.Context) {
		id, set, err := actor.Resolve(request)
		if err != nil {
			fail(request, 500, "internal_error")
			return
		}
		if id == 0 || set == nil || !set.Allows(permissions.Action{Method: method, Path: "/admin/" + path}) {
			fail(request, 403, "forbidden")
			return
		}
		handler(request)
	})
}
func read(request *gin.Context, out any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(request.Writer, request.Request.Body, 65536))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	return decoder.Decode(out) == nil && decoder.Decode(new(any)) == io.EOF
}
func Mount(group *gin.RouterGroup, actor Actor, db *gorm.DB, cache redis.UniversalClient) {
	var counter *buffer.CounterBuffer
	if cache != nil {
		counter = buffer.NewCounterBuffer(bufferflush.DefaultRegistry(), cache, "")
	}
	comments := moderation.Comments(db, counter, cache)
	for resource, service := range map[string]*moderation.Service{"comments": comments, "danmaku": moderation.Danmaku(db)} {
		register(group, actor, "GET", resource, func(request *gin.Context) {
			page, limit := int64(1), int64(20)
			filters := map[string]int64{}
			keyword := ""
			for key, values := range request.Request.URL.Query() {
				if len(values) != 1 || key == "id" {
					fail(request, 422, "validation_failed")
					return
				}
				if key == "keyword" {
					keyword = strings.TrimSpace(values[0])
					continue
				}
				value, err := strconv.ParseUint(values[0], 10, 32)
				if err != nil {
					fail(request, 422, "validation_failed")
					return
				}
				switch key {
				case "page":
					page = int64(value)
				case "per_page":
					limit = int64(value)
				default:
					filters[key] = int64(value)
				}
			}
			if page < 1 || page > 100000 || limit < 1 || limit > 100 {
				fail(request, 422, "validation_failed")
				return
			}
			data, err := service.List(request.Request.Context(), filters, keyword, page, limit)
			finish(request, data, err)
		})
		for _, operation := range []string{"audit", "block", "delete"} {
			method, path := "POST", resource+"/"+operation
			if operation == "delete" {
				method, path = "DELETE", resource
			}
			register(group, actor, method, path, func(request *gin.Context) {
				var body map[string]json.RawMessage
				var ids []int64
				var all bool
				if !read(request, &body) || len(body) != 1 || json.Unmarshal(body["ids"], &ids) != nil && (operation != "delete" || json.Unmarshal(body["all"], &all) != nil || !all) {
					fail(request, 422, "validation_failed")
					return
				}
				for _, id := range ids {
					if id <= 0 {
						fail(request, 422, "validation_failed")
						return
					}
				}
				count, err := service.Change(request.Request.Context(), ids, operation, all)
				key := "updated"
				if operation == "delete" {
					key = "deleted"
				}
				finish(request, gin.H{key: count}, err)
			})
		}
	}
	for _, method := range []string{"GET", "PUT"} {
		register(group, actor, method, "comments/:id", func(request *gin.Context) {
			id, err := strconv.ParseInt(request.Param("id"), 10, 64)
			if err != nil || id <= 0 {
				fail(request, 422, "validation_failed")
				return
			}
			if method == "GET" {
				data, err := comments.Detail(request.Request.Context(), id)
				finish(request, data, err)
				return
			}
			var body map[string]any
			if !read(request, &body) {
				fail(request, 422, "validation_failed")
				return
			}
			for key, value := range body {
				if number, ok := value.(json.Number); ok {
					parsed, err := number.Int64()
					if err != nil {
						fail(request, 422, "validation_failed")
						return
					}
					body[key] = parsed
				}
			}
			data, err := comments.Edit(request.Request.Context(), id, body)
			finish(request, data, err)
		})
	}
}
