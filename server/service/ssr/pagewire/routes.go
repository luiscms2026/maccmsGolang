package pagewire

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

var detailRoute = regexp.MustCompile(`^/(vod|art|manga|actor|role|topic|website|live|plot|short-drama|series)/([0-9]+)$`)
var typeRoute = regexp.MustCompile(`^/type/([A-Za-z0-9_-]+)$`)
var rolesRoute = regexp.MustCompile(`^/vod/role/([0-9]+)$`)
var readRoute = regexp.MustCompile(`^/art/([0-9]+)/([1-9][0-9]{0,8})$`)
var episodeRoute = regexp.MustCompile(`^/(play|down|manga)/([0-9]+)/([0-9]+)/([0-9]+)$`)

func publicRoute(urls *urlrule.Service) func(context.Context, string) (resolve.Route, bool, error) {
	return func(ctx context.Context, path string) (resolve.Route, bool, error) {
		switch path {
		case "/short-drama", "/series", "/user", "/user/login", "/user/index", "/user/info", "/ai-chat", "/gbook", "/comment", "/actor", "/vod", "/art", "/role", "/topic", "/website", "/manga", "/live", "/plot", "/map", "/search", "/search/hub", "/plot/search", "/vod/show", "/art/show", "/manga/show", "/vod/last", "/label/rank":
			return resolve.Route{Kind: strings.TrimPrefix(path, "/")}, true, nil
		}
		if match := detailRoute.FindStringSubmatch(path); match != nil {
			return resolve.Route{Kind: match[1], ID: match[2]}, true, nil
		}
		if match := typeRoute.FindStringSubmatch(path); match != nil {
			return resolve.Route{Kind: "type", ID: match[1]}, true, nil
		}
		if match := rolesRoute.FindStringSubmatch(path); match != nil {
			return resolve.Route{Kind: "vod/role", ID: match[1]}, true, nil
		}
		if match := readRoute.FindStringSubmatch(path); match != nil {
			number, _ := strconv.Atoi(match[2])
			return resolve.Route{Kind: "art", ID: match[1], NID: number}, true, nil
		}
		if match := episodeRoute.FindStringSubmatch(path); match != nil {
			return episode(match[1], match[2], match[3], match[4])
		}
		parsed, err := urls.Parse(ctx, path)
		if errors.Is(err, urlrule.ErrMiss) {
			return resolve.Route{}, false, nil
		}
		if err != nil {
			return resolve.Route{}, false, err
		}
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
