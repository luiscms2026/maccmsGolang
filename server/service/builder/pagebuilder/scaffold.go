package pagebuilder

import "strings"

// Scaffolder ports v11 PageScaffolder: the Page Builder page-tree seed — for
// every editable route a default page JSON whose shape matches the draft
// `pages` map. It is a pure in-memory generator; the output is raw (unsanitized)
// and the caller runs it through the Sanitizer (bootstrapPbPagesConfig).
//
// The shared per-route seed files under presets/_shared/<route>.json are
// embedded (readRouteSeed / pageFromRouteSeed); preset-package route seeds are
// not embedded (v11 falls back to the shared file the same way). When a route
// has no embedded seed, the hardcoded fallback regions below are used, which is
// exactly v11's fallback when a seed file is missing. The theme-dir (layout
// compilation) is irrelevant to this slice.
type Scaffolder struct{}

// NewScaffolder returns a Scaffolder.
func NewScaffolder() *Scaffolder { return &Scaffolder{} }

// BuildEditablePagesConfig mirrors v11 buildEditablePagesConfig: route -> raw
// default page for every editable route.
func (s *Scaffolder) BuildEditablePagesConfig(presetID string) map[string]any {
	presetID = NormalizePresetID(presetID)
	pages := map[string]any{}
	for _, meta := range routeRows {
		if !IsEditableRoute(meta.Route) {
			continue
		}
		page := s.DefaultPageForRoute(meta.Route, presetID)
		if len(page) > 0 {
			pages[meta.Route] = page
		}
	}
	return pages
}

// DefaultPageForRoute mirrors v11 defaultPageForRoute.
func (s *Scaffolder) DefaultPageForRoute(route, presetID string) map[string]any {
	route = s.normalizeRoute(route)
	if presetID == "" {
		presetID = DefaultPresetID
	}
	presetID = NormalizePresetID(presetID)

	if route == "index/index" {
		return s.homepageFromPreset(presetID)
	}
	if IsAuthPageRoute(route) {
		return s.authPage(route)
	}
	meta, ok := Get(route)
	if !ok {
		return map[string]any{}
	}
	return s.stubPageForMeta(meta, route, presetID)
}

// normalizeRoute mirrors the scaffolder's route normalization: ""/"index" ->
// "index/index".
func (s *Scaffolder) normalizeRoute(route string) string {
	return (&Sanitizer{}).NormalizeRoute(route)
}

// homepageFromPreset mirrors v11 homepageFromPreset: the raw homepage seed with
// its footer normalized.
func (s *Scaffolder) homepageFromPreset(presetID string) map[string]any {
	seed, ok := HomepageSeed(presetID)
	if !ok {
		return map[string]any{
			"template": "index/index", "layout": "base", "page_type": "home",
			"layout_mod": "home", "regions": s.emptyRegions(),
		}
	}

	page := map[string]any{
		"template":   stringOr(seed["template"], "index/index"),
		"layout":     stringOr(seed["layout"], "base"),
		"page_type":  stringOr(seed["page_type"], "home"),
		"layout_mod": stringOr(seed["layout_mod"], "home"),
	}
	if regions, ok := seed["regions"].(map[string]any); ok {
		page["regions"] = cloneMap(regions)
	} else {
		regions := s.emptyRegions()
		if blocks, ok := seed["blocks"].([]any); ok {
			regions["content"] = blocks
		}
		page["regions"] = regions
	}
	if lc, ok := seed["layout_compile"].(map[string]any); ok {
		page["layout_compile"] = lc
	}
	if ts, ok := seed["twig_sets"].(map[string]any); ok {
		page["twig_sets"] = ts
	}
	if v := stringOr(seed["extra_page_class"], ""); v != "" {
		page["extra_page_class"] = v
	}
	if regions, ok := page["regions"].(map[string]any); ok {
		if content, ok := regions["content"].([]any); ok {
			page["blocks"] = content
		}
	}

	if regions, ok := page["regions"].(map[string]any); ok {
		footer, _ := regions["footer"].([]any)
		regions["footer"] = normalizeFooterBlocks(footer, s.footerNormalizeOpts(presetID))
	}

	return page
}

