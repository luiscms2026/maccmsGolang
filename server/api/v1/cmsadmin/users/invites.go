package users

import (
	"errors"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	memberadmin "github.com/flipped-aurora/gin-vue-admin/server/service/member/admin"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"strconv"
	"unicode/utf8"
)

func MountMembership(group *gin.RouterGroup, db *gorm.DB, actor ActorResolver, assigner memberadmin.InviteCodeAssigner) {
	api := NewUsersApi(nil, actor)
	stats := memberadmin.InviteStats{DB: db}
	for _, path := range []string{"users/invites", "users/:id/reward", "users/oauth-bindings"} {
		group.GET(path, func(request *gin.Context) {
			if !api.authorized(request, permissions.Action{Path: "/admin/" + path, Method: "GET"}) {
				return
			}
			page, limit, level := 1, 20, 0
			keyword := ""
			var id uint64
			if path == "users/:id/reward" {
				parsed, err := strconv.ParseUint(request.Param("id"), 10, 32)
				if err != nil || parsed == 0 {
					api.invalid(request)
					return
				}
				id = parsed
			}
			for key, values := range request.Request.URL.Query() {
				if len(values) != 1 {
					api.invalid(request)
					return
				}
				if key == "wd" {
					keyword = values[0]
					if utf8.RuneCountInString(keyword) > 100 {
						api.invalid(request)
						return
					}
					continue
				}
				number, err := strconv.Atoi(values[0])
				if err != nil || number < 1 {
					api.invalid(request)
					return
				}
				switch key {
				case "page":
					page = number
				case "per_page":
					limit = number
				case "level":
					if id == 0 || number > 3 {
						api.invalid(request)
						return
					}
					level = number
				default:
					api.invalid(request)
					return
				}
			}
			if page > 100000 || limit > 100 {
				api.invalid(request)
				return
			}
			var data any
			var total int64
			var summary map[string]int64
			var err error
			if path == "users/oauth-bindings" {
				query := db.WithContext(request.Request.Context()).Table("user_oauth AS binding").Joins("JOIN `user` AS member ON member.id=binding.uid")
				if keyword != "" {
					query = query.Where("member.name=?", keyword)
				}
				var rows []map[string]any
				if err = query.Count(&total).Error; err == nil {
					err = query.Select("binding.id,binding.uid,binding.provider,binding.created_at,member.name").Order("binding.id DESC").Limit(limit).Offset((page - 1) * limit).Find(&rows).Error
				}
				data = rows
			} else {
				data, total, summary, err = stats.Page(request.Request.Context(), uint32(id), level, page, limit, keyword)
			}
			if errors.Is(err, gorm.ErrRecordNotFound) {
				api.writeError(request, 404, "not_found", "会员不存在")
				return
			}
			if err != nil {
				api.writeServiceError(request, err)
				return
			}
			response.OkWithData(gin.H{"items": data, "summary": summary, "pagination": gin.H{"page": page, "per_page": limit, "total": total, "total_pages": (total + int64(limit) - 1) / int64(limit)}}, request)
		})
	}
	group.POST("users/invite-codes", func(request *gin.Context) {
		if !api.authorized(request, permissions.Action{Path: "/admin/users/invite-codes", Method: "POST"}) {
			return
		}
		if len(request.Request.URL.Query()) != 0 || request.Request.ContentLength != 0 {
			api.invalid(request)
			return
		}
		count, err := stats.GenerateMissing(request.Request.Context(), assigner)
		if err != nil {
			api.writeServiceError(request, err)
			return
		}
		response.OkWithData(gin.H{"generated": count}, request)
	})
}
