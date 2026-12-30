package cmsadmin

import (
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/user-records"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/live"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	memberadmin "github.com/flipped-aurora/gin-vue-admin/server/service/member/admin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/couponadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
	"strings"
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
		switch points[index].Name {
		case "user.read":
			points[index].Actions = append(points[index].Actions, permissions.Action{Method: "GET", Path: "/admin/users/invites"}, permissions.Action{Method: "GET", Path: "/admin/users/:id/reward"}, permissions.Action{Method: "GET", Path: "/admin/users/oauth-bindings"})
		case "user.manage":
			points[index].Actions = append(points[index].Actions, permissions.Action{Method: "POST", Path: "/admin/users/invite-codes"})
		}
	}
	add := func(group, name string, actions ...permissions.Action) {
		points = append(points, permissions.Point{Group: group, Name: name, Menu: "cmsadmin", Actions: actions})
	}
	action := func(method, path string) permissions.Action {
		return permissions.Action{Path: "/admin/" + path, Method: method}
	}
	for _, resource := range []string{"vod", "art", "manga"} {
		add("content", resource+".export", action("GET", resource+"s/export"))
		add("content", resource+".import", action("POST", resource+"s/import"))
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
	add("content", "vod.update", action("PUT", "vods/:id"), action("PUT", "vods/:id/plots"), action("POST", "vods/recycle"), action("POST", "vods/restore"), permissions.ContentBatchAction("vods"), action("POST", "vods/replace-flag"))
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
	add("content", "type.read", action("GET", "types"), action("GET", "types/:id"), action("GET", "types/:id/extend"), action("GET", "types/duplicates"))
	add("content", "type.create", action("POST", "types"))
	add("content", "type.update", action("PUT", "types/:id"), action("PATCH", "types/batch"), action("PATCH", "types/status"), action("POST", "types/move"), action("PUT", "types/:id/i18n/:lang"))
	add("content", "type.delete", action("DELETE", "types"), action("POST", "types/duplicates/clean"))
	add("content", "class.read", action("GET", "classes"))
	add("content", "class.create", action("POST", "classes"))
	add("content", "class.update", action("PUT", "classes/:id"))
	add("content", "class.delete", action("DELETE", "classes"))
	add("social", "comment.read", action("GET", "comments"), action("GET", "comments/:id"))
	add("social", "comment.update", action("POST", "comments/audit"), action("POST", "comments/block"), action("PUT", "comments/:id"))
	add("social", "comment.delete", action("DELETE", "comments"))
	add("social", "danmaku.read", action("GET", "danmaku"))
	add("social", "danmaku.update", action("POST", "danmaku/audit"), action("POST", "danmaku/block"))
	add("social", "danmaku.delete", action("DELETE", "danmaku"))
	add("content", "sitemap.read", action("GET", "sitemaps"))
	add("content", "sitemap.update", action("POST", "sitemaps/build"))
	add("template", "template.read", action("GET", "templates"))
	points = append(points, permissions.ConfigScopePoint("oauth"))
	add("site", "domain.read", action("GET", "domains"), action("GET", "domains/:id"))
	add("site", "domain.update", action("POST", "domains"), action("PUT", "domains/:id"), action("PUT", "domains/:id/status"))
	add("site", "domain.delete", action("DELETE", "domains/:id"))
	add("site", "site.read", action("GET", "sites"), action("GET", "sites/:id"), action("GET", "sites/export"))
	add("site", "site.update", action("POST", "sites"), action("PUT", "sites/:id"), action("PUT", "sites/:id/status"), action("POST", "sites/import/preview"), action("POST", "sites/import"))
	add("site", "site.delete", action("DELETE", "sites/:id"))
	add("template", "template.delete", action("DELETE", "templates/:dir"))
	add("template", "template.ads.read", action("GET", "templates/:dir/ads"))
	add("template", "template.ads.write", action("PUT", "templates/:dir/ads/:name"), action("DELETE", "templates/:dir/ads/:name"))
	add("template", "template.file.read", action("GET", "templates/:dir/files"), action("GET", "templates/:dir/files/*"), action("GET", "templates/:dir/file-history"))
	add("template", "template.file.write", action("PUT", "templates/:dir/files/*"), action("DELETE", "templates/:dir/files/*"), action("POST", "templates/:dir/file-history/rollback"), action("POST", "templates/:dir/restore-builtin"))
	for index := range points {
		switch points[index].Name {
		case "art.update", "manga.update", "website.update", "vod.update":
			path := "/admin/" + strings.TrimSuffix(points[index].Name, ".update") + "s/batch-tasks/:id"
			points[index].Actions = append(points[index].Actions, permissions.Action{Path: path, Method: "GET"})
		}
	}
	catalog, err := base.WithPoints(points...)
	if err != nil {
		panic(err)
	}
	return catalog
}
