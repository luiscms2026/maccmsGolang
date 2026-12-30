package pagewire

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

func (resolver *contentResolver) midnight(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request, page *resolve.Page) (resolve.Result, error) {
	if !strings.HasSuffix(req.Path, "/catalog") {
		page.Title = "午夜剧场"
		page.Template = "midnight.html"
		page.Data.Links = []resolve.PageItem{{Title: "登录", URL: "/user/login"}, {Title: "进入片库", URL: langPrefix(site, route) + "/midnight-theater/catalog"}}
		return resolve.Result{Kind: resolve.KindMiss, Page: page, NoStore: true}, nil
	}
	scope := visibility.From(ctx)
	if scope.UserID == 0 || !req.MidnightConsent {
		return reject(403)
	}
	query := url.Values(req.Query)
	perPage, _ := strconv.Atoi(query.Get("per_page"))
	if perPage <= 0 {
		perPage = 24
	}
	perPage = min(perPage, 60)
	number := pageFromQuery(req)
	typeIDs := scope.Midnight
	var config struct{ Value string }
	if err := resolver.db.WithContext(ctx).Table("config").Select("value").Where("scope='plugin.kanjutheme' AND name='midnight_eth_type_ids'").Limit(1).Find(&config).Error; err != nil {
		return resolve.Result{}, err
	}
	if config.Value != "" {
		var selected []int32
		if err := json.Unmarshal([]byte(config.Value), &selected); err != nil {
			for _, raw := range strings.Split(strValue(config.Value), ",") {
				if id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 32); err == nil && id > 0 {
					selected = append(selected, int32(id))
				}
			}
		}
		if len(selected) > 0 {
			typeIDs = selected
		}
	}
	var total int64
	items := []map[string]any{}
	if len(typeIDs) > 0 {
		visible := scope.ExcludeDisabled(resolver.db.WithContext(ctx).Table("vod"), "type_id")
		visible = visibility.Exclude(visible, "type_id", scope.Hidden)
		visible = visible.Where("status=1 AND recycled_at IS NULL AND (type_id IN ? OR type_id_1 IN ?)", typeIDs, typeIDs)
		if keyword := strings.TrimSpace(query.Get("wd")); keyword != "" {
			visible = visible.Where("name LIKE ?", "%"+keyword+"%")
		}
		if area := strings.TrimSpace(query.Get("area")); area != "" {
			visible = visible.Where("area=?", area)
		}
		if year := query.Get("year"); year != "" {
			value, err := strconv.Atoi(year)
			if err != nil || value < 1900 || value > 2100 {
				return reject(422)
			}
			visible = visible.Where("year=?", value)
		}
		if err := visible.Count(&total).Error; err != nil {
			return resolve.Result{}, err
		}
		order := "hits DESC,id DESC"
		if query.Get("order") == "time" {
			order = "updated_at DESC,id DESC"
		}
		if err := visible.Select("id,type_id,type_id_1,name,sub,pic,pic_thumb,remarks,year,area,hits").Order(order).Offset((number - 1) * perPage).Limit(perPage).Find(&items).Error; err != nil {
			return resolve.Result{}, err
		}
	}
	body, err := json.Marshal(map[string]any{"status": 1, "data": map[string]any{"items": items, "total": total, "type_ids": typeIDs, "page": number, "per_page": perPage}})
	return resolve.Result{Kind: resolve.KindHit, Status: 200, ContentType: "application/json; charset=utf-8", CacheControl: "private, no-store", Body: body}, err
}
