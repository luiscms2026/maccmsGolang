package pagebuilder

// scaffoldDefaults mirrors v11 PageBuilderKitScaffoldDefaults::map(): the
// default props merged under each block's explicit props when the scaffolder
// builds a block via block(component, props). Components absent from this map
// get no defaults (v11 for() returns []).
var scaffoldDefaults = map[string]map[string]any{
	"section":      {"variant": "plain", "title": "", "more_url": "vod/index"},
	"columns":      {"cols": []any{8, 4}, "stack_at": 720},
	"grid":         {"variant": "auto", "min": "280px"},
	"spacer":       {"size": "md"},
	"sec_heading":  {"title": "", "unit": "条", "title_lang": ""},
	"breadcrumb":   {"auto": true, "sep": "›", "items": []any{}},
	"filter_chips": {"flag": "show"},
	"filter_panel": {"preset": "vod_show"},
	"empty_state":  {"title": "", "preset": "", "title_lang": "string_no_have"},
	"vod_detail":   {"show_intro": true},
	"art_detail":   {"show_toc": true, "show_intro": true},
	"manga_detail": {"show_chapters": true, "show_intro": true, "card": "poster-v", "ratio": "3-4"},
	"topic_detail": {
		"show_intro":     true,
		"num":            0,
		"vod_title":      "专题影片",
		"vod_title_lang": "topic_vod_title",
		"art_title":      "相关文章",
		"art_title_lang": "string_topic_arts",
	},
	"cinema_detail_stage": {"auto": true},
	"media_intro_panel":   {"title": "剧情简介", "title_lang": "string_vod_synopsis"},
	"media_related_panel": {
		"title":      "相关推荐",
		"title_lang": "string_xgtj",
		"num":        10,
		"by":         "hits",
		"relation":   true,
		"context":    "detail",
		"bind":       "vod",
		"layout":     "grid",
		"card":       "poster-h",
		"ratio":      "default",
	},
	"vod_carousel":       {"bind": "vod", "num": 6, "by": "hits", "type": 0},
	"filmstrip_layout":   {},
	"carousel-fullbleed": {"bind": "vod", "num": 6, "by": "hits", "type": 0},
	"carousel-compact":   {"bind": "vod", "num": 5, "by": "hits_day", "type": 0},
	"content_feed": {
		"bind": "vod", "render": "grid", "num": 12, "by": "time", "type": 0,
		"card": "poster-h", "ratio": "default", "paging": false, "pageurl": "vod/show",
		"relation": false, "refresh": false,
	},
	"vod_list": {
		"num": 12, "by": "time", "order": "desc", "type": 0, "render": "grid",
		"card": "poster-h", "ratio": "default", "paging": false, "pageurl": "vod/show", "relation": false,
	},
	"art_list": {
		"num": 8, "by": "time", "order": "desc", "type": 0, "render": "grid",
		"card": "poster-v", "ratio": "default",
	},
	"manga_list": {
		"num": 10, "by": "time", "order": "desc", "type": 0, "render": "grid",
		"card": "poster-v", "ratio": "3-4",
	},
	"topic_list":   {"num": 8, "by": "hits", "order": "desc", "card": "poster-h", "ratio": "default"},
	"live_list":    {"num": 8, "card": "poster-h", "ratio": "default"},
	"website_list": {"num": 8, "by": "hits", "order": "desc", "type": 0, "card": "poster-h", "ratio": "default"},
	"gbook_form":   {"show_hint": true},
	"gbook_list":   {"paging": true, "pageurl": "gbook/index"},
	"rank_list":    {"num": 5, "type": 0, "period": "week"},
	"vod_player":   {"show_episodes": true, "show_nav": false},
	"novel_player": {
		"show_settings": true, "show_share": true,
		"show_catalog_btn": true, "show_fav": true,
	},
	"novel_chapter_catalog": {"show_chapter_no": true},
	"manga_player":          {},
	"auth_page": {
		"panel":             "login",
		"expand_invite":     false,
		"hero_title":        "",
		"hero_desc":         "",
		"hero_image":        "",
		"hero_image_mobile": "",
		"show_hero":         true,
		"layout":            "split",
	},
}

// scaffoldDefaultFor mirrors v11 PageBuilderKitScaffoldDefaults::for: the
// default props map for a component, or an empty map.
func scaffoldDefaultFor(component string) map[string]any {
	return scaffoldDefaults[component]
}
