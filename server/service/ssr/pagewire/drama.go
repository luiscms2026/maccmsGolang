package pagewire

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/vodpage"
)

func (resolver *contentResolver) drama(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	short := route.Kind == "short-drama"
	slug, title, templateName := "lulutheme", "剧集", "series"
	if short {
		slug, title, templateName = "kanjutheme", "短剧", "short_drama"
	}
	if site.Template != "lulu" && !(short && site.Template == "kanju") {
		return reject(404)
	}
	db := resolver.db.WithContext(ctx)
	var enabled int64
	if err := db.Table("plugin").Where("slug=? AND status=2", slug).Count(&enabled).Error; err != nil {
		return resolve.Result{}, err
	}
	if enabled == 0 {
		return reject(404)
	}
	prefix := langPrefix(site, route)
	path := prefix + "/" + route.Kind
	templateName = site.Template + "/" + templateName
	if route.ID != "" {
		result, err := resolver.vodDetail(ctx, route.ID)
		if err != nil || result.Page == nil {
			return result, err
		}
		page := result.Page
		if page.Template == "vod_copyright" {
			page.Template = site.Template + "/vod_copyright"
			return result, nil
		}
		page.Template = templateName + "_show"
		page.Canonical = path + "/" + route.ID
		page.Data.SiteName = resolver.siteName
		card := result.SEO.Item
		if short {
			page.Data.Items = []resolve.PageItem{{ID: card.ID, Title: card.Name, Pic: card.Pic, URL: page.Canonical}}
		}
		if err := resolver.episodeLinks(ctx, card.ID, "play", prefix, &page.Data); err != nil {
			return resolve.Result{}, err
		}
		return result, nil
	}
	var rows []urlRuleConfigRow
	if err := db.Table("config").Select("name,value").Where("scope=? AND name IN ?", "plugin."+slug, []string{"series_type_id", "sec_series_type_id", "short_drama_type_id"}).Find(&rows).Error; err != nil {
		return resolve.Result{}, err
	}
	types := map[string]int{}
	for _, row := range rows {
		types[row.Name], _ = intValue(row.Value)
		if types[row.Name] == 0 {
			types[row.Name], _ = strconv.Atoi(strValue(row.Value))
		}
	}
	number := pageFromQuery(req)
	params := url.Values(req.Query)
	keyword := strings.TrimSpace(params.Get("keyword"))
	if keyword == "" {
		keyword = strings.TrimSpace(params.Get("wd"))
	}
	if runes := []rune(keyword); len(runes) > 100 {
		keyword = string(runes[:100])
	}
	typeID := types["series_type_id"]
	if typeID == 0 {
		typeID = types["sec_series_type_id"]
	}
	limit, order := 24, "time"
	if short {
		limit, order, number, keyword = 12, "hits", 1, ""
		typeID = types["short_drama_type_id"]
		if typeID == 0 {
			var categories []struct {
				ID   int
				Name string
			}
			if err := db.Table("type").Select("id,name").Where("mid=1 AND status=1 AND name IN ?", []string{"短剧", "连续剧", "国产剧"}).Order("sort,id").Find(&categories).Error; err != nil {
				return resolve.Result{}, err
			}
			for _, name := range []string{"短剧", "连续剧", "国产剧"} {
				for _, category := range categories {
					if typeID == 0 && category.Name == name {
						typeID = category.ID
					}
				}
			}
		}
	} else if keyword != "" {
		path += "?keyword=" + url.QueryEscape(keyword)
	}
	page := &resolve.Page{Template: templateName + "_index", Canonical: seo.PagedCanonical(path, number), Title: title, Data: resolve.PageData{SiteName: resolver.siteName, Page: number, Query: keyword}}
	query := url.Values{"page": {strconv.Itoa(number)}, "per_page": {strconv.Itoa(limit)}, "order": {order}}
	if typeID > 0 {
		query.Set("type_id", strconv.Itoa(typeID))
	}
	if keyword != "" {
		query.Set("wd", keyword)
	}
	pools := []url.Values{query}
	if short {
		if typeID == 0 {
			pools = nil
		}
		if types["short_drama_type_id"] == 0 {
			pools = append(pools, url.Values{"wd": {"短剧"}, "per_page": {"12"}, "order": {"hits"}})
		}
		pools = append(pools, url.Values{"per_page": {"12"}, "order": {"time"}})
	}
	uid := visibility.From(ctx).UserID
	seen := map[int64]bool{}
	for _, pool := range pools {
		videos, err := resolver.videos.List(ctx, route.Lang, pool, vodpage.Identity{UserID: int64(uid), Authenticated: uid != 0})
		if errors.Is(err, vodpage.ErrForbidden) {
			if short {
				continue
			}
			return reject(403)
		}
		if err != nil {
			return resolve.Result{}, err
		}
		if !short {
			page.Data.Total = videos.Pagination.Total
			page.Data.TotalPages = videos.Pagination.TotalPages
		}
		for _, card := range videos.Items {
			if seen[card.ID] {
				continue
			}
			seen[card.ID] = true
			page.Data.Items = append(page.Data.Items, resolve.PageItem{ID: card.ID, Pic: card.Pic, Title: card.Name, URL: prefix + "/" + route.Kind + "/" + strconv.FormatInt(card.ID, 10)})
			if len(page.Data.Items) == limit {
				break
			}
		}
		if len(page.Data.Items) == limit {
			break
		}
	}
	if number > 1 {
		page.Data.Prev = seo.PagedCanonical(path, number-1)
	}
	if number < page.Data.TotalPages {
		page.Data.Next = seo.PagedCanonical(path, number+1)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: page, SEO: &metadata.Theme{Module: "vod"}, PageType: cachepolicy.PageCategory, AllowedKeys: []string{"page", "wd", "keyword"}, Tags: []string{"home"}}, nil
}
