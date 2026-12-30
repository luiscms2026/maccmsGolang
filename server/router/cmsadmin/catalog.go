package cmsadmin

import (
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/user-records"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/live"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	memberadmin "github.com/flipped-aurora/gin-vue-admin/server/service/member/admin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/couponadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
)

func AdminCatalog() *permissions.Catalog {
	base, err := permissions.DefaultCatalog()
	if err != nil {
		panic(err)
	}
	points := memberadmin.PermissionPoints()
	points = append(points, userrecords.PermissionPoints()...)
	points = append(points, live.PermissionPoints()...)
	points = append(points, couponadmin.PermissionPoints()...)
	points = append(points, milestone.PermissionPoints()...)
	for index := range points {
		points[index].Menu = "cmsadmin"
	}
	add := func(group, name string, actions ...permissions.Action) {
		points = append(points, permissions.Point{Group: group, Name: name, Menu: "cmsadmin", Actions: actions})
	}
	action := func(method, path string) permissions.Action {
		return permissions.Action{Path: "/admin/" + path, Method: method}
	}
	for _, entity := range []string{"art", "role", "topic", "website", "manga"} {
		path := entity + "s"
		add("content", entity+".read", action("GET", path), action("GET", path+"/:id"))
		add("content", entity+".create", action("POST", path))
		add("content", entity+".update", action("PUT", path+"/:id"), action("POST", path+"/recycle"), action("POST", path+"/restore"), permissions.ContentBatchAction(path))
		deletes := []permissions.Action{action("DELETE", path)}
		if entity == "website" {
			deletes = append(deletes, action("POST", path+"/repeat/delete"))
		}
		add("content", entity+".delete", deletes...)
	}
	add("content", "vod.read", action("GET", "vods"), action("GET", "vods/:id"), action("GET", "vods/posters"))
	add("content", "vod.create", action("POST", "vods"))
	add("content", "vod.update", action("PUT", "vods/:id"), action("POST", "vods/recycle"), action("POST", "vods/restore"), permissions.ContentBatchAction("vods"), action("POST", "vods/replace-flag"))
	add("content", "vod.delete", action("DELETE", "vods"), action("POST", "vods/dedupe"))
	add("social", "share.read", action("GET", "share-logs"))
	add("social", "share.delete", action("DELETE", "share-logs"))
	add("content", "playfail.read", action("GET", "play-fails"))
	add("content", "playfail.update", action("DELETE", "play-fails"), action("PUT", "play-fails/:id/status"), action("POST", "play-fails/cleanup"), action("POST", "play-fails/clear"))
	add("search", "search_log.read", action("GET", "search-logs"))
	add("search", "search_log.refresh", action("POST", "search-logs/refresh-hot"))
	add("notify", "notify.read", action("GET", "notifications"))
	add("notify", "notify.create", action("POST", "notifications"))
	add("notify", "notify.update", action("PATCH", "notifications/:id"))
	add("notify", "notify.delete", action("DELETE", "notifications"), action("DELETE", "notifications/:id"))
	add("content", "tag.read", action("GET", "tags"))
	add("content", "tag.create", action("POST", "tags"))
	add("content", "tag.update", action("PUT", "tags/:id"))
	add("content", "tag.delete", action("DELETE", "tags"))
	add("trade", "card.read", action("GET", "cards"), action("GET", "cards/export"))
	add("trade", "card.manage", action("POST", "cards/batch"))
	add("trade", "card.delete", action("DELETE", "cards"))
	add("trade", "order.read", action("GET", "orders"), action("GET", "orders/:id"))
	add("trade", "order.delete", action("DELETE", "orders"))
	add("trade", "mall.read", action("GET", "mall/goods"))
	add("trade", "mall.create", action("POST", "mall/goods"))
	add("trade", "mall.update", action("PUT", "mall/goods/:id"))
	add("trade", "mall.delete", action("DELETE", "mall/goods"), action("DELETE", "mall/goods/:id"))
	add("trade", "mall.order.read", action("GET", "mall/orders"))
	add("trade", "mall.order.manage", action("POST", "mall/orders/:id/complete"))
	catalog, err := base.WithPoints(points...)
	if err != nil {
		panic(err)
	}
	return catalog
}
