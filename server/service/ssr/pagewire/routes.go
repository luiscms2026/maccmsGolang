package pagewire

import (
	"context"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"regexp"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/publishgate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

var pluginDetail = regexp.MustCompile(`^/(playlists|ai/create|ai/cases)/([1-9][0-9]{0,17})$`)
var rssRoute = regexp.MustCompile(`^/(vod|art|actor|role|topic|website|plot)/rss/([0-9]+)$`)
var detailRoute = regexp.MustCompile(`^/(vod|art|manga|actor|role|topic|website|live|plot|short-drama|series)/([0-9]+)$`)
var typeRoute = regexp.MustCompile(`^/type/([A-Za-z0-9_-]+)$`)
var vodExtraRoute = regexp.MustCompile(`^/vod/(role|copyright)/([0-9]+)$`)
var readRoute = regexp.MustCompile(`^/art/([0-9]+)/([1-9][0-9]{0,8})$`)
var standaloneRoute = regexp.MustCompile(`^/vod/(player|downer)/([0-9]+)/([0-9]+)/([0-9]+)$`)
var episodeRoute = regexp.MustCompile(`^/(play|down|manga)/([0-9]+)/([0-9]+)/([0-9]+)$`)

func publicRoute(db *gorm.DB, urls *urlrule.Service) func(context.Context, string) (resolve.Route, bool, error) {
	return func(ctx context.Context, path string) (resolve.Route, bool, error) {
		if _, id, ok := publishgate.MatchRoute(path); ok {
			return resolve.Route{Kind: "publish", ID: id}, true, nil
		}
		if _, ok := memberPages[path]; ok {
			return resolve.Route{Kind: "member", ID: path}, true, nil
		}
		if path == "/rss" || strings.HasPrefix(path, "/rss/") || path == "/api/robots" || path == "/pwa/manifest.json" || path == "/pwa/sw.js" || path == "/pwa/offline" {
			return resolve.Route{Kind: "resource", ID: path}, true, nil
		}
		if match := pluginDetail.FindStringSubmatch(path); match != nil {
			return resolve.Route{Kind: "plugin", ID: match[2]}, true, nil
		}
		if path == "/user/oauth" || path == "/user/logincallback" || strings.HasPrefix(path, "/user/logincallback/type/") {
			return resolve.Route{Kind: "oauth", ID: path}, true, nil
		}
		switch path {
		case "/playlists", "/playlists/explore", "/playlists/share-code", "/updates", "/midnight-theater", "/midnight-theater/catalog", "/download", "/s", "/collections/today", "/ai-search", "/ai", "/recommended":
			return resolve.Route{Kind: "plugin"}, true, nil
		case "/short-drama", "/series", "/user", "/user/login", "/user/index", "/user/info", "/ai-chat", "/gbook", "/comment", "/actor", "/vod", "/art", "/role", "/topic", "/website", "/manga", "/live", "/plot", "/map", "/search", "/search/hub", "/plot/search", "/vod/show", "/art/show", "/manga/show", "/vod/last", "/label/rank":
			return resolve.Route{Kind: strings.TrimPrefix(path, "/")}, true, nil
		}
		if match := rssRoute.FindStringSubmatch(path); match != nil {
			return resolve.Route{Kind: "rss/" + match[1], ID: match[2]}, true, nil
		}
		if match := detailRoute.FindStringSubmatch(path); match != nil {
			return resolve.Route{Kind: match[1], ID: match[2]}, true, nil
		}
		if match := typeRoute.FindStringSubmatch(path); match != nil {
			return resolve.Route{Kind: "type", ID: match[1]}, true, nil
		}
		if match := vodExtraRoute.FindStringSubmatch(path); match != nil {
			return resolve.Route{Kind: "vod/" + match[1], ID: match[2]}, true, nil
		}
		if match := readRoute.FindStringSubmatch(path); match != nil {
			number, _ := strconv.Atoi(match[2])
			return resolve.Route{Kind: "art", ID: match[1], NID: number}, true, nil
		}
		if match := standaloneRoute.FindStringSubmatch(path); match != nil {
			route, valid, err := episode(strings.TrimSuffix(match[1], "er"), match[2], match[3], match[4])
			route.Standalone = true
			return route, valid, err
		}
		if match := episodeRoute.FindStringSubmatch(path); match != nil {
			return episode(match[1], match[2], match[3], match[4])
		}
		parsed, err := urls.Parse(ctx, path)
		if errors.Is(err, urlrule.ErrMiss) {
			var rows []struct {
				Type        string
				OldTemplate string
			}
			if err := db.WithContext(ctx).Table("url_rule_history").Select("type,old_template").Order("replaced_at DESC,id DESC").Find(&rows).Error; err != nil {
				return resolve.Route{}, false, err
			}
			for _, row := range rows {
				if previous, ok := urls.ParsePrevious(ctx, urlrule.Kind(row.Type), row.OldTemplate, path); ok {
					route, valid, err := parsedRoute(previous)
					route.Historical = true
					return route, valid, err
				}
			}
			return resolve.Route{}, false, nil
		}
		if err != nil {
			return resolve.Route{}, false, err
		}
		return parsedRoute(parsed)
	}
}

func parsedRoute(parsed urlrule.Resolved) (resolve.Route, bool, error) {
	rawID, hasID := parsed.Params["id"]
	if parsed.Kind != urlrule.KindType && !hasID {
		return resolve.Route{}, false, nil
	}
	id := fmt.Sprint(rawID)
	switch parsed.Kind {
	case urlrule.KindType:
		id, _ = parsed.Params["en"].(string)
	case urlrule.KindPlay, urlrule.KindDown, urlrule.KindMangaChapter:
		return episode(strings.TrimSuffix(string(parsed.Kind), "_chapter"), id, fmt.Sprint(parsed.Params["sid"]), fmt.Sprint(parsed.Params["nid"]))
	}
	return resolve.Route{Kind: string(parsed.Kind), ID: id}, id != "", nil
}

func episode(kind, id, source, number string) (resolve.Route, bool, error) {
	sid, err := strconv.Atoi(source)
	if err != nil || sid < 1 {
		return resolve.Route{}, false, nil
	}
	nid, err := strconv.Atoi(number)
	if err != nil || nid < 1 {
		return resolve.Route{}, false, nil
	}
	return resolve.Route{Kind: kind, ID: id, SID: sid, NID: nid}, true, nil
}

func langPrefix(site *resolve.Site, route resolve.Route) string {
	if route.Lang == site.DefaultLang || route.Lang == "" {
		return ""
	}
	return "/" + route.Lang
}