// authPage mirrors v11 authPage.
func (s *Scaffolder) authPage(route string) map[string]any {
	panel := AuthPagePanelForRoute(route)
	if panel == "" {
		panel = "login"
	}
	regions := s.emptyRegions()
	regions["content"] = []any{
		s.block("auth_page", map[string]any{
			"panel": panel, "expand_invite": route == "user/login",
		}),
	}
	return s.finalizePage(route, "member", "auth", "auth", regions)
}

// emptyRegions returns the six regions, each empty.
func (s *Scaffolder) emptyRegions() map[string]any {
	regions := map[string]any{}
	for _, name := range RegionNames {
		regions[name] = []any{}
	}
	return regions
}

// block mirrors v11 block(): {component, props: merge(defaults, props)}.
func (s *Scaffolder) block(component string, props map[string]any) map[string]any {
	merged := cloneMap(scaffoldDefaultFor(component))
	for k, v := range props {
		merged[k] = v
	}
	return map[string]any{"component": component, "props": merged}
}

// defaultFooterBlocks mirrors v11 defaultFooterBlocks.
func (s *Scaffolder) defaultFooterBlocks(presetID string) []any {
	return normalizeFooterBlocks([]any{s.block("site_footer", nil)}, s.footerNormalizeOpts(presetID))
}

// footerNormalizeOpts mirrors v11 footerNormalizeOpts.
func (s *Scaffolder) footerNormalizeOpts(presetID string) footerNormalizeOpts {
	opts := footerNormalizeOpts{}
	if ScaffoldFlagsFor(presetID).HidePbBottomNav {
		opts.hideBottomNav = true
	}
	return opts
}

