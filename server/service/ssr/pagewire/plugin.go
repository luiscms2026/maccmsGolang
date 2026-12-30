package pagewire

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/playlistpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/vodpage"
	"gorm.io/gorm"
)

func (resolver *contentResolver) pluginPage(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	path := req.Path
	if prefix := langPrefix(site, route); prefix != "" {
		path = strings.TrimPrefix(path, prefix)
	} else {
		path = strings.TrimPrefix(path, "/"+site.DefaultLang)
	}
	theme := "kanju"
	if path == "/ai" || strings.HasPrefix(path, "/ai/") || path == "/recommended" {
		theme = "lulu"
	}
	if site.Template != theme {
		return reject(404)
	}
	database := resolver.db.WithContext(ctx)
	var enabled int64
	if err := database.Table("plugin").Where("slug=? AND status=2", theme+"theme").Count(&enabled).Error; err != nil {
		return resolve.Result{}, err
	}
	if enabled == 0 {
		return reject(404)
	}
	scope := visibility.From(ctx)
	query := url.Values(req.Query)
	number := pageFromQuery(req)
	page := &resolve.Page{Canonical: seo.PagedCanonical(req.Path, number), Data: resolve.PageData{SiteName: resolver.siteName, Page: number, Plugin: &resolve.PluginPage{}}}
	data := &page.Data
	result := resolve.Result{Kind: resolve.KindMiss, Page: page, SEO: &metadata.Theme{}, NoStore: true}
	switch {
	case path == "/s":
		return resolve.Result{Kind: resolve.KindRedirect, Location: "/"}, nil
	case path == "/download":
		var card struct{ SiteCardJSON string }
		if err := database.Table("theme_display_config").Select("site_card_json").Where("id=1").Limit(1).Find(&card).Error; err != nil {
			return resolve.Result{}, err
		}
		var links struct {
			Android string `json:"apk_android_url"`
			IOS     string `json:"apk_ios_url"`
		}
		if card.SiteCardJSON != "" {
			if err := json.Unmarshal([]byte(card.SiteCardJSON), &links); err != nil {
				return resolve.Result{}, err
			}
		}
		data.Plugin.Android, data.Plugin.IOS = links.Android, links.IOS
		page.Title = "应用下载"
		page.Template = "kanju/download"
	case path == "/ai" || strings.HasPrefix(path, "/ai/"):
		tool := route.ID
		if tool == "" {
			tool = strings.TrimSpace(query.Get("tool"))
		}
		if tool == "" {
			tool = "43"
		}
		data.Name = tool
		data.Query = query.Get("view")
		page.Title = "AI 工具"
		page.Template = "lulu/ai"
		if strings.HasPrefix(path, "/ai/create/") {
			data.Query = "create"
			page.Title = "AI 创作"
		} else if strings.HasPrefix(path, "/ai/cases/") {
			data.Query = "cases"
			page.Title = "创作案例"
		}
		if tool == "43" {
			var row struct{ Value string }
			if err := database.Table("config").Select("value").Where("scope='plugin.lulutheme' AND name='ai_cases'").Limit(1).Find(&row).Error; err != nil {
				return resolve.Result{}, err
			}
			if row.Value != "" {
				var rows []struct{ Image, Note, Text string }
				if err := json.Unmarshal([]byte(row.Value), &rows); err != nil {
					return resolve.Result{}, err
				}
				for _, example := range rows {
					image, prompt := strings.TrimSpace(example.Image), strings.TrimSpace(example.Note)
					if image == "" || prompt == "" {
						continue
					}
					title := strings.TrimSpace(example.Text)
					if title == "" {
						runes := []rune(prompt)
						title = string(runes[:min(24, len(runes))])
					}
					data.Plugin.Cases = append(data.Plugin.Cases, resolve.Showcase{Title: title, Prompt: prompt, Result: image, Thumb: image})
				}
			}
		}
	case path == "/recommended":
		var category struct{ Value string }
		if err := database.Table("config").Select("value").Where("scope='plugin.lulutheme' AND name='sec_movie_type_id'").Limit(1).Find(&category).Error; err != nil {
			return resolve.Result{}, err
		}
		params := url.Values{"order": {"score"}, "sort": {"desc"}, "page": {strconv.Itoa(number)}, "per_page": {"20"}}
		if typeID, _ := strconv.Atoi(strings.Trim(category.Value, `"`)); typeID > 0 {
			params.Set("type_id", strconv.Itoa(typeID))
		}
		videos, err := resolver.videos.List(ctx, route.Lang, params, vodpage.Identity{UserID: int64(scope.UserID), Authenticated: scope.UserID != 0})
		if errors.Is(err, vodpage.ErrForbidden) {
			return reject(403)
		}
		if err != nil {
			return resolve.Result{}, err
		}
		page.Template = "lulu/recommended"
		page.Title = "高分推荐"
		data.Total = videos.Pagination.Total
		data.TotalPages = videos.Pagination.TotalPages
		for _, item := range videos.Items {
			data.Items = append(data.Items, resolve.PageItem{ID: item.ID, Title: item.Name, Pic: item.Pic, URL: langPrefix(site, route) + item.URL})
		}
	case strings.HasPrefix(path, "/playlists"):
		return resolver.playlist(ctx, site, route, path, query, page)
	case path == "/updates":
		date := time.Now()
		if raw := query.Get("date"); raw != "" {
			var err error
			date, err = time.Parse("2006-01-02", raw)
			if err != nil {
				return reject(404)
			}
		}
		day := date.Format("2006-01-02")
		page.Title = "更新日历 · " + day
		page.Template = "updates.html"
		for offset := -3; offset <= 3; offset++ {
			entry := date.AddDate(0, 0, offset).Format("2006-01-02")
			data.Links = append(data.Links, resolve.PageItem{Title: entry, URL: req.Path + "?date=" + entry})
		}
		calendar := database.Table("plugin_kanjutheme_watch_calendar_item items").Joins("JOIN vod ON vod.id=items.vod_id").Where("items.bucket_date=? AND vod.status=1 AND vod.recycled_at IS NULL", day)
		calendar = visibility.Exclude(calendar, "vod.type_id", scope.PublicIDs())
		if query.Get("sort") == "year" {
			calendar = calendar.Order("items.year DESC")
		}
		if err := calendar.Select("vod.id,vod.name AS title,vod.pic").Order("items.heat_score DESC,items.id DESC").Limit(200).Find(&data.Items).Error; err != nil {
			return resolve.Result{}, err
		}
	case path == "/midnight-theater" || path == "/midnight-theater/catalog":
		return resolver.midnight(ctx, site, route, req, page)
	case path == "/ai-search":
		req.Path = langPrefix(site, route) + "/ai-chat"
		route.Kind = "ai-chat"
		return resolver.community(ctx, site, route, req)
	case path == "/collections/today":
		page.Title = "为你推荐"
		page.Template = "updates.html"
		videos, err := resolver.videos.List(ctx, route.Lang, url.Values{"order": {"hits"}, "per_page": {"24"}}, vodpage.Identity{UserID: int64(scope.UserID), Authenticated: scope.UserID != 0})
		if err != nil {
			return resolve.Result{}, err
		}
		for _, item := range videos.Items {
			data.Items = append(data.Items, resolve.PageItem{ID: item.ID, Title: item.Name, Pic: item.Pic, URL: langPrefix(site, route) + item.URL})
		}
	default:
		return reject(404)
	}
	if path == "/updates" {
		for index, item := range data.Items {
			link, err := resolver.urls.Build(ctx, urlrule.KindVod, urlrule.Params{"id": item.ID})
			if err != nil {
				return resolve.Result{}, err
			}
			data.Items[index].URL = langPrefix(site, route) + link
		}
	}
	if number > 1 {
		data.Prev = seo.PagedCanonical(req.Path, number-1)
	}
	if number < data.TotalPages {
		data.Next = seo.PagedCanonical(req.Path, number+1)
	}
	return result, nil
}

