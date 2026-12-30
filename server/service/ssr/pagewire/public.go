package pagewire

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/captcha"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/guard"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/config"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/labelpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/livepage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mangapage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mappage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
	actorwire "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/actor"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/art"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/manga"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/plot"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/role"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/search"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/vod"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/website"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/plotpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rolepage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/searchpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/topicpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/typepage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/vodpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/vodrolepage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/websitepage"
	"github.com/redis/go-redis/v9"
)

type publicPages struct {
	settings       config.Snapshot
	showGate       actorpage.ShowGate
	actors         *actorpage.Service
	videos         *vodpage.Service
	articles       *artpage.Service
	roles          *rolepage.Service
	topics         *topicpage.Service
	websites       *websitepage.Service
	comics         *mangapage.Service
	plots          *plotpage.Service
	live           *livepage.Service
	search         *searchpage.Service
	searchGate     searchpage.SearchGate
	searchCooldown *guard.RedisStore
	ranks          *labelpage.Service
}

func (resolver *contentResolver) initPages(snapshot config.Snapshot, cfg actorwire.Config, groups access.EffectiveGroupProvider, defs access.Definitions, valkey redis.UniversalClient, prefix string) {
	resolver.settings = snapshot
	var challenge *captcha.Service
	if valkey != nil {
		challenge = actorwire.NewShowCaptchaService(valkey, prefix, nil)
	}
	ids := actorwire.NewTypeIDSource(resolver.db)
	db, urls := resolver.db, resolver.urls
	resolver.showGate = actorwire.NewShowGate(challenge, cfg)
	name, lang, langs := snapshot.SiteName, snapshot.DefaultLang, snapshot.Langs
	resolver.videos = vodpage.New(db, urls, vodpage.Config{SiteName: name, DefaultLang: lang, EnabledLangs: langs}).WithAccessPolicy(vod.NewAccessPolicy(resolver.access, groups, defs, cfg.MemberSystemEnabled, cfg.PopedomFilter, ids))
	resolver.articles = artpage.New(db, urls, artpage.Config{SiteName: name, DefaultLang: lang, EnabledLangs: langs}).WithAccessPolicy(art.NewAccessPolicy(resolver.access, groups, defs, cfg.MemberSystemEnabled, cfg.PopedomFilter, ids)).WithPurchaseCheck(artPurchase{resolver}).WithPasswordUnlock(artPurchase{resolver})
	resolver.comics = mangapage.New(db, urls, mangapage.Config{SiteName: name, DefaultLang: lang, EnabledLangs: langs}).WithAccessPolicy(manga.NewAccessPolicy(resolver.access, groups, defs, cfg.MemberSystemEnabled, cfg.PopedomFilter, ids)).WithPurchaseCheck(mangaPurchase{resolver}).WithPasswordUnlock(mangaPurchase{resolver})
	resolver.roles = rolepage.New(db, urls, rolepage.Config{SiteName: name, DefaultLang: lang, EnabledLangs: langs}).WithShowGate(role.NewShowGate(challenge, cfg)).WithGuestHiddenTypeIDs(func(ctx context.Context) ([]int32, error) { return visibility.From(ctx).PublicIDs(), nil })
	resolver.topics = topicpage.New(db, urls, topicpage.Config{SiteName: name, DefaultLang: lang, EnabledLangs: langs})
	resolver.websites = websitepage.New(db, urls, websitepage.Config{SiteName: name, DefaultLang: lang, EnabledLangs: langs}).WithShowGate(website.NewShowGate(challenge, cfg)).WithAccessPolicy(website.NewAccessPolicy(resolver.access, cfg.MemberSystemEnabled))
	resolver.plots = plotpage.New(db, urls, plotpage.Config{SiteName: name, DefaultLang: lang, EnabledLangs: langs}).WithAccessPolicy(plot.NewAccessPolicy(resolver.access, cfg.MemberSystemEnabled))
	resolver.live = livepage.New(db, urls)
	resolver.ranks = labelpage.New(db, labelpage.Config{SiteName: name, DefaultLang: lang, EnabledLangs: langs})
	resolver.searchCooldown = guard.NewRedisStore(valkey, prefix)
	resolver.searchGate = search.NewSearchGate(challenge, snapshot.SearchEnabled, snapshot.SearchVerify)
	resolver.search = searchpage.New(db, searchpage.Config{SiteName: name, DefaultLang: lang, EnabledLangs: langs}).WithGate(resolver.searchGate)
}