// stubPageForMeta mirrors v11 stubPageForMeta.
func (s *Scaffolder) stubPageForMeta(meta RouteMeta, route, presetID string) map[string]any {
	pageType := meta.PageType
	module := meta.Module
	action := meta.Action

	regions := s.emptyRegions()
	layout := "base"
	layoutMod := pageType
	scaffold := ScaffoldFlagsFor(presetID)

	if !IsImmersiveRoute(route) && !IsAuthPageRoute(route) {
		regions["site_header"] = []any{s.block("site_nav", nil)}
		regions["footer"] = s.defaultFooterBlocks(presetID)
	}

	switch pageType {
	case "home":
		// unreachable via defaultPageForRoute (index handled earlier)
	case "list":
		if module == "manga" && action == "index" {
			if fromSeed := s.pageFromRouteSeed(route, presetID); fromSeed != nil {
				return fromSeed
			}
			return s.finalizePage(route, "list", layout, "manga-home", s.mangaIndexRegions(presetID))
		}
		if module == "art" && action == "index" {
			if fromSeed := s.pageFromRouteSeed(route, presetID); fromSeed != nil {
				return fromSeed
			}
			return s.finalizePage(route, "list", layout, "novel-home", s.novelIndexRegionsFallback(presetID))
		}
		if (module == "vod" && (action == "index" || action == "show")) ||
			((module == "art" || module == "manga") && action == "show") ||
			(module == "topic" && action == "index") {
			if fromSeed := s.pageFromRouteSeed(route, presetID); fromSeed != nil {
				return fromSeed
			}
		}
		layoutMod = "list"
		if action != "search" && action != "search_hub" {
			regions["channel"] = []any{s.block("channel_strip", map[string]any{"compact": true})}
		}
		switch {
		case module == "vod" && action == "show":
			regions["content"] = []any{
				s.block("filter_panel", map[string]any{"preset": "vod_show"}),
				s.sectionWithListBody(module, action, route, true),
			}
		case module == "art" && action == "show":
			regions["content"] = []any{
				s.block("filter_panel", map[string]any{"preset": "art_show"}),
				s.sectionWithListBody(module, action, route, true),
				s.block("theme_ads", map[string]any{"slot": "all"}),
			}
		case module == "manga" && action == "show":
			regions["content"] = []any{
				s.block("filter_panel", map[string]any{"preset": "manga_show"}),
				s.sectionWithListBody(module, action, route, true),
				s.block("theme_ads", map[string]any{"slot": "all"}),
			}
		case module == "vod" && action == "type":
			regions["content"] = []any{
				s.block("filter_chips", map[string]any{"flag": "show"}),
				s.sectionWithListBody(module, action, route, true),
			}
		case module == "vod" && action == "search":
			regions["content"] = []any{
				s.block("theme_ads", map[string]any{"slot": "search_v"}),
				s.block("filter_panel", map[string]any{"preset": "vod_search"}),
				s.sectionWithListBody(module, action, route, true),
			}
		default:
			paging := contains([]string{"type", "show", "search"}, action) ||
				(module == "vod" && action == "index") ||
				(module == "topic" && action == "index") ||
				(module == "actor" && action == "index")
			content := []any{s.sectionWithListBody(module, action, route, paging)}
			if module == "actor" && action == "index" {
				content = append(content,
					s.block("sec_heading", map[string]any{"title": "本周热门", "title_lang": "string_bzph"}),
					s.sectionWithBody("", []any{
						s.block("actor_list", map[string]any{"num": 12, "by": "hits_week"}),
					}, map[string]any{"variant": "plain"}),
				)
			}
			regions["content"] = content
		}
		if scaffold.ListSidebarRank && contains([]string{"type", "show", "index", "search"}, action) {
			regions["sidebar"] = []any{s.sectionWithRank()}
		}
	case "detail":
		if fromSeed := s.pageFromRouteSeed(route, presetID); fromSeed != nil {
			return fromSeed
		}
		if module == "actor" || module == "role" || module == "website" || module == "topic" {
			layoutMod = "list"
		} else {
			layoutMod = "detail"
		}
		if module == "vod" {
			regions["content"] = []any{
				s.block("vod_detail", map[string]any{"show_intro": true}),
				s.block("media_related_panel", map[string]any{
					"num": 10, "relation": true, "context": "detail", "by": "hits",
					"title": "相关推荐", "title_lang": "string_xgtj",
				}),
			}
			regions["sidebar"] = []any{}
		} else if detailBlocks := s.detailContentBlocks(module); len(detailBlocks) > 0 {
			regions["content"] = detailBlocks
			regions["sidebar"] = []any{}
		} else {
			listComp := s.listComponentForModule(module)
			regions["content"] = []any{
				s.sectionWithBody("", []any{
					s.block(listComp, map[string]any{"num": 12, "by": "hits", "render": "grid", "type": 0}),
				}, nil),
			}
			if scaffold.DetailSidebarRank {
				regions["sidebar"] = []any{s.sectionWithRank()}
			}
			break
		}
		if scaffold.DetailSidebarRank {
			regions["sidebar"] = []any{s.sectionWithRank()}
		}
	case "play":
		if module == "manga" {
			layoutMod = "solo"
			regions["site_header"] = []any{}
			regions["footer"] = []any{}
		} else {
			layoutMod = "play"
		}
		regions["content"] = s.playContentBlocks(module)
	case "read":
		layoutMod = "solo"
		regions["site_header"] = []any{}
		regions["footer"] = []any{}
		if module == "art" {
			regions["content"] = []any{
				s.block("novel_player", nil),
				s.block("novel_chapter_catalog", nil),
			}
		} else {
			regions["content"] = []any{s.block("section", map[string]any{"title": "阅读", "variant": "plain"})}
		}
	case "member":
		layoutMod = "member"
		regions["content"] = s.memberContentStub(route)
	case "rank":
		layoutMod = "rank"
		regions["content"] = []any{
			s.block("sec_heading", map[string]any{"title": "排行榜", "title_lang": "string_rank"}),
			s.block("rank_theme_boards", nil),
		}
	case "gbook":
		layoutMod = "gbook"
		regions["content"] = []any{
			s.block("sec_heading", map[string]any{"title": "留言板", "title_lang": "string_gbook_board"}),
			s.block("gbook_form", nil),
			s.block("gbook_list", map[string]any{"paging": true}),
		}
	default:
		regions["content"] = []any{s.block("section", map[string]any{"title": "", "variant": "plain"})}
	}

	if IsImmersiveRoute(route) {
		regions = ApplyImmersivePageRegions(regions)
	}

	return s.finalizePage(route, pageType, layout, layoutMod, regions)
}