func (resolver *contentResolver) playlist(ctx context.Context, site *resolve.Site, route resolve.Route, path string, query url.Values, page *resolve.Page) (resolve.Result, error) {
	database := resolver.db.WithContext(ctx)
	scope := visibility.From(ctx)
	data := &page.Data
	plugin := data.Plugin
	plugin.SignedIn = scope.UserID != 0
	page.Title = "片单"
	switch path {
	case "/playlists/explore":
		page.Template = "kanju/playlist_explore"
		data.Query = query.Get("sort")
		service := playlistpage.New(resolver.db, playlistpage.Config{SiteName: resolver.siteName, DefaultLang: site.DefaultLang})
		for _, sort := range []string{"hot", "new"} {
			list, err := service.Explore(ctx, route.Lang, sort, 1, 40)
			if err != nil {
				return resolve.Result{}, err
			}
			for _, item := range list.Items {
				card := resolve.PageItem{ID: item.ID, Title: item.Name}
				if sort == "hot" {
					data.Items = append(data.Items, card)
				} else {
					plugin.Newest = append(plugin.Newest, card)
				}
			}
		}
	case "/playlists/share-code":
		page.Template = "kanju/playlist_code"
	case "/playlists":
		page.Template = "kanju/playlist_mine"
		if plugin.SignedIn {
			if err := database.Table("plugin_kanjutheme_playlist").Select("id,title,cover AS pic").Where("user_id=? AND kind='movies' AND is_system=0", scope.UserID).Order("id DESC").Find(&data.Items).Error; err != nil {
				return resolve.Result{}, err
			}
		}
	default:
		page.Template = "kanju/playlist_detail"
		data.ID, _ = strconv.ParseInt(route.ID, 10, 64)
		var list struct {
			UserID               uint32
			Title, Summary       string
			Visibility, FavCount int
		}
		eligible := database.Table("plugin_kanjutheme_playlist").Select("user_id,title,summary,visibility,fav_count").Where("id=? AND kind='movies' AND (visibility=1 OR (user_id=? AND user_id>0))", data.ID, scope.UserID)
		if err := eligible.Take(&list).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			return reject(404)
		} else if err != nil {
			return resolve.Result{}, err
		}
		plugin.Owner = plugin.SignedIn && scope.UserID == list.UserID
		plugin.Visibility = list.Visibility
		plugin.Favorites = list.FavCount
		page.Title = list.Title
		data.Blurb = list.Summary
		items := database.Table("plugin_kanjutheme_playlist_item items").Joins("JOIN vod ON vod.id=items.vod_id").Where("items.playlist_id=? AND vod.status=1 AND vod.recycled_at IS NULL", data.ID)
		if err := visibility.Exclude(items, "vod.type_id", scope.PublicIDs()).Select("vod.id,vod.name AS title,vod.pic").Order("items.sort,items.id").Find(&data.Items).Error; err != nil {
			return resolve.Result{}, err
		}
		for index, item := range data.Items {
			link, err := resolver.urls.Build(ctx, urlrule.KindVod, urlrule.Params{"id": item.ID})
			if err != nil {
				return resolve.Result{}, err
			}
			data.Items[index].URL = langPrefix(site, route) + link
		}
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: page, NoStore: true, SEO: &metadata.Theme{}}, nil
}