func reject(status int) (resolve.Result, error) {
	return resolve.Result{Kind: resolve.KindReject, Status: status}, nil
}

func (resolver *contentResolver) public(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if module, ok := strings.CutPrefix(route.Kind, "rss/"); ok {
		return resolver.contentRSS(ctx, site, route, module, req)
	}
	prefix := langPrefix(site, route)
	page := &resolve.Page{Data: resolve.PageData{SiteName: resolver.siteName, Page: pageFromQuery(req)}}
	data := &page.Data
	module, _, _ := strings.Cut(route.Kind, "/")
	meta := &metadata.Theme{Module: module}
	result := resolve.Result{Kind: resolve.KindMiss, Page: page, SEO: meta, PageType: cachepolicy.PageCategory, Tags: []string{"home"}, AllowedKeys: []string{"page"}}
	query := url.Values{}
	for key, values := range req.Query {
		if len(values) != 0 {
			query.Set(key, values[len(values)-1])
		}
	}
	req.Query = query
	lang, id, number := route.Lang, route.ID, data.Page
	verifyToken := req.VerifyToken
	if verifyToken == "" {
		verifyToken = query.Get("verify_token")
	}
	if verifyToken == "" {
		verifyToken = req.VerifyCookie
	}
	query.Del("verify_token")
	scope := visibility.From(ctx)
	uid := int64(scope.UserID)
	path := prefix + "/" + route.Kind
	page.Template = module + "_index"
	page.Canonical = seo.PagedCanonical(path, number)
	add := func(key int64, title, pic, link string) {
		data.Items = append(data.Items, resolve.PageItem{ID: key, Title: title, Pic: pic, URL: prefix + link})
	}
	detail := func(key int64, title, pic, link, blurb, body string) {
		page.Title = title
		page.Template = module + "_detail"
		page.Canonical = prefix + link
		meta.Item = metadata.Item{Kind: module, ID: key, Name: title, Pic: pic, Blurb: blurb, Content: body}
		result.PageType = cachepolicy.PageDetail
		result.Tags = []string{fmt.Sprintf("content:%s:%d", module, key)}
	}
	failure := func(err error, code string) (resolve.Result, error) {
		switch code {
		case "not_found":
			return reject(404)
		case "validation_failed":
			return reject(422)
		case "forbidden", "content_list_disabled", "search_disabled":
			return reject(403)
		case "dependency_unavailable":
			return reject(503)
		case "too_many_requests":
			return reject(429)
		}
		if errors.Is(err, actorpage.ErrVerificationRequired) || errors.Is(err, rolepage.ErrVerificationRequired) || errors.Is(err, websitepage.ErrVerificationRequired) || errors.Is(err, searchpage.ErrVerificationRequired) {
			kind := "show"
			if errors.Is(err, searchpage.ErrVerificationRequired) {
				kind = "search"
			}
			return resolve.Result{Kind: resolve.KindMiss, NoStore: true, Page: &resolve.Page{Template: site.Template + "/public/verify", Title: "安全验证", NoStore: true, Data: resolve.PageData{Verify: &resolve.VerifyData{SiteName: resolver.siteName, Lang: lang, VerifyType: kind, VerifyCookie: "mac_verify_" + kind, Title: "安全验证"}}}}, nil
		}
		return resolve.Result{}, err
	}
	if strings.HasSuffix(route.Kind, "/show") {
		query = url.Values{}
		for key, value := range pagekey.ListParams(req.Query) {
			if key != "verify_token" && key != "type_id" {
				query.Set(key, value)
			}
		}
		if site.Template == "lulu" && query.Get("per_page") == "" {
			query.Set("per_page", "24")
		}
		req.Query = query
	}
	switch route.Kind {
	case "short-drama", "series":
		return resolver.drama(ctx, site, route, req)
	case "vod/role", "vod/copyright":
		resolved, err := resolver.video(ctx, id, route.Kind == "vod/copyright")
		if resolved.Page != nil && resolved.Page.Template == "vod_copyright" {
			resolved.Page.Template = site.Template + "/vod_copyright"
			return resolved, nil
		}
		if err != nil || resolved.Page == nil {
			return resolved, err
		}
		info, err := vodrolepage.New(resolver.db, vodrolepage.Config{SiteName: resolver.siteName, DefaultLang: lang}).Page(ctx, lang, id)
		if err != nil {
			return failure(err, vodrolepage.Code(err))
		}
		page.Title = info.Vod.Name + " - 角色"
		page.Template = "vod_role"
		page.Canonical = path + "/" + id
		meta.Item = metadata.Item{Kind: "vod", ID: info.Vod.ID, Name: info.Vod.Name, Pic: info.Vod.Pic}
		meta.Slot = "role"
		result.Tags = resolved.Tags
		data.Total = int64(info.Total)
		for _, item := range info.Roles {
			link, err := resolver.urls.Build(ctx, urlrule.KindRole, urlrule.Params{"id": item.ID})
			if err != nil {
				return resolve.Result{}, err
			}
			add(item.ID, item.Name, item.Pic, link)
		}
	case "vod", "vod/show", "vod/last":
		if id != "" {
			resolved, err := resolver.vodDetail(ctx, id)
			if resolved.Page != nil && resolved.Page.Template == "vod_copyright" {
				resolved.Page.Template = site.Template + "/vod_copyright"
				return resolved, nil
			}
			if err != nil || resolved.Page == nil {
				return resolved, err
			}
			result = resolved
			page = result.Page
			data = &page.Data
			meta = result.SEO
			data.SiteName = resolver.siteName
			link, err := resolver.urls.Build(ctx, urlrule.KindVod, urlrule.Params{"id": meta.Item.ID})
			if err != nil {
				return resolve.Result{}, err
			}
			page.Canonical = prefix + link
			if err := resolver.episodeLinks(ctx, meta.Item.ID, "play", prefix, data); err != nil {
				return resolve.Result{}, err
			}
			break
		}
		page.Title = "视频"
		params := req.Query
		if route.Kind == "vod/last" {
			page.Title = "最近更新"
			page.Template = "vod_last"
			params = map[string][]string{"page": {strconv.Itoa(number)}}
		}
		if route.Kind == "vod/show" {
			page.Template = "vod_show"
		}
		videos, err := resolver.videos.List(ctx, lang, params, vodpage.Identity{UserID: uid, Authenticated: uid != 0})
		if err != nil {
			return failure(err, vodpage.Code(err))
		}
		for _, alternate := range videos.Alternates {
			data.Alternates = append(data.Alternates, resolve.ActorAlternate(alternate))
		}
		for _, card := range videos.Items {
			add(card.ID, card.Name, card.Pic, card.URL)
		}
		data.Total = videos.Pagination.Total
		data.TotalPages = videos.Pagination.TotalPages
		result.AllowedKeys = vodpage.PageQueryKeys()
	case "map":
		page.Template = "map"
		page.Title = "网站地图"
		mapped, err := mappage.New(resolver.db, mappage.Config{SiteName: resolver.siteName, DefaultLang: lang}).List(ctx, lang, number)
		if err != nil {
			return failure(err, mappage.Code(err))
		}
		for _, card := range mapped.Items {
			add(card.ID, card.Name, card.Pic, card.URL)
		}
		data.Total = mapped.Pagination.Total
		data.TotalPages = mapped.Pagination.TotalPages
	case "label/rank":
		rank, err := resolver.ranks.Rank(ctx, lang)
		if err != nil {
			return failure(err, labelpage.Code(err))
		}
		page.Template = "label_rank"
		page.Title = rank.RankTitle
		for _, group := range rank.RankRows["week"] {
			for _, card := range group.Items {
				add(card.ID, card.Name, card.Pic, card.URL)
			}
		}
	case "search", "search/hub":
		page.Title = "搜索"
		page.Template = "search_hub"
		data.Query = strings.TrimSpace(query.Get("wd"))
		result.NoStore = true
		result.AllowedKeys = []string{"wd", "module", "page", "per_page"}
		if data.Query != "" && route.Kind == "search" {
			perPage := resolver.pageSize
			if query.Get("per_page") != "" {
				perPage, _ = strconv.Atoi(query.Get("per_page"))
			} else if site.Template == "lulu" {
				perPage = 24
			}
			found, err := resolver.search.Search(ctx, lang, data.Query, query.Get("module"), number, perPage, scope.PublicIDs(), verifyToken)
			if err != nil {
				return failure(err, searchpage.Code(err))
			}
			page.Title = data.Query + " - 搜索"
			page.Template = "vod_search"
			for _, card := range found.Items {
				link, err := resolver.urls.Build(ctx, urlrule.Kind(card.Module), urlrule.Params{"id": card.ID})
				if err != nil {
					return resolve.Result{}, err
				}
				add(card.ID, card.Name, card.Pic, link)
			}
			data.Total = found.Pagination.Total
			data.TotalPages = found.Pagination.TotalPages
		}
	case "type":
		show := req.AjaxTemplate
		for _, key := range []string{"area", "class", "year", "letter", "vod_lang", "lang", "state", "version", "order", "tag", "level"} {
			show = show || query.Get(key) != ""
		}
		if show {
			err := resolver.showGate.CheckShow(ctx, verifyToken)
			if err != nil && !(req.AjaxTemplate && errors.Is(err, actorpage.ErrVerificationRequired)) {
				return failure(err, actorpage.Code(err))
			}
		}
		category, err := typepage.New(resolver.db, typepage.Config{SiteName: resolver.siteName, DefaultLang: lang}).Category(ctx, id, lang)
		if err != nil {
			return failure(err, typepage.Code(err))
		}
		if scope.MemberEnabled {
			allowed, err := resolver.access.IsAllowed(ctx, scope.UserID, int(category.Type.ID), access.ActionList)
			if err != nil {
				return resolve.Result{}, err
			}
			if !allowed {
				return reject(403)
			}
		}
		page.Title = category.Type.Name
		data.ID = category.Type.ID
		alias, err := resolver.urls.ResolveAlias(urlrule.KindType, category.Type.ID, category.Type.En)
		if err != nil {
			return resolve.Result{}, err
		}
		link, err := resolver.urls.Build(ctx, urlrule.KindType, urlrule.Params{"en": alias})
		if err != nil {
			return resolve.Result{}, err
		}
		path = prefix + link
		page.Canonical = seo.PagedCanonical(path, number)
		for _, child := range category.Type.Children {
			childURL, err := resolver.urls.Build(ctx, urlrule.KindType, urlrule.Params{"en": child.En})
			if err != nil {
				return resolve.Result{}, err
			}
			data.Links = append(data.Links, resolve.PageItem{Title: child.Name, URL: prefix + childURL})
		}
		keys, code, err := resolver.categoryItems(ctx, category.Type, query, lang, uid, data, add)
		if err != nil {
			return failure(err, code)
		}
		result.AllowedKeys = keys
	case "role":
		if id == "" {
			roles, err := resolver.roles.List(ctx, lang, req.Query, verifyToken)
			if err != nil {
				return failure(err, rolepage.Code(err))
			}
			page.Title = "角色"
			data.Roles = &resolve.Roles{}
			for _, alternate := range roles.Alternates {
				data.Alternates = append(data.Alternates, resolve.ActorAlternate(alternate))
			}
			data.Total = roles.Pagination.Total
			data.TotalPages = roles.Pagination.TotalPages
			result.AllowedKeys = rolepage.PageQueryKeys()
			for _, card := range roles.Items {
				add(card.ID, card.Name, card.Pic, card.URL)
			}
		} else {
			roles, err := resolver.roles.Detail(ctx, lang, id)
			if err != nil {
				return failure(err, rolepage.Code(err))
			}
			card := roles.Role
			for _, alternate := range roles.Alternates {
				data.Alternates = append(data.Alternates, resolve.ActorAlternate(alternate))
			}
			data.Roles = &resolve.Roles{ActorName: card.ActorName}
			if card.ActorID > 0 && card.ActorName != "" {
				link, err := resolver.urls.Build(ctx, urlrule.KindActor, urlrule.Params{"id": card.ActorID})
				if err != nil {
					return resolve.Result{}, err
				}
				data.Roles.ActorURL = prefix + link
			}
			detail(card.ID, card.Name, card.Pic, card.URL, card.Remarks, card.Content)
			if video := roles.Vod; video != nil {
				add(video.ID, video.Name, video.Pic, video.URL)
			}
			for _, other := range roles.RelatedRoles {
				add(other.ID, other.Name, other.Pic, other.URL)
			}
		}
	case "art", "art/show":
		data.Arts = &resolve.Arts{}
		identity := artpage.Identity{UserID: uid, Authenticated: uid != 0}
		if id == "" {
			page.Title = "文章"
			result.AllowedKeys = []string{"page", "tid", "sub", "by"}
			if route.Kind == "art/show" {
				page.Template = "art_show"
				list, err := resolver.articles.List(ctx, lang, req.Query, identity)
				if err != nil {
					return failure(err, artpage.Code(err))
				}
				data.Total = list.Total
				data.TotalPages = (int(list.Total) + list.PerPage - 1) / list.PerPage
				result.AllowedKeys = artpage.PageQueryKeys()
				for _, item := range list.Items {
					add(item.ID, item.Name, item.Pic, item.URL)
				}
				break
			}
			tid, _ := strconv.Atoi(query.Get("tid"))
			sub, _ := strconv.Atoi(query.Get("sub"))
			channel, err := resolver.articles.Channel(ctx, lang, artpage.NovelFilter{Tid: tid, Sub: sub, By: query.Get("by"), Page: number}, identity)
			if err != nil {
				return failure(err, artpage.Code(err))
			}
			for _, card := range channel.HotItems {
				data.Arts.Hot = append(data.Arts.Hot, resolve.PageItem{ID: card.ID, Title: card.Name, URL: prefix + card.URL, Pic: card.Pic})
			}
			for _, card := range channel.LatestItems {
				add(card.ID, card.Name, card.Pic, card.URL)
			}
			for _, section := range channel.TypeItems {
				if !slices.Contains(scope.PublicIDs(), int32(section.ID)) {
					data.Links = append(data.Links, resolve.PageItem{Title: section.Name, URL: prefix + "/art?tid=" + strconv.Itoa(int(section.ID))})
				}
			}
		} else {
			var article artpage.ArtData
			var err error
			if route.NID > 0 {
				article, err = resolver.articles.Read(ctx, lang, id, route.NID, identity)
			} else {
				article, err = resolver.articles.Detail(ctx, lang, id, identity)
			}
			if err != nil {
				return failure(err, artpage.Code(err))
			}
			if route.NID == 0 && scope.MemberEnabled {
				allowed, err := resolver.access.IsAllowed(ctx, scope.UserID, int(article.Art.TypeID), access.ActionDetail)
				if err != nil {
					return resolve.Result{}, err
				}
				if !allowed {
					return reject(403)
				}
			}
			result.NoStore = article.Password != nil || (article.ReadPage != nil && article.ReadPage.Paid)
			if article.Password != nil && article.Password.Pending {
				return passwordWall("art", "view", article.Art.ID)
			}
			if article.ReadPage != nil && article.ReadPage.Restricted {
				return reject(403)
			}
			card := article.Art
			data.Arts.Author = card.Author
			detail(card.ID, card.Name, card.Pic, card.URL, card.Blurb, "")
			meta.Item.Tags = card.Tags
			read := prefix + "/art/" + id + "/"
			for _, chapter := range card.Pages {
				data.Links = append(data.Links, resolve.PageItem{ID: int64(chapter.Page), Title: chapter.Title, URL: read + strconv.Itoa(chapter.Page)})
			}
			if current := article.ReadPage; current != nil {
				data.NID = current.Page
				data.TotalPages = current.PageCount
				page.Template = "art_read"
				page.Canonical = read + strconv.Itoa(current.Page)
				meta.Item.Content = current.Content
				if current.Prev != nil {
					data.Prev = read + strconv.Itoa(*current.Prev)
				}
				if current.Next != nil {
					data.Next = read + strconv.Itoa(*current.Next)
				}
			}
		}
	case "manga", "manga/show":
		identity := mangapage.Identity{UserID: uid, Authenticated: uid != 0}
		if id == "" {
			page.Title = "漫画"
			if route.Kind == "manga/show" {
				page.Template = "manga_show"
			}
			comics, err := resolver.comics.List(ctx, lang, req.Query, identity)
			if err != nil {
				return failure(err, mangapage.Code(err))
			}
			result.AllowedKeys = mangapage.PageQueryKeys()
			for _, card := range comics.Items {
				add(card.ID, card.Name, card.Pic, card.URL)
			}
			data.Total = comics.Pagination.Total
			data.TotalPages = comics.Pagination.TotalPages
		} else {
			var comics mangapage.MangaData
			var err error
			if route.SID > 0 {
				comics, err = resolver.comics.Chapter(ctx, lang, id, route.SID, route.NID, identity)
			} else {
				comics, err = resolver.comics.Detail(ctx, lang, id, identity)
			}
			if err != nil {
				return failure(err, mangapage.Code(err))
			}
			result.NoStore = comics.Password != nil
			if comics.Password != nil && comics.Password.Pending {
				return passwordWall("manga", "view", comics.Manga.ID)
			}
			if comics.Chapter != nil && comics.Chapter.Restricted {
				return reject(403)
			}
			card := comics.Manga
			detail(card.ID, card.Name, card.Pic, card.URL, card.Blurb, card.Content)
			for _, source := range comics.ChapterSources {
				for _, chapter := range source.Chapters {
					data.Links = append(data.Links, resolve.PageItem{Title: chapter.Name, URL: fmt.Sprintf("%s/manga/%s/%d/%d", prefix, id, source.Sid, chapter.Nid)})
				}
			}
			if chapter := comics.Chapter; chapter != nil {
				data.SID = route.SID
				data.NID = route.NID
				page.Template = "manga_read"
				page.Canonical = fmt.Sprintf("%s/manga/%s/%d/%d", prefix, id, route.SID, route.NID)
				for _, image := range chapter.Pages {
					data.Items = append(data.Items, resolve.PageItem{Pic: image, Title: chapter.Name})
				}
			}
		}
	case "live":
		if id == "" {
			page.Title = "直播"
			var categoryID *int32
			if raw := query.Get("cate_id"); raw != "" {
				value, err := strconv.ParseInt(raw, 10, 32)
				if err != nil || value <= 0 {
					return reject(422)
				}
				categoryID = new(int32(value))
			}
			categories, err := resolver.live.Categories(ctx)
			if err != nil {
				return failure(err, livepage.Code(err))
			}
			for _, category := range categories {
				if categoryID == nil {
					categoryID = new(int32(category.ID))
				}
				data.Links = append(data.Links, resolve.PageItem{ID: category.ID, Title: category.Name, URL: fmt.Sprintf("%s/live?cate_id=%d", prefix, category.ID)})
			}
			if categoryID != nil {
				result.Tags = []string{fmt.Sprintf("category:live:%d", *categoryID)}
			}
			perPage := 48
			if raw := query.Get("per_page"); raw != "" {
				perPage, _ = strconv.Atoi(raw)
			}
			result.AllowedKeys = []string{"page", "cate_id", "per_page"}
			channels, err := resolver.live.List(ctx, categoryID, number, perPage)
			if err != nil {
				return failure(err, livepage.Code(err))
			}
			for _, card := range channels.Items {
				add(card.ID, card.Name, card.Pic, card.URL)
			}
			data.Total = channels.Total
			data.TotalPages = (int(channels.Total) + perPage - 1) / perPage
		} else {
			card, err := resolver.live.Detail(ctx, id)
			if err != nil {
				return failure(err, livepage.Code(err))
			}
			detail(card.ID, card.Name, card.Pic, card.URL, card.Blurb, card.Content)
		}
	case "topic":
		if id == "" {
			page.Title = "专题"
			result.AllowedKeys = topicpage.PageQueryKeys()
			topics, err := resolver.topics.List(ctx, lang, req.Query)
			if err != nil {
				return failure(err, topicpage.Code(err))
			}
			for _, card := range topics.Items {
				add(card.ID, card.Name, card.Pic, card.URL)
			}
			data.Total = topics.Pagination.Total
			data.TotalPages = topics.Pagination.TotalPages
		} else {
			topics, err := resolver.topics.Detail(ctx, lang, id, number, resolver.pageSize)
			if err != nil {
				return failure(err, topicpage.Code(err))
			}
			card := topics.Topic
			detail(card.ID, card.Name, card.Pic, card.URL, card.Blurb, card.Content)
			meta.Item.SEO = metadata.Fields{Title: card.SeoTitle, Description: card.SeoDes, Keywords: card.SeoKey}
			path = page.Canonical
			page.Canonical = seo.PagedCanonical(path, number)
			for _, related := range topics.Related {
				kind := map[int]string{1: "vod", 2: "art", 12: "manga"}[related.Mid]
				if kind != "" {
					add(related.ID, related.Name, related.Pic, fmt.Sprintf("/%s/%d", kind, related.ID))
				}
			}
			if topics.RelatedPagination != nil {
				data.TotalPages = topics.RelatedPagination.TotalPages
			}
		}
	case "website":
		if id == "" {
			page.Title = "网站"
			result.AllowedKeys = websitepage.PageQueryKeys()
			sites, err := resolver.websites.List(ctx, lang, req.Query, verifyToken)
			if err != nil {
				return failure(err, websitepage.Code(err))
			}
			for _, card := range sites.Items {
				add(card.ID, card.Name, card.Pic, card.URL)
			}
			data.Total = sites.Pagination.Total
			data.TotalPages = sites.Pagination.TotalPages
		} else {
			sites, err := resolver.websites.Detail(ctx, lang, id, websitepage.Identity{UserID: uid, Authenticated: uid != 0})
			if err != nil {
				return failure(err, websitepage.Code(err))
			}
			card := sites.Website
			detail(card.ID, card.Name, card.Pic, card.URL, card.Blurb, card.Content)
		}
	case "plot", "plot/search":
		identity := plotpage.Identity{UserID: uid, Authenticated: uid != 0}
		if id == "" {
			page.Title = "剧情"
			if route.Kind == "plot/search" {
				if !resolver.settings.SearchEnabled {
					return reject(403)
				}
				if seconds := resolver.settings.SearchTimespan; number == 1 && !resolver.searchCooldown.AllowWebSearch(ctx, uid, req.ClientIP, seconds) {
					return resolve.Result{Kind: resolve.KindReject, Status: 429, RetryAfter: seconds}, nil
				}
				if err := resolver.searchGate.Check(ctx, verifyToken); err != nil {
					return failure(err, searchpage.Code(err))
				}
				result.NoStore = true
				result.AllowedKeys = []string{"page", "wd"}
				data.Query = strings.TrimSpace(query.Get("wd"))
			}
			plots, err := resolver.plots.List(ctx, lang, number, resolver.pageSize, data.Query, identity)
			if err != nil {
				return failure(err, plotpage.Code(err))
			}
			for _, card := range plots.Items {
				add(card.ID, card.Name, card.Pic, "/plot/"+strconv.FormatInt(card.ID, 10))
			}
			data.Total = plots.Pagination.Total
			data.TotalPages = plots.Pagination.TotalPages
		} else {
			plots, err := resolver.plots.Detail(ctx, lang, id, identity)
			if err != nil {
				return failure(err, plotpage.Code(err))
			}
			card := plots.Vod
			detail(card.ID, card.Name, card.Pic, "/plot/"+id, card.Blurb, "")
			for _, episode := range card.Plots {
				data.Items = append(data.Items, resolve.PageItem{Title: episode.Name + " " + episode.Detail})
			}
		}
	case "user", "user/index", "user/info", "user/login", "ai-chat", "comment", "gbook":
		return resolver.community(ctx, site, route, req)
	case "play", "down":
		return resolver.media(ctx, site, route)
	default:
		return reject(404)
	}
	if module == "map" || module == "label" {
		for index, card := range data.Items {
			kind := urlrule.KindVod
			params := urlrule.Params{"id": card.ID}
			if module == "map" && site.Template != "default" {
				kind = urlrule.KindPlay
				params["sid"] = 1
				params["nid"] = 1
			}
			link, err := resolver.urls.Build(ctx, kind, params)
			if err != nil {
				return resolve.Result{}, err
			}
			data.Items[index].URL = prefix + link
		}
	}
	filters := url.Values{}
	for _, key := range result.AllowedKeys {
		if key != "page" && query.Get(key) != "" {
			filters.Set(key, query.Get(key))
		}
	}
	if len(filters) > 0 {
		path += "?" + filters.Encode()
		if module == "search" || module == "role" || module == "website" || module == "topic" || module == "type" {
			page.Canonical = seo.PagedCanonical(path, number)
		}
	}
	if data.TotalPages > 0 && route.NID == 0 {
		if number > 1 {
			data.Prev = seo.PagedCanonical(path, number-1)
		}
		if number < data.TotalPages {
			data.Next = seo.PagedCanonical(path, number+1)
		}
	}
	if uid != 0 && (module == "art" || module == "manga" || module == "vod" && id != "") {
		result.NoStore = true
	}
	page.Template = site.Template + "/" + page.Template
	return result, nil
}