// detailContentBlocks mirrors v11 detailContentBlocks.
func (s *Scaffolder) detailContentBlocks(module string) []any {
	switch module {
	case "art":
		return []any{
			s.block("art_detail", map[string]any{"show_toc": true, "show_intro": true}),
			s.block("media_related_panel", map[string]any{
				"bind": "art", "layout": "rows", "num": 8, "relation": true, "context": "detail",
				"by": "hits", "title": "相关推荐", "title_lang": "string_xgtj",
				"card": "poster-h", "ratio": "default",
			}),
		}
	case "topic":
		return []any{
			s.block("topic_detail", map[string]any{
				"show_intro": true, "num": 0, "vod_title": "专题影片", "vod_title_lang": "topic_vod_title",
				"art_title": "相关文章", "art_title_lang": "string_topic_arts",
			}),
			s.block("theme_ads", map[string]any{"slot": "all"}),
		}
	case "actor":
		return []any{s.block("actor_detail", map[string]any{"show_intro": true, "num": 12})}
	case "role":
		return []any{s.block("role_detail", map[string]any{"show_intro": true, "num": 8})}
	case "website":
		return []any{s.block("website_detail", map[string]any{"show_intro": true})}
	case "manga":
		return []any{
			s.block("manga_detail", map[string]any{
				"show_chapters": true, "show_intro": true, "card": "poster-v", "ratio": "3-4",
			}),
			s.block("media_related_panel", map[string]any{
				"bind": "manga", "card": "poster-v", "num": 10, "relation": true, "context": "detail",
				"by": "hits", "title": "相关推荐", "title_lang": "string_xgtj",
				"layout": "grid", "ratio": "default",
			}),
		}
	}
	return nil
}

// playContentBlocks mirrors v11 playContentBlocks.
func (s *Scaffolder) playContentBlocks(module string) []any {
	if module == "manga" {
		return []any{s.block("manga_player", nil)}
	}
	blocks := []any{}
	if module == "vod" {
		blocks = append(blocks, s.block("breadcrumb", map[string]any{"auto": true}))
	}
	blocks = append(blocks,
		s.block("vod_player", map[string]any{"show_episodes": true, "show_nav": false}),
		s.block("media_related_panel", map[string]any{
			"num": 10, "context": "play", "relation": false, "by": "hits",
			"title": "相关推荐", "title_lang": "string_xgtj",
		}),
	)
	return blocks
}

// mangaIndexRegions mirrors v11 mangaIndexRegions.
func (s *Scaffolder) mangaIndexRegions(presetID string) map[string]any {
	regions := s.emptyRegions()
	regions["site_header"] = []any{s.block("site_nav", nil)}
	regions["footer"] = s.defaultFooterBlocks(presetID)
	regions["hero"] = []any{
		s.block("manga_mosaic_hero", map[string]any{"num": 24, "by": "hits_week"}),
		s.block("manga_genre_nav", map[string]any{"num": 16, "more_url": "manga/show"}),
	}
	regions["content"] = []any{
		s.block("manga_home_spotlight", map[string]any{
			"num": 7, "by": "hits_month", "title": "为你推荐", "subtitle": "Pick你的最爱！",
		}),
		s.block("manga_home_row", map[string]any{
			"by": "hits_week", "num": 10, "title": "全网热议", "subtitle": "恭喜你发现宝藏",
		}),
		s.block("manga_home_row", map[string]any{
			"by": "time", "num": 10, "title": "最近更新", "subtitle": "追更不间断",
		}),
		s.block("manga_home_rank_tags", map[string]any{"num": 6, "title": "热门排行"}),
	}
	return regions
}

