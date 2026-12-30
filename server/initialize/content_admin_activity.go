package initialize

import (
	"context"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/sharelog"
	playapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/vod/playfailadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/router/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/social/share"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playfailadmin"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type playbackGrantKey struct{}

type playbackGrant struct {
	adminID int64
	point   playfailadmin.Permission
}

type playbackAccess struct{}

func (playbackAccess) ResolveAdminID(request *gin.Context) (int64, error) {
	grant, ok := request.Request.Context().Value(playbackGrantKey{}).(playbackGrant)
	if !ok {
		return 0, errNoBizIdentity
	}
	return grant.adminID, nil
}

func (playbackAccess) Assert(ctx context.Context, adminID int64, point playfailadmin.Permission) error {
	grant, ok := ctx.Value(playbackGrantKey{}).(playbackGrant)
	if !ok || grant.adminID != adminID || grant.point != point {
		return playfailadmin.ErrForbidden
	}
	return nil
}

func mountActivityAdmin(group *gin.RouterGroup, db *gorm.DB, actor bizClaimsActor) {
	sharelog.InitShareLogRouter(group, sharelog.NewApi(share.New(share.NewStore(db), nil), actor))
	points := make(map[permissions.Action]playfailadmin.Permission)
	catalog := cmsadmin.AdminCatalog()
	for _, name := range []playfailadmin.Permission{playfailadmin.PermRead, playfailadmin.PermUpdate} {
		point, _ := catalog.Point(string(name))
		for _, action := range point.Actions {
			points[action] = name
		}
	}
	playGroup := group.Group("", func(request *gin.Context) {
		id, grants, err := actor.Resolve(request)
		if err != nil {
			writeBizError(request, http.StatusInternalServerError, "internal_error", "权限查询失败")
			return
		}
		for action, name := range points {
			if action.Method == request.Request.Method && request.FullPath() == group.BasePath()+action.Path[len("/admin"):] && grants.Allows(action) {
				ctx := context.WithValue(request.Request.Context(), playbackGrantKey{}, playbackGrant{int64(id), name})
				request.Request = request.Request.WithContext(ctx)
				request.Next()
				return
			}
		}
		writeBizError(request, http.StatusForbidden, "forbidden", "权限不足")
	})
	service := playfailadmin.New(playfailadmin.NewGormStore(db), playbackAccess{})
	playapi.InitPlayFailAdminRouter(playGroup, playapi.NewApi(service, playbackAccess{}))
}