func (resolver *contentResolver) categoryItems(ctx context.Context, node *typepage.TypeNode, raw url.Values, lang string, uid int64, data *resolve.PageData, add func(int64, string, string, string)) ([]string, string, error) {
	var keys []string
	switch node.Mid {
	case 1:
		keys = vodpage.PageQueryKeys()
	case 2:
		keys = artpage.PageQueryKeys()
	case 8:
		keys = actorpage.PageQueryKeys()
	case 11:
		keys = websitepage.PageQueryKeys()
	case 12:
		keys = mangapage.PageQueryKeys()
	default:
		return nil, "not_found", typepage.ErrNotFound
	}
	keys = slices.DeleteFunc(keys, func(key string) bool { return key == "type_id" || key == "tid" })
	params := url.Values{"type_id": {strconv.FormatInt(node.ID, 10)}}
	for key, value := range pagekey.ListParams(raw) {
		if slices.Contains(keys, key) && value != "" {
			params.Set(key, value)
		}
	}
	if filter := raw.Get("vod_lang"); filter != "" && (node.Mid == 1 || node.Mid == 11) {
		keys = append(keys, "vod_lang")
		if node.Mid == 1 {
			params.Set("lang", filter)
		} else {
			params.Set("website_lang", filter)
		}
	}
	switch node.Mid {
	case 1:
		list, err := resolver.videos.List(ctx, lang, params, vodpage.Identity{UserID: uid, Authenticated: uid != 0})
		if err != nil {
			return nil, vodpage.Code(err), err
		}
		data.Total, data.TotalPages = list.Pagination.Total, list.Pagination.TotalPages
		for _, item := range list.Items {
			add(item.ID, item.Name, item.Pic, item.URL)
		}
	case 2:
		list, err := resolver.articles.List(ctx, lang, params, artpage.Identity{UserID: uid, Authenticated: uid != 0})
		if err != nil {
			return nil, artpage.Code(err), err
		}
		data.Total, data.TotalPages = list.Total, (int(list.Total)+list.PerPage-1)/list.PerPage
		for _, item := range list.Items {
			add(item.ID, item.Name, item.Pic, item.URL)
		}
	case 8:
		list, err := resolver.actors.CategoryList(ctx, lang, params)
		if err != nil {
			return nil, actorpage.Code(err), err
		}
		data.Total, data.TotalPages = list.Pagination.Total, list.Pagination.TotalPages
		for _, item := range list.Items {
			add(item.ID, item.Name, item.Pic, item.URL)
		}
	case 11:
		list, err := resolver.websites.CategoryList(ctx, lang, params)
		if err != nil {
			return nil, websitepage.Code(err), err
		}
		data.Total, data.TotalPages = list.Pagination.Total, list.Pagination.TotalPages
		for _, item := range list.Items {
			add(item.ID, item.Name, item.Pic, item.URL)
		}
	case 12:
		list, err := resolver.comics.List(ctx, lang, params, mangapage.Identity{UserID: uid, Authenticated: uid != 0})
		if err != nil {
			return nil, mangapage.Code(err), err
		}
		data.Total, data.TotalPages = list.Pagination.Total, list.Pagination.TotalPages
		for _, item := range list.Items {
			add(item.ID, item.Name, item.Pic, item.URL)
		}
	}
	return keys, "", nil
}