// novelIndexRegionsFallback mirrors v11 novelIndexRegionsFallback.
func (s *Scaffolder) novelIndexRegionsFallback(presetID string) map[string]any {
	regions := s.emptyRegions()
	regions["site_header"] = []any{s.block("site_nav", nil)}
	regions["footer"] = s.defaultFooterBlocks(presetID)
	regions["hero"] = []any{
		s.block("novel_genre_nav", map[string]any{"num": 16, "more_url": "art/type"}),
	}
	rankColumns := s.block("columns", map[string]any{"stack_at": 720, "col_left": 6, "col_right": 6})
	rankColumns["slots"] = []any{
		[]any{s.block("novel_home_rank", map[string]any{"top_index": 1, "num": 10, "section_id": "nv-rank-long"})},
		[]any{s.block("novel_home_rank", map[string]any{"top_index": 2, "num": 10, "section_id": "nv-rank-short"})},
	}
	regions["content"] = []any{
		rankColumns,
		s.sectionWithBody("最新小说", []any{
			s.block("art_list", map[string]any{
				"num": 30, "by": "time", "order": "desc", "type": 0, "render": "grid",
				"card": "poster-v", "ratio": "3-4",
			}),
		}, map[string]any{"variant": "card", "title_key": "art_index_latest_novel", "icon": "book", "more_url": "art/show"}),
	}
	return regions
}

// sectionWithBody mirrors v11 sectionWithBody.
func (s *Scaffolder) sectionWithBody(title string, bodyBlocks []any, sectionProps map[string]any) map[string]any {
	props := map[string]any{"title": title, "variant": "plain"}
	for k, v := range sectionProps {
		props[k] = v
	}
	return map[string]any{
		"component": "section",
		"props":     props,
		"slots":     map[string]any{"body": bodyBlocks},
	}
}

// sectionWithListBody mirrors v11 sectionWithListBody.
func (s *Scaffolder) sectionWithListBody(module, action, route string, paging bool) map[string]any {
	listComp := s.listComponentForModule(module)
	props := cloneMap(scaffoldDefaultFor(listComp))
	props["num"] = 24
	props["render"] = "grid"
	props["by"] = "time"
	props["type"] = 0

	if (module == "vod" || module == "art" || module == "manga") && (action == "type" || action == "show") {
		props["type"] = "current"
	} else if listComp == "content_feed" {
		props["bind"] = s.contentFeedBindForModule(module)
	}
	if paging {
		props["paging"] = true
		props["pageurl"] = module + "/" + action
	}
	if module == "vod" && action == "index" {
		props["num"] = 48
		props["time"] = "today"
		props["card"] = "poster-h"
		props["ratio"] = "16-9"
	}
	if module == "vod" && action == "search" {
		props["card"] = "poster-h"
		props["ratio"] = "16-9"
		props["uniform_cover"] = true
	}
	if module == "actor" && action == "index" {
		props["num"] = 48
	}
	if module == "manga" {
		props["ratio"] = "default"
	}
	if module == "art" {
		props["card"] = "poster-v"
		props["ratio"] = "3-4"
	}

	sectionProps := map[string]any{"variant": "plain", "icon": "fire"}
	switch module {
	case "art":
		sectionProps["icon"] = "newspaper"
	case "manga":
		sectionProps["icon"] = "book"
	case "topic":
		sectionProps["icon"] = "collection"
	case "live":
		sectionProps["icon"] = "broadcast"
	}

	switch {
	case module == "vod" && (action == "type" || action == "show"):
		sectionProps["head_sort"] = "vod_show"
		if action == "type" {
			sectionProps["sort_route"] = "type"
		} else {
			sectionProps["sort_route"] = "show"
		}
		if action == "type" {
			sectionProps["show_more"] = false
		}
	case (module == "art" || module == "manga") && action == "show":
		sectionProps["head_sort"] = "content_show"
	case module == "topic" && action == "index":
		sectionProps["show_more"] = false
	case module == "actor" && action == "index":
		sectionProps["show_more"] = false
		sectionProps["title_key"] = "string_actor_library"
	case module == "vod" && action == "index":
		sectionProps["head_sort"] = "vod_index"
		sectionProps["sort_route"] = "index"
		sectionProps["show_more"] = false
		sectionProps["title_key"] = "string_zuijingx"
	default:
		sectionProps["more_url"] = module + "/index"
	}
	if action == "type" {
		sectionProps["title_mode"] = "type_name"
	} else if tl := s.listTitleLangForRoute(module, action); tl != "" {
		sectionProps["title_key"] = tl
	}

	return s.sectionWithBody("", []any{s.block(listComp, props)}, sectionProps)
}

// listTitleLangForRoute mirrors v11 listTitleLangForRoute.
func (s *Scaffolder) listTitleLangForRoute(module, action string) string {
	switch action {
	case "search":
		return "string_search_results"
	case "type":
		return "string_type_content"
	case "show":
		return "string_filter_results"
	}
	return ""
}

// sectionWithRank mirrors v11 sectionWithRank.
func (s *Scaffolder) sectionWithRank() map[string]any {
	return s.sectionWithBody("本周排行", []any{
		s.block("rank_list", map[string]any{"num": 5, "period": "week"}),
	}, map[string]any{"variant": "card", "icon": "bar-chart"})
}

// listComponentForModule mirrors v11 listComponentForModule.
func (s *Scaffolder) listComponentForModule(module string) string {
	m := map[string]string{
		"vod": "vod_list", "art": "art_list", "manga": "manga_list",
		"website": "website_list", "topic": "topic_list", "live": "live_list",
		"actor": "actor_list", "role": "role_list",
	}
	if c, ok := m[module]; ok {
		return c
	}
	return "content_feed"
}

// contentFeedBindForModule mirrors v11 contentFeedBindForModule.
func (s *Scaffolder) contentFeedBindForModule(module string) string {
	allowed := []string{"vod", "art", "manga", "topic", "live", "website", "actor", "role", "gbook"}
	if contains(allowed, module) {
		return module
	}
	return "vod"
}

// memberContentStub mirrors v11 memberContentStub.
func (s *Scaffolder) memberContentStub(route string) []any {
	if route == "user/index" {
		return s.memberShellBlocks("index", "个人中心", []any{s.block("user_member_hub", nil)}, true, true)
	}
	if route == "user/login" {
		return nil
	}
	if route == "user/pay" {
		return s.memberShellBlocks("orders", "确认订单", []any{
			map[string]any{"type": "include", "path": "page-builder-components/_shared/pay_confirm.twig"},
		}, false, true)
	}

	shellPages := map[string][3]any{
		"user/plays":       {"plays", "播放记录", []any{s.block("member_filter_tabs", map[string]any{"preset": "plays", "active_mid": 0}), s.block("plays_list", map[string]any{"show_clear": true})}},
		"user/favs":        {"favs", "我的收藏", []any{s.block("member_filter_tabs", map[string]any{"preset": "favs", "active_mid": 0}), s.block("favs_list", nil)}},
		"user/info":        {"info", "资料修改", []any{s.block("user_info_panel", nil)}},
		"user/notify":      {"notify", "消息中心", []any{s.block("user_notify_panel", nil)}},
		"user/orders":      {"orders", "充值记录", []any{s.block("order_list", nil)}},
		"user/cards":       {"cards", "卡密充值", []any{s.block("cards_list", nil)}},
		"user/benefits":    {"benefits", "会员权益", []any{s.block("benefits_panel", map[string]any{"variant": "default"})}},
		"user/upgrade":     {"upgrade", "充值中心", []any{s.block("pay_shell", map[string]any{"default_tab": "upgrade", "variant": "default"})}},
		"user/buy":         {"upgrade", "充值中心", []any{s.block("pay_shell", map[string]any{"default_tab": "recharge", "variant": "default"})}},
		"user/dynamics":    {"dynamics", "我的圈子", []any{s.block("user_social_panel", nil)}},
		"user/checkin":     {"checkin", "每日签到", []any{s.block("user_checkin_panel", nil)}},
		"user/invite":      {"invite", "邀请好友", []any{s.block("user_invite_panel", nil)}},
		"user/plog":        {"plog", "积分记录", []any{s.block("user_plog_panel", nil)}},
		"user/mall":        {"mall", "金币商城", []any{s.block("user_mall_panel", nil)}},
		"user/mall_orders": {"mall", "金币商城", []any{s.block("user_mall_panel", nil)}},
		"user/bind":        {"bind", "账号绑定", []any{s.block("user_bind_panel", nil)}},
		"user/unbind":      {"info", "账号解绑", []any{s.block("user_unbind_panel", nil)}},
		"user/cash":        {"cash", "积分提现", []any{s.block("user_cash_panel", nil)}},
	}

	if v, ok := shellPages[route]; ok {
		active := v[0].(string)
		title := v[1].(string)
		body := v[2].([]any)
		guestOk := route == "user/buy" || route == "user/upgrade"
		return s.memberShellBlocks(active, title, body, false, !guestOk)
	}

	return []any{
		s.block("sec_heading", map[string]any{"title": "会员中心"}),
		s.block("section", map[string]any{"title": "", "variant": "plain"}),
	}
}

// memberShellBlocks mirrors v11 memberShellBlocks.
func (s *Scaffolder) memberShellBlocks(active, title string, bodyBlocks []any, showHub, requireLogin bool) []any {
	return []any{
		map[string]any{
			"component": "member_shell",
			"props": map[string]any{
				"active": active, "title": title, "show_hub": showHub, "require_login": requireLogin,
			},
			"slots": map[string]any{"body": bodyBlocks},
		},
	}
}

// finalizePage mirrors v11 finalizePage.
func (s *Scaffolder) finalizePage(route, pageType, layout, layoutMod string, regions map[string]any) map[string]any {
	if layoutMod == "" {
		layoutMod = pageType
	}
	page := map[string]any{
		"template": route, "layout": layout, "page_type": pageType,
		"layout_mod": layoutMod, "regions": regions,
	}
	if content, ok := regions["content"].([]any); ok {
		page["blocks"] = content
	}
	return s.finalizeScaffoldPage(route, page)
}

// finalizeScaffoldPage mirrors v11 finalizeScaffoldPage.
func (s *Scaffolder) finalizeScaffoldPage(route string, page map[string]any) map[string]any {
	if s.normalizeRoute(route) == "topic/detail" {
		page["layout_mod"] = "list"
		extra := strings.TrimSpace(stringOr(page["extra_page_class"], ""))
		page["extra_page_class"] = strings.TrimSpace(extra + " page-topic-detail")
	}
	return page
}

// pageFromRouteSeed mirrors v11 pageFromRouteSeed: read the embedded
// presets/_shared/<route>.json seed, normalise the header/footer and finalize
// the page. It returns nil when the route has no embedded seed or the seed
// carries no regions — v11's fallback (the hardcoded regions above) then
// applies exactly as it does when the seed file is absent.
func (s *Scaffolder) pageFromRouteSeed(route, presetID string) map[string]any {
	seed, ok := ReadRouteSeed(route)
	if !ok {
		return nil
	}
	regionsIn, ok := seed["regions"].(map[string]any)
	if !ok {
		return nil
	}
	regions := cloneMap(regionsIn)
	if len(regionBlocks(regions, "site_header")) == 0 {
		regions["site_header"] = []any{s.block("site_nav", nil)}
	}
	if len(regionBlocks(regions, "footer")) == 0 {
		regions["footer"] = s.defaultFooterBlocks(presetID)
	} else {
		regions["footer"] = normalizeFooterBlocks(regionBlocks(regions, "footer"), s.footerNormalizeOpts(presetID))
	}

	return s.finalizePage(
		route,
		stringKeyOr(seed, "page_type", "list"),
		stringKeyOr(seed, "layout", "base"),
		stringKeyOr(seed, "layout_mod", "list"),
		regions,
	)
}
